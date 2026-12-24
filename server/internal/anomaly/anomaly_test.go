package anomaly_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/anomaly"
	"tagproof/server/internal/recon/demo"
)

func TestDetectsPlantedIncidentsOnly(t *testing.T) {
	d := demo.Generate(7, 63)
	res := anomaly.Detect(d.Daily, anomaly.DefaultRatios, anomaly.DefaultOptions())
	inc, bot := d.Truth.IncidentStart.Format(time.DateOnly), d.Truth.BotDay.Format(time.DateOnly)

	found := map[string]bool{}
	for _, i := range res.Incidents {
		t.Logf("%s %s %s..%s (%d d) actual %.2f expected %.2f change %+.0f%% z %.1f", i.Series, i.Direction, i.Start, i.End, i.Days, i.Actual, i.Expected, i.Change*100, i.PeakZ)
		key := fmt.Sprintf("%s|%s|%s", i.Series, i.Direction, i.Start)
		found[key] = true
	}
	want := []string{
		"purchase / begin_checkout|drop|" + inc, // the broken purchase tag: clear in the funnel ratio
		"view_item|spike|" + bot,                // bot traffic
		"add_to_cart / view_item|drop|" + bot,   // ... which converts at half the usual rate
	}
	// The raw purchase count may or may not cross the line (a 35-40% drop against ~15% daily noise);
	// it is allowed, nothing else is.
	allowed := map[string]bool{"purchase|drop|" + inc: true}
	for _, w := range want {
		if !found[w] {
			t.Errorf("missing incident %s", w)
		}
		allowed[w] = true
	}
	for k := range found {
		if !allowed[k] {
			t.Errorf("false positive: %s", k)
		}
	}
	for _, i := range res.Incidents {
		if i.Series == "purchase / begin_checkout" && (i.Days != d.Truth.IncidentDays || i.Change > -0.25) {
			t.Errorf("funnel incident should span the %d broken days with a clear drop: %+v", d.Truth.IncidentDays, i)
		}
	}
}

func TestZeroDaysCountAndSparseSeriesAreSkipped(t *testing.T) {
	counts := map[string]map[string]float64{"purchase": {}, "rare": {}}
	start := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	for i := range 35 {
		day := start.AddDate(0, 0, i).Format(time.DateOnly)
		if i != 30 { // tracking completely dead on day 30: no rows at all
			counts["purchase"][day] = 100 + float64(i%3)
		}
		counts["rare"][day] = float64(i % 4) // too small to judge
	}
	res := anomaly.Detect(counts, nil, anomaly.DefaultOptions())
	if len(res.Incidents) != 1 || res.Incidents[0].Series != "purchase" || res.Incidents[0].Direction != "drop" ||
		res.Incidents[0].Start != start.AddDate(0, 0, 30).Format(time.DateOnly) || res.Incidents[0].Actual != 0 {
		t.Fatalf("incidents: %+v", res.Incidents)
	}
	// Nothing is judged before three weeks of history exist.
	for _, p := range res.Series[0].Points[:21] {
		if p.Judged {
			t.Fatalf("judged %s without enough history", p.Day)
		}
	}
}

// Calibration across many generated shops: every planted incident is found and false alarms stay rare.
// (Measured while tuning, 100 seeds: threshold 4 gave 43 false alarms, 5 gives 5, none missed.)
func TestCalibrationAcrossSeeds(t *testing.T) {
	missed, falseAlarms, judged := 0, 0, 0
	for seed := uint64(1); seed <= 40; seed++ {
		d := demo.Generate(seed, 63)
		res := anomaly.Detect(d.Daily, anomaly.DefaultRatios, anomaly.DefaultOptions())
		for _, s := range res.Series {
			for _, p := range s.Points {
				if p.Judged {
					judged++
				}
			}
		}
		inc, bot := d.Truth.IncidentStart, d.Truth.BotDay.Format(time.DateOnly)
		gotInc, gotBot := false, false
		for _, i := range res.Incidents {
			st, _ := time.Parse(time.DateOnly, i.Start)
			en, _ := time.Parse(time.DateOnly, i.End)
			isInc := !en.Before(inc) && st.Before(inc.AddDate(0, 0, d.Truth.IncidentDays)) && strings.HasPrefix(i.Series, "purchase")
			isBot := i.Start <= bot && i.End >= bot && (i.Series == "view_item" || i.Series == "add_to_cart / view_item")
			gotInc = gotInc || (isInc && i.Series == "purchase / begin_checkout")
			gotBot = gotBot || (isBot && i.Series == "view_item")
			if !isInc && !isBot {
				falseAlarms++
			}
		}
		if !gotInc {
			missed++
		}
		if !gotBot {
			missed++
		}
	}
	t.Logf("40 shops: %d planted incidents missed, %d false alarms over %d judged series-days", missed, falseAlarms, judged)
	if missed > 0 || falseAlarms > 3 {
		t.Fatalf("calibration drifted: missed %d, false alarms %d", missed, falseAlarms)
	}
}
