package reconsvc

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"time"

	"tagproof/server/internal/recon"
	"tagproof/server/internal/reconrun"
	"tagproof/server/internal/store"
)

// File is what an orders file or the purchases of a tool hold, before anything is compared.
type File struct {
	Export     bool // a GA4 BigQuery export: nothing to choose
	Look       recon.Look
	Kept       []string // columns that are stored
	NotKept    []string // and the ones that are not
	IDColumns  []string // columns with an order id, if there are several
	Count      int      // orders, or purchases
	Rows       int
	NoID       int // rows without an order id
	Days       [2]string
	NoZone     bool // its times do not say their time zone
	Locked     bool // no order ids
	Currencies []string
	Orders     []recon.Order
	Purchases  []recon.Hit

	// Copy writes what is kept of the file. It says how many email addresses were left out.
	Copy func(w io.Writer, r io.Reader) (emails int, err error)
}

// ZoneOf is the time zone of the times in a source that say none.
func ZoneOf(p *store.Project, src store.ReconSource) *time.Location {
	zone, err := time.LoadLocation(cmp.Or(src.Zone, p.Timezone))
	if err != nil {
		return time.UTC
	}
	return zone
}

func reading(p *store.Project, src store.ReconSource) recon.Reading {
	return recon.Reading{Columns: src.Columns, Zone: ZoneOf(p, src)}
}

// Read reads the file of a source. The error says which lines or columns are wrong; what is known of the file is
// returned with it, so that a person can choose other columns.
func Read(file string, src store.ReconSource, p *store.Project) (*File, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, errors.New("the file is not there any more, upload it again")
	}
	defer f.Close()
	out := &File{}
	again := func() { f.Seek(0, io.SeekStart) }
	how := reading(p, src)
	if src.Role == "daily" {
		counts, err := recon.LoadDailyCSV(f)
		if err != nil {
			return out, err
		}
		days := map[string]bool{}
		for _, of := range counts {
			for d := range of {
				days[d] = true
			}
			out.Count += len(of)
		}
		if out.Count == 0 {
			return out, errors.New("the file has a header and no rows")
		}
		out.Days = ends(slices.Sorted(maps.Keys(days)))
		out.Copy = func(w io.Writer, _ io.Reader) (int, error) { return 0, counts.WriteDaily(w) }
		return out, nil
	}
	if reconrun.IsGA4Export(file) {
		out.Export = true
		if first, _ := bufio.NewReader(f).Peek(1); string(first) == "[" {
			return out, errors.New("this is one JSON list. Export it as newline-delimited JSON (JSONL): one event per line")
		}
		again()
		got, daily, err := recon.LoadGA4Export(f)
		if err != nil {
			return out, err
		}
		if len(daily) == 0 {
			return out, errors.New("no event with a name and a date is in the file: is it the GA4 export?")
		}
		out.purchases(got, how.Zone)
		out.Copy = recon.CopyExport
		return out, nil
	}
	if out.Look, err = recon.LookAt(f, src.Role == "tracked", src.Columns); err != nil {
		return out, err
	}
	again()
	if src.Role == "tracked" {
		got, err := recon.ReadPurchases(f, src.Name, how)
		if err != nil {
			return out, err
		}
		out.keeps(got.Kept())
		out.purchases(got, how.Zone)
		out.Copy = got.Copy
		out.NoZone = out.NoZone || !got.Covers.From.IsZero() // the dates in the heading of a report
		if got.Rows == 0 {
			return out, errors.New("the file has a header and no rows")
		}
		return out, nil
	}
	got, err := recon.ReadOrders(f, how)
	if err != nil {
		return out, err
	}
	out.keeps(got.Kept())
	out.Copy, out.Count, out.Rows, out.NoID, out.NoZone = got.Copy, len(got.List), got.Lines, len(got.NoID), got.NoZone
	out.IDColumns, out.Orders = got.IDColumns, got.List
	var days []string
	seen := map[string]bool{}
	for _, o := range got.List {
		days = append(days, day(o.Created, o.Precision, how.Zone))
		if o.Currency != "" {
			seen[o.Currency] = true
		}
	}
	slices.Sort(days)
	out.Days, out.Currencies = ends(days), slices.Sorted(maps.Keys(seen))
	if len(got.List) == 0 {
		if got.Lines > 0 {
			return out, errors.New("no row has an order number")
		}
		return out, errors.New("the file has a header and no rows")
	}
	return out, nil
}

func (f *File) keeps(kept []string) {
	f.Kept = kept
	for _, h := range f.Look.Header {
		if !slices.Contains(kept, h) {
			f.NotKept = append(f.NotKept, h)
		}
	}
}

func (f *File) purchases(p *recon.Purchases, zone *time.Location) {
	f.Count, f.Rows, f.NoZone, f.Purchases = len(p.List), p.Rows, p.NoZone, p.List
	seen := map[string]bool{}
	var days []string
	for _, h := range p.List {
		if h.TxnID == "" {
			f.NoID++
		}
		if h.Currency != "" {
			seen[h.Currency] = true
		}
		if !h.Time.IsZero() {
			days = append(days, day(h.Time, h.Precision, zone))
		}
	}
	for _, t := range []time.Time{p.Covers.From, p.Covers.To} {
		if !t.IsZero() {
			days = append(days, day(t, recon.Exact, zone))
		}
	}
	slices.Sort(days)
	f.Days, f.Currencies = ends(days), slices.Sorted(maps.Keys(seen))
	f.Locked = p.NoIDs || len(p.List) > 0 && f.NoID == len(p.List)
}

func day(t time.Time, p recon.Precision, zone *time.Location) string {
	if p == recon.Exact && zone != nil {
		t = t.In(zone)
	}
	return t.Format(time.DateOnly)
}

func ends(days []string) [2]string {
	if len(days) == 0 {
		return [2]string{}
	}
	return [2]string{days[0], days[len(days)-1]}
}

// Keep reads the file at from, writes what a comparison needs of it to to, and notes in src what it holds. Names,
// addresses and everything else the shop put into the export is not in the copy.
func Keep(from, to string, src *store.ReconSource, p *store.Project) (*File, error) {
	f, err := Read(from, *src, p)
	if err != nil {
		return f, err
	}
	in, err := os.Open(from)
	if err != nil {
		return f, err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return f, err
	}
	emails, err := f.Copy(out, in)
	if err = errors.Join(err, out.Close()); err != nil {
		return f, err
	}
	// What counts is what a run will read.
	kept, err := Read(to, *src, p)
	if err != nil {
		if emails > 0 {
			return f, fmt.Errorf("%w. %d email addresses stood in the chosen columns and are not stored", err, emails)
		}
		return f, err
	}
	src.Count, src.Days, src.Locked = kept.Count, kept.Days, kept.Locked
	return f, nil
}
