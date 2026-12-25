package api

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"

	"tagproof/server/internal/store"
)

// ---------- deadband: one column of dots per scan ----------
//
// Above the baseline: hits captured (what the tools received).
// Below the baseline: problems (errors, then warnings).
// A dot stands for a fixed number of hits or problems, printed in the legend,
// so columns compare at a glance without an axis.

type dbDot struct {
	X, Y  int
	Class string // h (hit), e (error), w (warning)
}

type dbCol struct {
	ID                        int64
	X, Slot, Top, Height, Mid int
	Hits, Errors, Warnings    int
	When, Deploy, Label       string
	Dots                      []dbDot
	Mark                      *dbMark
}

// dbMark is a chip pinned above a column: a deploy, or the scan where the gate flipped.
type dbMark struct {
	Text, Class    string // Class: dep, bad, ok
	X, Y, W, LineY int
}

type deadband struct {
	W, H, Left, Base, Dot   int
	HitUnit, ProblemUnit    int
	Cols                    []dbCol
	UpLabelY, DownLabelY    int
	MaxUp, MaxDown, Columns int
	Link                    bool // columns link to their scan
}

const (
	dbPitch   = 9 // dot + gap
	dbDotSize = 7
	dbUp      = 8  // most dots above the line
	dbDown    = 10 // most dots below the line
	dbBand    = 14 // empty band around the baseline
	dbTopPad  = 14
	dbLabelsH = 24
	dbChipH   = 16
	dbChipRow = 20
)

// chipWidth estimates the width of a chip's pixel-font text.
func chipWidth(text string) int { return len([]rune(text))*7 + 14 }

func ceilDiv(a, b int) int {
	if b <= 0 {
		return 0
	}
	return (a + b - 1) / b
}

// buildDeadband lays out completed scans, oldest first, at most n of them.
func buildDeadband(scans []store.Scan, n, width int) *deadband {
	var done []store.Scan
	for i := len(scans) - 1; i >= 0; i-- {
		if scans[i].Done() {
			done = append(done, scans[i])
		}
	}
	if len(done) > n {
		done = done[len(done)-n:]
	}
	if len(done) < 2 {
		return nil
	}
	maxHits, maxProblems := 1, 1
	for _, s := range done {
		maxHits = max(maxHits, s.Hits)
		maxProblems = max(maxProblems, s.Errors+s.Warnings)
	}
	d := &deadband{W: width, Left: 96, Dot: dbDotSize}
	slot := (d.W - d.Left) / len(done)
	perCol := max(1, min(5, (slot-8)/dbPitch)) // dots side by side in one column
	// the busiest scan fills its side of the chart
	d.HitUnit, d.ProblemUnit = ceilDiv(maxHits, dbUp*perCol), ceilDiv(maxProblems, dbDown*perCol)

	// Chips first: they decide how much room the top needs. A chip that would
	// overlap its left neighbour drops to a second row.
	marks := make([]*dbMark, len(done))
	rows, lastEnd := 0, []int{-1 << 30, -1 << 30}
	for i, s := range done {
		var m *dbMark
		switch {
		case s.Trigger == "deploy":
			ref, _, _ := strings.Cut(s.TriggerRef, " (was ")
			m = &dbMark{Text: clip("deploy "+ref, 40), Class: "dep"}
		case i > 0 && s.Status != done[i-1].Status && s.Status == store.StatusFailed:
			m = &dbMark{Text: "broke #" + strconv.FormatInt(s.ID, 10), Class: "bad"}
		case i > 0 && s.Status != done[i-1].Status && s.Status == store.StatusPassed:
			m = &dbMark{Text: "fixed #" + strconv.FormatInt(s.ID, 10), Class: "ok"}
		}
		if m == nil {
			continue
		}
		m.Text = strings.TrimSpace(m.Text)
		m.W = chipWidth(m.Text)
		m.X = min(d.Left+i*slot+2, d.W-m.W-1) // the newest scans are at the right edge
		row := 0
		if m.X < lastEnd[0]+6 {
			row = 1
		}
		if row == 1 && m.X < lastEnd[1]+6 {
			row = 0 // both rows busy: let it overlap the older chip on top
		}
		m.Y = 4 + row*dbChipRow
		lastEnd[row] = m.X + m.W
		rows = max(rows, row+1)
		marks[i] = m
	}
	top := dbTopPad + rows*dbChipRow
	d.Base = top + dbUp*dbPitch + dbBand/2
	d.H = d.Base + dbBand/2 + dbDown*dbPitch + dbLabelsH
	d.UpLabelY, d.DownLabelY = d.Base-dbBand/2-dbPitch*dbUp/2, d.Base+dbBand/2+dbPitch*dbDown/2
	every := max(len(done)/10, 1)
	for i, s := range done {
		x0 := d.Left + i*slot + (slot-perCol*dbPitch)/2
		c := dbCol{ID: s.ID, X: d.Left + i*slot, Slot: slot, Top: top - 6, Height: d.H - dbLabelsH - top + 12,
			Hits: s.Hits, Errors: s.Errors, Warnings: s.Warnings, When: clock(s.FinishedAt), Mid: d.Left + i*slot + slot/2}
		if s.Trigger == "deploy" {
			c.Deploy = cmp.Or(s.TriggerRef, "deploy")
		}
		if m := marks[i]; m != nil {
			m.LineY = m.Y + dbChipH
			c.Mark = m
		}
		if i%every == 0 || i == len(done)-1 {
			c.Label = "#" + strconv.FormatInt(s.ID, 10)
		}
		// hits stack upwards
		up := min(ceilDiv(s.Hits, d.HitUnit), dbUp*perCol)
		for k := 0; k < up; k++ {
			row, col := k/perCol, k%perCol
			c.Dots = append(c.Dots, dbDot{x0 + col*dbPitch, d.Base - dbBand/2 - (row+1)*dbPitch + 1, "h"})
		}
		// problems hang downwards: errors first, then warnings
		e := ceilDiv(s.Errors, d.ProblemUnit)
		w := ceilDiv(s.Warnings, d.ProblemUnit)
		for k := 0; k < min(e+w, dbDown*perCol); k++ {
			row, col := k/perCol, k%perCol
			cl := "e"
			if k >= e {
				cl = "w"
			}
			c.Dots = append(c.Dots, dbDot{x0 + col*dbPitch, d.Base + dbBand/2 + row*dbPitch + 1, cl})
		}
		d.Cols = append(d.Cols, c)
	}
	d.Columns = len(d.Cols)
	d.Link = true
	return d
}

// sampleScans is the made-up history drawn on the sign-in page.
func sampleScans() []store.Scan {
	type p struct{ hits, errs, warns int }
	data := []p{{92, 0, 2}, {94, 0, 2}, {93, 0, 1}, {95, 0, 2}, {92, 0, 2}, {70, 41, 6}, {68, 66, 8}, {66, 66, 8}, {67, 52, 6}, {88, 12, 4},
		{91, 0, 2}, {93, 0, 2}, {94, 0, 1}, {92, 0, 2}, {95, 0, 2}, {93, 3, 2}, {94, 0, 2}, {90, 0, 2}, {93, 0, 1}, {94, 0, 2}}
	out := make([]store.Scan, 0, len(data))
	for i := len(data) - 1; i >= 0; i-- { // newest first, like ListScans
		x := data[i]
		st := store.StatusPassed
		if x.errs > 0 {
			st = store.StatusFailed
		}
		out = append(out, store.Scan{ID: int64(i + 1), Status: st, Hits: x.hits, Errors: x.errs, Warnings: x.warns})
	}
	return out
}

// ---------- squares: one small square per problem ----------

type squares struct {
	Cells []string // e / w / o
	More  int
}

// squaresFor draws up to limit squares for errors then warnings; a clean check gets one "o".
func squaresFor(errs, warns, limit int) squares {
	var s squares
	for range min(errs, limit) {
		s.Cells = append(s.Cells, "e")
	}
	for range min(warns, limit-len(s.Cells)) {
		s.Cells = append(s.Cells, "w")
	}
	s.More = errs + warns - len(s.Cells)
	if errs+warns == 0 {
		s.Cells = []string{"o"}
	}
	return s
}

func unitText(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
