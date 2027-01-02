package pull

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"tagproof/server/internal/recon"
	"tagproof/server/internal/store"
)

// edge is how long before and after a time without data an order and its purchase can lie on different sides of it.
const edge = 10 * time.Minute

// Orders are the stored orders of a shop, with the times that are not there.
func Orders(ctx context.Context, st *store.Store, c *store.Connection) (*recon.Orders, error) {
	loaded, err := loadedDays(ctx, st, c)
	if err != nil {
		return nil, err
	}
	zone, err := time.LoadLocation(c.Zone)
	if err != nil {
		return nil, err
	}
	out := &recon.Orders{}
	out.Covers, out.Gaps = coverage(loaded, notes(ctx, st, c), "Shopify", 0, edge)
	out.Covers.From = out.Covers.From.Add(edge)
	at := map[string]int{} // an order is there once, also if the shop changed its time zone in between
	when := map[string]time.Time{}
	for _, d := range loaded {
		pages, err := unpack(d.Pages)
		if err != nil {
			return nil, fmt.Errorf("orders of %s: %w", d.Day, err)
		}
		got, err := recon.FromShopify(pages, zone)
		if err != nil {
			return nil, fmt.Errorf("orders of %s: %w", d.Day, err)
		}
		out.IDColumns = got.IDColumns
		for _, o := range got.List {
			i, twice := at[o.RawID]
			switch {
			case !twice:
				at[o.RawID], when[o.RawID] = len(out.List), *d.LoadedAt
				out.List = append(out.List, o)
			case d.LoadedAt.After(when[o.RawID]):
				out.List[i], when[o.RawID] = o, *d.LoadedAt
			}
		}
	}
	out.Lines = len(out.List)
	return out, nil
}

// Purchases are the stored purchases of GA4, with the times that are not there or not final.
func Purchases(ctx context.Context, st *store.Store, c *store.Connection) (*recon.Purchases, error) {
	loaded, err := loadedDays(ctx, st, c)
	if err != nil {
		return nil, err
	}
	out := &recon.Purchases{Loaded: true, Delay: recon.ReportDelay, Columns: map[string]int{}}
	out.Covers, out.Gaps = coverage(loaded, notes(ctx, st, c), "GA4", edge, 0)
	out.Covers.To = out.Covers.To.Add(-edge)
	for _, d := range loaded {
		pages, err := unpack(d.Pages)
		if err != nil {
			return nil, fmt.Errorf("purchases of %s: %w", d.Day, err)
		}
		got, err := recon.FromGA4(pages, d.Day, d.Day)
		if err != nil {
			return nil, fmt.Errorf("purchases of %s: %w", d.Day, err)
		}
		out.List = append(out.List, got.List...)
		out.Rows += got.Rows
		if out.Incomplete == "" {
			out.Incomplete = got.Incomplete
		}
		if from := d.LoadedAt.Add(time.Nanosecond - Working); from.Before(d.To) { // later than, as for files
			out.Waiting = append(out.Waiting, recon.Span{From: later(from, d.From), To: d.To})
		}
	}
	return out, nil
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// ErrNothing is returned when no day of a source is there yet.
var ErrNothing = errors.New("nothing has been loaded yet")

func loadedDays(ctx context.Context, st *store.Store, c *store.Connection) ([]store.SourceDay, error) {
	loaded, err := st.SourceDays(ctx, c.ID, true)
	if err == nil && len(loaded) == 0 {
		err = ErrNothing
	}
	return loaded, err
}

func notes(ctx context.Context, st *store.Store, c *store.Connection) map[string]string {
	out := map[string]string{}
	all, _ := st.SourceDays(ctx, c.ID, false)
	for _, d := range all {
		if d.LoadedAt == nil && d.Note != "" {
			out[d.Day] = d.Note
		}
	}
	return out
}

// coverage is the time from the first to the last day that is there, and what is missing in between.
func coverage(loaded []store.SourceDay, why map[string]string, name string, before, after time.Duration) (all recon.Span, gaps []recon.Gap) {
	all = recon.Span{From: loaded[0].From, To: loaded[len(loaded)-1].To.Add(-time.Nanosecond)}
	for i := 1; i < len(loaded); i++ {
		from, to := loaded[i-1].To, loaded[i].From
		if !from.Before(to) {
			continue
		}
		text := name + " was not loaded for this day yet"
		for day, note := range why {
			if day > loaded[i-1].Day && day < loaded[i].Day {
				text = strings.TrimSuffix(note, ".")
				break
			}
		}
		gaps = append(gaps, recon.Gap{Span: recon.Span{From: from.Add(-before), To: to.Add(after)}, Why: text})
	}
	return all, gaps
}

// LoadedDay holds only the metadata needed to check daily coverage. A zero count
// is meaningful. An absent date has no successful load.
type LoadedDay struct {
	From, To                 time.Time
	Count                    int
	Final, Incomplete, Retry bool
}

// Freshness is how far a source has come.
type Freshness struct {
	Calendar    map[string]LoadedDay `json:"-"`
	First, Last string               // the days that are there
	Loaded      int
	Missing     []string // days in between, and after the last one, that are not there
	Count       int      // orders or purchases
	Waiting     bool     // the last days may still change
	Late        string   // why nobody should wait for it without looking; empty: it is on time
	Days        int      // that are wanted
}

// LateAfter is how many days may be missing at the end before a source is called late: one can always be on its way.
const LateAfter = 2

// State says what is there of a connection at the given time.
func State(ctx context.Context, st *store.Store, c *store.Connection, now time.Time) (Freshness, error) {
	var f Freshness
	all, err := st.SourceDays(ctx, c.ID, false)
	if err != nil {
		return f, err
	}
	f.Calendar = make(map[string]LoadedDay, len(all))
	for _, d := range all {
		if d.LoadedAt == nil {
			continue
		}
		if f.First == "" {
			f.First = d.Day
		}
		f.Last = d.Day
		settled := final(c.Kind, Span{d.From, d.To}, *d.LoadedAt)
		f.Calendar[d.Day] = LoadedDay{From: d.From, To: d.To, Count: d.Count, Final: settled, Incomplete: d.Incomplete != "", Retry: d.Stale || d.Note != ""}
		f.Loaded++
		f.Count += d.Count
		f.Waiting = f.Waiting || !settled
	}
	zone, err := time.LoadLocation(c.Zone)
	if err != nil {
		return f, err
	}
	behind := 0
	if f.First != "" {
		for _, d := range days(zone, now, longest) {
			if d.Name() < f.First {
				break
			}
			if _, ok := f.Calendar[d.Name()]; !ok {
				f.Missing = append(f.Missing, d.Name())
				if d.Name() > f.Last {
					behind++
				}
			}
		}
		slices.Reverse(f.Missing)
	}
	switch {
	case NeedsPerson(c.State):
		f.Late = c.Message
	case behind >= LateAfter || f.First == "" && c.Fails > 3:
		f.Late = c.Message
		if f.Late == "" {
			f.Late = "It was not loaded for some days."
		}
	}
	return f, nil
}
