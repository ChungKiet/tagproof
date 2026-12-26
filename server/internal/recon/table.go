package recon

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// Reading says how to read a file where the file itself leaves it open.
type Reading struct {
	Columns map[string]string // field ("id", "created", ...) to the header of its column; the rest is found by name
	Zone    *time.Location    // of times written without one; nil: UTC
}

// Problem is something wrong with one line. It never repeats a name or an address the line may hold.
type Problem struct {
	Line   int    `json:"line"`
	Column string `json:"column,omitempty"`
	Text   string `json:"text"`
}

func (p Problem) String() string {
	if p.Column == "" {
		return fmt.Sprintf("line %d: %s", p.Line, p.Text)
	}
	return fmt.Sprintf("line %d, column %s: %s", p.Line, p.Column, p.Text)
}

// Unreadable is the error of a file with lines that cannot be read. Such a file is refused whole: leaving lines out
// would change the numbers without a word.
type Unreadable struct {
	File     string
	Problems []Problem // the first ones
	Count    int
}

const keptProblems = 50

func (u *Unreadable) Error() string {
	var out []string
	for _, p := range u.Problems[:min(3, len(u.Problems))] {
		out = append(out, p.String())
	}
	s := u.File + " " + strings.Join(out, "; ")
	if n := u.Count - len(out); n > 0 {
		s += fmt.Sprintf("; and %d more", n)
	}
	return s
}

func (u *Unreadable) add(line int, column, format string, a ...any) {
	u.Count++
	if len(u.Problems) < keptProblems {
		u.Problems = append(u.Problems, Problem{line, column, fmt.Sprintf(format, a...)})
	}
}

func (u *Unreadable) err() error {
	if u.Count == 0 {
		return nil
	}
	return u
}

// table reads delimited text as shops, analytics tools and spreadsheet programs write it: comma, semicolon or tab,
// UTF-8 or UTF-16, with or without a heading above the table (GA4 writes one that starts with #).
type table struct {
	Header  []string
	Heading []string // the lines above the header
	cr      *csv.Reader
	skipped int
	lines   int // the column with the line in the original file, -1: this is the original
}

const peekSize = 1 << 20

func utf8Of(r io.Reader) (*bufio.Reader, error) {
	br := bufio.NewReaderSize(r, peekSize)
	bom, _ := br.Peek(2)
	little := bytes.Equal(bom, []byte{0xff, 0xfe})
	if !little && !bytes.Equal(bom, []byte{0xfe, 0xff}) {
		return br, nil
	}
	b, err := io.ReadAll(br)
	if err != nil {
		return nil, err
	}
	u := make([]uint16, 0, len(b)/2)
	for i := 2; i+1 < len(b); i += 2 {
		if little {
			u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
		} else {
			u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
		}
	}
	return bufio.NewReaderSize(strings.NewReader(string(utf16.Decode(u))), peekSize), nil
}

// openTable finds the header: the first line for which one of the tests holds, trying the first test on every line
// before the second.
func openTable(r io.Reader, tests ...func(header []string) bool) (*table, error) {
	br, err := utf8Of(r)
	if err != nil {
		return nil, err
	}
	head, err := br.Peek(peekSize)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, bufio.ErrBufferFull) {
		return nil, err
	}
	if len(bytes.TrimSpace(head)) == 0 {
		return nil, errors.New("the file is empty")
	}
	lines := bytes.SplitAfter(head, []byte("\n"))
	for _, test := range tests {
		at := 0
		for i, l := range lines {
			for _, comma := range ",;\t|" {
				rec := splitLine(l, comma)
				if len(rec) == 0 || !test(rec) {
					continue
				}
				if _, err := br.Discard(at); err != nil {
					return nil, err
				}
				t := &table{skipped: i, cr: csv.NewReader(br)}
				for _, h := range lines[:i] {
					t.Heading = append(t.Heading, strings.TrimSpace(string(h)))
				}
				t.cr.Comma, t.cr.FieldsPerRecord = comma, -1
				t.Header, err = t.cr.Read()
				if err == nil {
					t.Header[0] = strings.TrimPrefix(t.Header[0], "\ufeff")
				}
				t.lines = slices.Index(t.Header, lineColumn)
				return t, err
			}
			at += len(l)
		}
	}
	return nil, errNoHeader
}

var errNoHeader = errors.New("no line with the needed columns")

func splitLine(l []byte, comma rune) []string {
	cr := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(l, []byte("\ufeff"))))
	cr.Comma, cr.FieldsPerRecord = comma, -1
	rec, err := cr.Read()
	if err != nil {
		return nil
	}
	return rec
}

// next returns the next row and its line in the file, io.EOF at the end of the table.
func (t *table) next() ([]string, int, error) {
	rec, err := t.cr.Read()
	if err != nil {
		var pe *csv.ParseError
		if errors.As(err, &pe) {
			return nil, pe.StartLine + t.skipped, pe.Err
		}
		return nil, 0, err
	}
	line, _ := t.cr.FieldPos(0)
	if len(rec) == 1 && len(t.Header) > 1 && (rec[0] == "#" || strings.HasPrefix(rec[0], "# ")) {
		return nil, 0, io.EOF // GA4 writes another table below
	}
	if n, err := strconv.Atoi(at(rec, t.lines)); err == nil {
		return rec, n, nil
	}
	return rec, line + t.skipped, nil
}

func isTotal(rec []string) bool {
	return slices.ContainsFunc(rec, func(c string) bool {
		switch strings.ToLower(strings.TrimSpace(c)) {
		case "grand total", "total", "totals":
			return true
		}
		return false
	})
}

func blank(rec []string) bool {
	return !slices.ContainsFunc(rec, func(c string) bool { return strings.TrimSpace(c) != "" })
}

// has says whether every field has a column.
func has(cols map[string]int, fields ...string) bool {
	return !slices.ContainsFunc(fields, func(f string) bool { _, ok := cols[f]; return !ok })
}

// columnsOf is columns with the ones chosen by hand on top.
func columnsOf(header []string, aliases map[string][]string, chosen map[string]string) map[string]int {
	out := columns(header, aliases)
	for field, name := range chosen {
		if _, known := aliases[field]; !known {
			continue
		}
		if name == "" { // there is none, whatever the names look like
			delete(out, field)
		} else if i := slices.IndexFunc(header, func(h string) bool { return strings.EqualFold(cleanHeader(h), cleanHeader(name)) }); i >= 0 {
			out[field] = i
		}
	}
	return out
}

func cleanHeader(h string) string { return strings.TrimSpace(strings.TrimPrefix(h, "\ufeff")) }

// chosenThere refuses a file that lacks a column chosen by hand: another one that looks right could mean something else.
func chosenThere(file string, header []string, chosen map[string]string) error {
	for _, field := range slices.Sorted(maps.Keys(chosen)) {
		name := cleanHeader(chosen[field])
		if name != "" && !slices.ContainsFunc(header, func(h string) bool { return strings.EqualFold(cleanHeader(h), name) }) {
			return fmt.Errorf("%s: the column %q is not in the file", file, name)
		}
	}
	return nil
}
