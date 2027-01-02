package api

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/diff"
	"tagproof/server/internal/scanner"
	"tagproof/server/internal/store"
)

func wrong(id int64, rule, event, device string, first, last int64) problemRow {
	x := store.Incident{ID: id, ProjectID: 1, State: store.IncidentOpen, FirstScan: first, LastScan: last, FirstAt: time.Now(), Seen: int(last - first + 1), Times: 1}
	x.Finding = diff.Finding{Fingerprint: fmt.Sprintf("%s|%d", rule, id), Rule: rule, Severity: "error", Message: rule + " " + event, Event: event, Journey: "Visit on a computer", Device: device}
	return problemRow{Incident: x, Label: problemLabel(x)}
}

func marks(l life) (out string) {
	for _, c := range l.Cells {
		if c.Patch == nil {
			out += " -"
		} else {
			out += " " + c.Patch.Class
		}
	}
	return strings.TrimSpace(out)
}

func TestOneCauseManyPlaces(t *testing.T) {
	p := &store.Project{ID: 1, Name: "Shop"}
	anna, ben := store.Member{}, store.Member{}
	anna.ID, anna.Name, ben.ID, ben.Name = 7, "Anna", 8, "Ben"
	with := map[string]int64{"missing_event|2": 7}
	v := causeView{me: 7, members: []store.Member{anna, ben}, box: func(sub store.Subject, at, id, what string) *workBox {
		w := &store.Work{}
		if u := with[sub.Topic]; u != 0 {
			w.Task = &store.Task{UserID: u, Name: "Anna"}
		}
		return &workBox{Work: w, At: at, ID: id, Members: []store.Member{anna, ben}, Me: 7}
	}}
	rows := []problemRow{wrong(1, "missing_event", "ga4.purchase", "desktop-chrome", 2, 3), wrong(2, "missing_event", "ga4.purchase", "iphone", 2, 3), wrong(3, "duplicate_event", "meta.Purchase", "iphone", 3, 3)}
	rows[2].Times, rows[2].Needed, rows[2].Severity = 2, 3, "warning"
	list := v.causes(p, 2, rows, "open")
	if len(list) != 2 || places(list) != 3 {
		t.Fatalf("%d causes with %d places", len(list), places(list))
	}
	miss, twice := list[0], list[1]
	if miss.Where != "Purchase, on both devices" || miss.By != "Anna, part of it" || miss.Give != 7 || miss.Patch().Class != "none" || miss.Pair.Then.Class != "ok" {
		t.Errorf("%q by %q, offered to %d, %+v", miss.Where, miss.By, miss.Give, miss.Pair)
	}
	if twice.By != "Nobody" || twice.Patch().Class != "twice" || twice.Where != "Purchase, on the phone" {
		t.Errorf("%q by %q, %+v", twice.Where, twice.By, twice.Patch())
	}

	// Everybody has a lane, and every open problem is in exactly one.
	lanes := v.lanes(list, false)
	if len(lanes) != 3 || lanes[0].N != 2 || lanes[1].N != 1 || !lanes[1].You || lanes[2].N != 0 || lanes[2].Empty == "" {
		t.Errorf("%+v", lanes)
	}

	// The filters hide, and count what there is whatever they hide.
	for _, x := range []struct {
		f      sift
		shown  int
		hidden [2]bool
	}{{sift{}, 3, [2]bool{false, false}}, {sift{Whose: "me"}, 1, [2]bool{false, true}}, {sift{Whose: "nobody"}, 2, [2]bool{false, false}},
		{sift{Errors: true}, 2, [2]bool{false, true}}, {sift{Repeat: true}, 1, [2]bool{true, false}}, {sift{Whose: "me", Repeat: true}, 0, [2]bool{true, true}}} {
		f := x.f
		f.Me = 7
		f.apply(list)
		if f.All != 3 || f.Mine != 1 || f.Nobody != 2 || f.NErrors != 2 || f.NRepeat != 1 || f.Shown != x.shown || miss.Hidden != x.hidden[0] || twice.Hidden != x.hidden[1] {
			t.Errorf("%+v: %v %v", f, miss.Hidden, twice.Hidden)
		}
	}

	// Scan by scan: seen in 2, missing in 3 on one device only; 4 could not run; fixed in 5.
	scans := []store.Scan{{ID: 1, Status: store.StatusPassed}, {ID: 2, Status: store.StatusFailed}, {ID: 3, Status: store.StatusFailed}, {ID: 4, Status: store.StatusError}, {ID: 5, Status: store.StatusPassed}}
	found := map[int64][]diff.Finding{2: {rows[0].Finding, rows[1].Finding}, 3: {rows[0].Finding, rows[2].Finding}}
	miss.live(scans, found)
	if got := marks(miss.Life); got != "- none none off ok" || miss.Life.Just {
		t.Errorf("open: %s", got)
	}
	for _, x := range []struct {
		state, want string
		just        bool
	}{{store.IncidentFixed, "- none none off ok", true}, {store.IncidentClosed, "- none none off shut", false}} {
		gone := slices.Clone(rows[:2])
		for i := range gone {
			now := time.Now()
			gone[i].State, gone[i].EndScan, gone[i].EndAt = x.state, 5, &now
		}
		c := v.causes(p, 2, gone, "gone")[0]
		if c.live(scans, found); marks(c.Life) != x.want || c.Life.Just != x.just {
			t.Errorf("%s: %s, %v", x.state, marks(c.Life), c.Life.Just)
		}
	}
}

func TestProofOfAPlan(t *testing.T) {
	need := func(id, tool, event string, must ...string) scanner.Requirement {
		return scanner.Requirement{ID: id, Tool: tool, Event: event, Label: tool + " " + event, Must: must, On: []string{"desktop-chrome"}}
	}
	was := &scanner.Baseline{Cookies: []string{"Nothing may be sent before the visitor agrees."}, Requirements: []scanner.Requirement{need("ga4.purchase", "GA4", "purchase", "value: a number"), need("meta.PageView", "META", "PageView")}}
	now := &scanner.Baseline{Cookies: was.Cookies, Requirements: []scanner.Requirement{need("ga4.purchase", "GA4", "purchase", "value: a number", "currency: a text"), need("meta.PageView", "META", "PageView"), need("tiktok.CompletePayment", "TIKTOK", "CompletePayment"), need("ga4.newsletter", "GA4", "newsletter_signup")}}
	now.Requirements[3].On = nil
	m := proofOf(now, was)
	at := func(tool, col string) proofCell {
		t.Helper()
		j := slices.IndexFunc(m.Cols, func(c sheetCol) bool { return strings.HasPrefix(c.Name, col) })
		i := slices.IndexFunc(m.Rows, func(r proofRow) bool { return r.Tool.Name == vendorLabel(tool) })
		if i < 0 || j < 0 {
			t.Fatalf("no square for %s at %s", tool, col)
		}
		return m.Rows[i].Cells[j]
	}
	if c := at("ga4", "Purchase"); c.Patch.Class != "want" || c.With != "value, currency" || c.New != "Changed" {
		t.Errorf("changed: %+v", c)
	}
	if c := at("meta", "Any page"); c.Patch.Class != "want" || c.New != "" || !strings.HasSuffix(c.Plain, "is told that the page was opened") {
		t.Errorf("the same: %+v", c)
	}
	if c := at("tiktok", "Purchase"); c.New != "New" {
		t.Errorf("new: %+v", c)
	}
	if c := at("ga4", "newsletter"); c.Patch.Class != "off" {
		t.Errorf("no visit gets there: %+v", c)
	}
	if c := at("meta", "Purchase"); c.Patch.Class != "na" {
		t.Errorf("not asked for: %+v", c)
	}
	if c := at("meta", "Before"); c.Patch.Class != "clear" {
		t.Errorf("before the answer: %+v", c)
	}
	if len(m.Steps()) != len(m.Cols) || len(m.Steps()[0].Cells) != len(m.Rows) {
		t.Error("the sheet of a phone shows something else")
	}
}

func TestHowFarAMessageCame(t *testing.T) {
	now := time.Now()
	later := now.Add(time.Hour)
	to := func(name string, d *store.Delivery) recipient {
		x := recipient{To: name, Name: name}
		if name == "hooks.example.com" {
			x.Name = webhookName
		}
		if d != nil {
			d.EndAt = &now
			x.Last = &messageRow{Delivery: *d}
		}
		return x
	}
	all := []recipient{to("ok@x.com", &store.Delivery{State: store.DeliverySent}), to("new@x.com", nil),
		to("late@x.com", &store.Delivery{State: store.DeliveryQueued, Attempts: 1, NextAt: &later, Error: "dial tcp: i/o timeout"}),
		to("hooks.example.com", &store.Delivery{State: store.DeliveryFailed, Attempts: 2, Error: "webhook answered 410 Gone"}), {To: "off@x.com", Name: "off@x.com", Stopped: true}}
	var order []string
	for _, x := range routesOf(all) {
		order = append(order, x.Class)
		switch x.Class {
		case "refused":
			if !x.Web || !strings.Contains(x.Says, "does not exist any more") || !strings.Contains(x.Says, "after 2 tries") || x.Exact != "Webhook answered 410 Gone" {
				t.Errorf("%+v", x)
			}
		case "trying":
			if x.Far != "did not answer" || !strings.Contains(x.Says, "Try 2 of 6") {
				t.Errorf("%+v", x)
			}
		}
	}
	if fmt.Sprint(order) != "[refused trying ended idle accepted]" {
		t.Error("what needs somebody does not come first: ", order)
	}
	for _, x := range []struct {
		list []recipient
		want string
	}{{nil, "Nobody is told"}, {all, "One address gets nothing"}, {all[:3], "One message is on its way"}, {all[:1], "The last message was accepted"}, {all[1:2], "No message was sent yet"},
		{[]recipient{all[0], all[0]}, "Every message was accepted"}, {[]recipient{all[0], all[4]}, "One reader ended the messages"}} {
		if got := sayOfAlerts(routesOf(x.list)); got.Say != x.want || got.More == "" {
			t.Errorf("%+v instead of %q", got, x.want)
		}
	}
}
