package recon

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Exports of a shop hold names, addresses and phone numbers. What is stored is a copy with the columns the comparison
// reads, and nothing else. The copy remembers the line of each row, so that a line still leads to the owner's own file.

const lineColumn = "tagproof_line"

// Look is the header of a file and what it was taken for.
type Look struct {
	Header  []string
	Columns map[string]string // field to header
}

// LookAt reads the header of an orders file, or of the purchases of a tool. If the names of the columns say nothing, it
// is the first line with several columns, and the person has to say which is which.
func LookAt(r io.Reader, purchases bool, chosen map[string]string) (Look, error) {
	aliases, needed := orderAliases, []string{"id", "created", "revenue"}
	if purchases {
		aliases, needed = hitAliases, []string{"id"}
	}
	t, err := openTable(r,
		func(h []string) bool { return has(columnsOf(h, aliases, chosen), needed...) },
		func(h []string) bool { return len(h) > 1 && len(columns(h, aliases)) > 0 },
		func(h []string) bool { return len(h) > 1 && !strings.HasPrefix(h[0], "#") })
	if errors.Is(err, errNoHeader) {
		return Look{}, errors.New("this is not a table: no line with several columns was found")
	}
	if err != nil {
		return Look{}, err
	}
	out := Look{Columns: map[string]string{}}
	for _, h := range t.Header {
		if h = cleanHeader(h); h != "" && h != lineColumn {
			out.Header = append(out.Header, h)
		}
	}
	for field, i := range columnsOf(t.Header, aliases, chosen) {
		out.Columns[field] = cleanHeader(t.Header[i])
	}
	return out, nil
}

// Kept lists the columns that are stored.
func (o *Orders) Kept() []string { return names(o.Header, o.kept()) }

// Kept lists the columns that are stored.
func (p *Purchases) Kept() []string { return names(p.Header, p.kept()) }

func (o *Orders) kept() []int    { return used(o.Header, o.Columns, o.idCols) }
func (p *Purchases) kept() []int { return used(p.Header, p.Columns, nil) }

func used(header []string, cols map[string]int, more []int) (out []int) {
	for i, h := range header {
		taken := slices.Contains(more, i)
		for _, c := range cols {
			taken = taken || c == i
		}
		if taken && cleanHeader(h) != lineColumn {
			out = append(out, i)
		}
	}
	return out
}

func names(header []string, cols []int) (out []string) {
	for _, i := range cols {
		out = append(out, cleanHeader(header[i]))
	}
	return out
}

// Copy writes the kept columns of r, the file o was read from, to w. Email addresses in them are left out and counted.
func (o *Orders) Copy(w io.Writer, r io.Reader) (emails int, err error) {
	return copyKept(w, r, o.Header, o.kept(), o.idCols)
}

// Copy writes the kept columns of r, the file p was read from, to w. Email addresses in them are left out and counted.
func (p *Purchases) Copy(w io.Writer, r io.Reader) (emails int, err error) {
	var ids []int
	if i, ok := p.Columns["id"]; ok {
		ids = []int{i}
	}
	return copyKept(w, r, p.Header, p.kept(), ids)
}

var reEmail = regexp.MustCompile(`[^\s"<>,;:@]+@[^\s"<>,;:@]+\.[\pL\d]{2,}`)

func copyKept(w io.Writer, r io.Reader, header []string, keep, ids []int) (emails int, err error) {
	t, err := openTable(r, func(h []string) bool {
		return slices.EqualFunc(h, header, func(a, b string) bool { return cleanHeader(a) == cleanHeader(b) })
	})
	if err != nil {
		return 0, err
	}
	bw := bufio.NewWriter(w)
	from, to := headingDates(t.Heading)
	if from != "" {
		fmt.Fprintln(bw, "# Start date: "+from)
	}
	if to != "" {
		fmt.Fprintln(bw, "# End date: "+to)
	}
	cw := csv.NewWriter(bw)
	if err := cw.Write(append(names(header, keep), lineColumn)); err != nil {
		return 0, err
	}
	for {
		rec, line, err := t.next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return emails, err
		}
		if blank(rec) || isTotal(rec) && !slices.ContainsFunc(ids, func(i int) bool { return at(rec, i) != "" }) {
			continue // the cell that says "Grand total" may not be kept
		}
		row := make([]string, 0, len(keep)+1)
		for _, i := range keep {
			v := at(rec, i)
			if reEmail.MatchString(v) {
				v = ""
				emails++
			}
			row = append(row, v)
		}
		if err := cw.Write(append(row, strconv.Itoa(line))); err != nil {
			return emails, err
		}
	}
	cw.Flush()
	return emails, errors.Join(cw.Error(), bw.Flush())
}

// CopyExport writes a GA4 BigQuery export without who the visitors are and what else they did: the name and time of each
// event, and the id, value and currency of purchases.
func CopyExport(w io.Writer, r io.Reader) (emails int, err error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	bw := bufio.NewWriter(w)
	for line := 1; sc.Scan(); line++ {
		text := strings.TrimSpace(sc.Text())
		if text != "" {
			var row struct {
				Date   json.RawMessage `json:"event_date,omitempty"`
				Time   json.RawMessage `json:"event_timestamp,omitempty"`
				Name   string          `json:"event_name"`
				Params []struct {
					Key   string          `json:"key"`
					Value json.RawMessage `json:"value"`
				} `json:"event_params,omitempty"`
				Ecommerce *struct {
					ID      json.RawMessage `json:"transaction_id,omitempty"`
					Revenue json.RawMessage `json:"purchase_revenue,omitempty"`
				} `json:"ecommerce,omitempty"`
			}
			if err := json.Unmarshal([]byte(text), &row); err != nil {
				return emails, fmt.Errorf("ga4 export line %d: %w", line, err)
			}
			if row.Name != "purchase" {
				row.Params, row.Ecommerce = nil, nil
			}
			params := row.Params[:0]
			for _, p := range row.Params {
				if p.Key == "transaction_id" || p.Key == "value" || p.Key == "currency" {
					params = append(params, p)
				}
			}
			row.Params = params
			b, err := json.Marshal(row)
			if err != nil {
				return emails, err
			}
			b = reEmail.ReplaceAllFunc(b, func([]byte) []byte { emails++; return nil })
			bw.Write(b)
		}
		bw.WriteByte('\n')
	}
	return emails, errors.Join(sc.Err(), bw.Flush())
}

// WriteDaily writes daily counts the way LoadDailyCSV reads them.
func (d DailyCounts) WriteDaily(w io.Writer) error {
	cw := csv.NewWriter(w)
	cw.Write([]string{"date", "event", "count"})
	for _, event := range slices.Sorted(maps.Keys(d)) {
		for _, day := range slices.Sorted(maps.Keys(d[event])) {
			cw.Write([]string{day, event, strconv.FormatFloat(d[event][day], 'f', -1, 64)})
		}
	}
	cw.Flush()
	return cw.Error()
}
