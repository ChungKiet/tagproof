package api

import (
	"testing"

	"tagproof/server/internal/store"
)

func TestDeadbandScalesToTheBusiestScan(t *testing.T) {
	scans := []store.Scan{ // newest first, like ListScans
		{ID: 4, Status: store.StatusRunning},
		{ID: 3, Status: store.StatusFailed, Hits: 60, Errors: 30, Warnings: 10},
		{ID: 2, Status: store.StatusPassed, Hits: 90},
		{ID: 1, Status: store.StatusPassed, Hits: 30, Warnings: 1},
	}
	d := buildDeadband(scans, 30, 960)
	if d == nil || len(d.Cols) != 3 {
		t.Fatalf("want 3 completed columns, got %+v", d)
	}
	if d.Cols[0].ID != 1 || d.Cols[2].ID != 3 {
		t.Fatalf("columns not oldest first: %d..%d", d.Cols[0].ID, d.Cols[2].ID)
	}
	count := func(c dbCol, class string) (n int) {
		for _, x := range c.Dots {
			if x.Class == class {
				n++
				if class == "h" && x.Y >= d.Base || class != "h" && x.Y <= d.Base {
					t.Fatalf("%s dot on the wrong side of the baseline: y=%d base=%d", class, x.Y, d.Base)
				}
			}
		}
		return n
	}
	perCol := min(5, ((d.W-d.Left)/3-8)/dbPitch)
	if got, room := count(d.Cols[1], "h"), dbUp*perCol; got != ceilDiv(90, d.HitUnit) || got > room || got*2 <= room {
		t.Fatalf("busiest scan should mostly fill the top: %d dots of %d (unit %d)", got, room, d.HitUnit)
	}
	if e, w := count(d.Cols[2], "e"), count(d.Cols[2], "w"); e+w > dbDown*perCol || (e+w)*2 <= dbDown*perCol || e <= w {
		t.Fatalf("problems: %d errors + %d warnings dots", e, w)
	}
	if got := count(d.Cols[0], "w"); got != 1 {
		t.Fatalf("a single warning still shows one dot, got %d", got)
	}
	if buildDeadband(scans[:2], 30, 960) != nil {
		t.Fatal("one completed scan is not a trend")
	}
}

func TestSquares(t *testing.T) {
	if s := squaresFor(0, 0, 30); len(s.Cells) != 1 || s.Cells[0] != "o" {
		t.Fatalf("clean: %+v", s)
	}
	s := squaresFor(28, 5, 30)
	if len(s.Cells) != 30 || s.More != 3 || s.Cells[27] != "e" || s.Cells[29] != "w" {
		t.Fatalf("capped: %+v", s)
	}
}
