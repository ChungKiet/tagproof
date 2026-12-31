package api

import (
	"context"
	"slices"
	"strings"
	"time"

	"tagproof/server/internal/diff"
	"tagproof/server/internal/recon"
	"tagproof/server/internal/store"
)

// Two things are known about a gap in the orders: when and where it is (from real orders), and what the checks of the
// site saw at that time. They are put next to each other. That they are close in time is a hint, not a proof.

const (
	lookBefore = 3 * 24 * time.Hour // a change is noticed, and a scan runs, some time apart from the first missing order
	lookAfter  = 2 * 24 * time.Hour // to the end of the day after
	maxLook    = 5
)

type lookRow struct {
	recon.Focus
	Where, When string
	Changes     []store.Scan // of the site: deploys, and new versions of a container or theme
	Problems    []problemRow
	Note        string
}

// deviceFits says whether a check on this device visits the shop as the customers of that place do. known is false for
// places that no check stands for, such as a channel or another browser.
func deviceFits(dimension, value, device string) (fits, known bool) {
	is := map[string][]string{
		"desktop-chrome": {"desktop", "chrome"}, "desktop-safari": {"desktop", "safari"}, "desktop-firefox": {"desktop", "firefox"},
		"iphone": {"mobile", "safari"}, "android": {"mobile", "chrome"}, "ipad": {"tablet", "safari"},
	}
	at := map[string]int{"device": 0, "browser": 1}
	i, ok := at[dimension]
	if !ok {
		return false, false
	}
	value = strings.ToLower(value)
	if value == "phone" || value == "smartphone" {
		value = "mobile"
	}
	for _, x := range is {
		known = known || x[i] == value
	}
	x := is[device]
	return x != nil && x[i] == value, known
}

func (s *Server) look(ctx context.Context, project int64, res *recon.Result, d recon.Destination) ([]lookRow, error) {
	var out []lookRow
	for _, f := range d.Focus[:min(maxLook, len(d.Focus))] {
		row := lookRow{Focus: f, Where: "All orders of these days"}
		dimension, value := f.Dimension, f.Value
		if dimension != "" {
			row.Where = strings.ToUpper(dimension[:1]) + dimension[1:] + " " + value
		} else if f.Mostly != nil {
			dimension, value = f.Mostly.Dimension, f.Mostly.Value
		}
		begin, end := res.Period[0], res.Period[1]
		if w := f.Window; w != nil {
			begin, end = w.From, w.To
			switch {
			case w.Open:
				row.When = "since " + dayText(w.From)
			case w.From == w.To:
				row.When = "on " + dayText(w.From)
			default:
				row.When = dayText(w.From) + " to " + dayText(w.To)
			}
			if f.Dimension != "" {
				row.When = "most of them " + row.When
			}
		}
		from, err1 := time.Parse(time.DateOnly, begin)
		to, err2 := time.Parse(time.DateOnly, end)
		if err1 != nil || err2 != nil {
			out = append(out, row)
			continue
		}
		to = to.Add(lookAfter)
		if f.Window != nil {
			from = from.Add(-lookBefore)
		}
		scans, err := s.Store.ScansBetween(ctx, project, from, to)
		if err != nil {
			return nil, err
		}
		incidents, err := s.Store.IncidentsDuring(ctx, project, from, to)
		if err != nil {
			return nil, err
		}
		_, known := deviceFits(dimension, value, "")
		var near []store.Incident
		for _, x := range incidents {
			fits, _ := deviceFits(dimension, value, x.Device)
			switch {
			case x.Rule == diff.NotChecked, !slices.Contains(vendorsOf(x.Finding), d.Name):
			case dimension != "" && known && !fits: // the other customers are not missing
			case f.Window != nil && x.FirstAt.Before(from): // older than the gap
			case f.Window == nil && !known: // no check stands for these customers
			default:
				near = append(near, x)
			}
		}
		row.Problems = problemRows(near)
		row.Problems = row.Problems[:min(maxLook, len(row.Problems))]
		visited := false // by a check that stands for these customers, or by any if no place is named
		for _, sc := range scans {
			if f.Window != nil && sc.Trigger == "deploy" && sc.QueuedAt.Before(dayAfter(f.Window.From)) && len(row.Changes) < maxLook {
				row.Changes = append(row.Changes, sc)
			}
			for _, part := range sc.Parts {
				_, device, _ := strings.Cut(part.ID, "|")
				fits, _ := deviceFits(dimension, value, device)
				visited = visited || part.State == "done" && (fits || !known)
			}
		}
		row.Note = lookNote(row, known, visited)
		out = append(out, row)
	}
	return out, nil
}

func dayAfter(day string) time.Time {
	t, _ := time.Parse(time.DateOnly, day)
	return t.Add(lookAfter)
}

func dayText(day string) string {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return day
	}
	return t.Format("2 Jan 2006")
}

func lookNote(row lookRow, known, visited bool) string {
	switch {
	case len(row.Changes)+len(row.Problems) > 0:
		return "Close in time is a hint, not a proof. Start there, and check it with a test order."
	case row.Window == nil && !known:
		return "No check of this project visits the shop the way these customers do. Place a test order there."
	case !visited && known:
		return "TagProof has no finished check from that time that visits the shop the way these customers do, so it cannot say what they met."
	case !visited:
		return "TagProof has no finished check of the site from that time, so it cannot say what happened there."
	case row.Window != nil:
		return "No change was reported, and the checks found no new problem around then. They stop before a purchase unless a test order is set up, so the page after the payment is still to be checked."
	}
	return "The checks of the site saw nothing wrong there. They stop before a purchase unless a test order is set up, so the page after the payment is still to be checked."
}
