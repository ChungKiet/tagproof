package recon_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/recon"
	"tagproof/server/internal/recon/demo"
)

// Worked out by hand: 20 days with 10 orders each, 5 on a phone and 5 on a computer, 10 USD each. Everything arrives
// but the phone orders from the 11th to the 13th.
func TestFocusByHand(t *testing.T) {
	var shop, ga4 strings.Builder
	shop.WriteString("Name,Created at,Currency,Total,Device\n")
	ga4.WriteString("transaction_id,value,currency,timestamp\n")
	for i := range 200 {
		day, device := 1+i/10, []string{"computer", "phone"}[i%2]
		at := time.Date(2026, 9, day, 8, i%10, 0, 0, time.UTC).Format(time.RFC3339)
		fmt.Fprintf(&shop, "#%d,%s,USD,10.00,%s\n", 1000+i, at, device)
		if device != "phone" || day < 11 || day > 13 {
			fmt.Fprintf(&ga4, "%d,10.00,USD,%s\n", 1000+i, at)
		}
	}
	orders, err := recon.ReadOrders(strings.NewReader(shop.String()), recon.Reading{Zone: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	got, err := recon.ReadPurchases(strings.NewReader(ga4.String()), "ga4", recon.Reading{Zone: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	d := recon.Reconcile(orders, map[string]*recon.Purchases{"ga4": got}, []string{"ga4"}, recon.DefaultOptions()).Destinations[0]
	if len(d.Focus) == 0 {
		t.Fatal("nothing to look at")
	}
	for _, f := range d.Focus {
		if w := f.Window; w == nil || w.From != "2026-09-11" || w.To != "2026-09-13" || w.Open || w.Missing != 15 {
			t.Errorf("%s %s: days %+v", f.Dimension, f.Value, f.Window)
		}
		// The newest missing order is the last phone order of the 13th: the 130th order, below the header.
		if f.Missing != 15 || f.Extra != 15 || f.MissingValue.String() != "150.00 USD" || len(f.Lines) != 3 || f.Lines[0] != 131 {
			t.Errorf("%+v", f)
		}
		switch f.Dimension {
		case "":
			if m := f.Mostly; f.Orders != 30 || m == nil || m.Value != "phone" || m.Missing != 15 || m.Orders != 15 {
				t.Errorf("mostly %+v of %d", m, f.Orders)
			}
		case "device":
			if f.Value != "phone" || f.Orders != 100 {
				t.Errorf("%+v", f)
			}
		default:
			t.Errorf("%+v", f)
		}
	}
}

// Forty made-up shops, of which it is known what is broken: GA4 on phones for three days, and Safari all the time. Meta
// is only a little worse in Safari and has no bad days.
func TestFocusAcrossSeeds(t *testing.T) {
	var noDays, wrongDays, noPhone, noSafari, falseGA4, falseMeta int
	for seed := uint64(1); seed <= 40; seed++ {
		d := demo.Generate(seed, 63)
		orders, hits, _ := load(t, d)
		res := recon.Reconcile(orders, hits, []string{"ga4", "meta"}, recon.DefaultOptions())
		from := d.Truth.IncidentStart.Format(time.DateOnly)
		to := d.Truth.IncidentStart.AddDate(0, 0, d.Truth.IncidentDays-1).Format(time.DateOnly)
		days, safari := false, false
		for _, f := range res.Destinations[0].Focus {
			switch {
			case f.Dimension == "":
				days = true
				if f.Window.From != from || f.Window.To != to {
					wrongDays++
					t.Logf("shop %d: %s to %s, planted %s to %s", seed, f.Window.From, f.Window.To, from, to)
				}
				if f.Mostly == nil || f.Mostly.Value != "mobile" {
					noPhone++
					t.Logf("shop %d: mostly %+v", seed, f.Mostly)
				}
			case f.Value == "Safari":
				safari = true
			case f.Value != "mobile":
				falseGA4++
				t.Logf("shop %d: %s %s", seed, f.Dimension, f.Value)
			}
		}
		if !days {
			noDays++
		}
		if !safari {
			noSafari++
		}
		for _, f := range res.Destinations[1].Focus {
			if f.Window != nil || f.Value != "Safari" {
				falseMeta++
				t.Logf("shop %d, meta: %s %s %+v", seed, f.Dimension, f.Value, f.Window)
			}
		}
	}
	t.Logf("40 shops: days missed %d, not exact %d, phones not named %d; Safari missed %d; false: GA4 %d, Meta %d", noDays, wrongDays, noPhone, noSafari, falseGA4, falseMeta)
	if noDays > 0 || noSafari > 0 || noPhone > 0 || wrongDays > 4 || falseGA4 > 2 || falseMeta > 2 {
		t.Fatal("calibration drifted")
	}
}
