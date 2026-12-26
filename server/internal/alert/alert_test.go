package alert

import (
	"strings"
	"testing"

	"tagproof/server/internal/diff"
)

func find(msg, dev string) diff.Finding {
	return diff.Finding{Fingerprint: msg + dev, Severity: "error", Message: msg, Device: dev}
}

func TestSameProblemOnTwoDevicesIsOneLine(t *testing.T) {
	ev := Decide(Outcome{Project: "Shop", ScanID: 7, Status: "failed", Open: 3, After: "GTM-X version 2",
		Opened: []diff.Finding{find("no purchase", "desktop-chrome"), find("other", "iphone"), find("no purchase", "iphone")}})
	want := "❌ *Shop*: 3 new tracking errors in scan #7 (3 open in total)\nFirst scan after: GTM-X version 2\n• no purchase (desktop-chrome, iphone)\n• other (iphone)"
	if ev == nil || ev.Text != want || ev.Kind != "new_errors" {
		t.Fatalf("%+v", ev)
	}
	// One problem in three steps is one problem.
	ev = Decide(Outcome{Project: "Shop", ScanID: 7, Status: "failed", Open: 1, Opened: []diff.Finding{find("leak", "iphone"), find("leak", "iphone"), find("leak", "iphone")}})
	if want = "❌ *Shop*: 1 new tracking error in scan #7 (1 open in total)\n• leak (iphone)"; ev.Text != want {
		t.Fatal(ev.Text)
	}
}

func TestRecovery(t *testing.T) {
	ok := Outcome{Project: "Shop", ScanID: 8, Status: "passed"}
	if ev := Decide(ok); ev != nil {
		t.Fatalf("a scan that changed nothing: %+v", ev)
	}
	// Passing at another address is no proof that the old errors were repaired.
	moved := find("x", "")
	moved.Why = "no longer seen, but the website was changed"
	o := ok
	o.Closed = []diff.Finding{moved}
	if ev := Decide(o); ev == nil || len(ev.Resolved) != 0 || !strings.Contains(ev.Text, "0 errors fixed, 1 no longer seen, but the website was changed") {
		t.Fatalf("%+v", ev)
	}
	o.Open, o.Status = 2, "failed"
	if ev := Decide(o); ev != nil {
		t.Fatalf("closed while others are open: %+v", ev)
	}
	o = ok
	o.Fixed = []diff.Finding{find("x", "")}
	if ev := Decide(o); !strings.Contains(ev.Text, "pass again in scan #8 (1 error fixed)") || ev.Kind != "recovered" {
		t.Fatal(ev.Text)
	}
	// One of several.
	o.Open, o.Status = 2, "failed"
	if ev := Decide(o); ev.Text != "✅ *Shop*: 1 error fixed in scan #8, 2 still open\n• x" {
		t.Fatal(ev.Text)
	}
	// One gone and one new at once is one message.
	o.Opened = []diff.Finding{find("y", "")}
	if ev := Decide(o); ev.Kind != "new_errors" || !strings.HasSuffix(ev.Text, "\n• y\n✅ 1 earlier error fixed:\n• x") || len(ev.Resolved) != 1 || len(ev.New) != 1 {
		t.Fatal(ev.Text)
	}
}

func TestIncompleteScanIsNoPassAndNoTrackingError(t *testing.T) {
	stop := diff.Finding{Fingerprint: "s", Rule: diff.StepFailed, Severity: "error", Message: "Step \"Add to cart\" could not run", Device: "iphone"}
	o := Outcome{Project: "Shop", ScanID: 9, Status: "incomplete", Open: 1, Opened: []diff.Finding{stop}}
	ev := Decide(o)
	if ev == nil || ev.Kind != "incomplete" || !strings.Contains(ev.Text, "could not be checked to the end") || !strings.Contains(ev.Text, "No tracking error in the part that ran") || !strings.Contains(ev.Text, "Add to cart") {
		t.Fatalf("%+v", ev)
	}
	o.Open = 3 // others are known
	if ev = Decide(o); strings.Contains(ev.Text, "No tracking error") {
		t.Fatal(ev.Text)
	}
	o.Opened = nil
	if ev = Decide(o); ev != nil {
		t.Fatalf("the same state again must stay quiet: %+v", ev)
	}
	need := diff.Finding{Fingerprint: "n", Rule: diff.NotChecked, Severity: "warning", Message: "begin_checkout is required, but no visit gets to it", Journey: "(all)", Device: "iphone"}
	if ev = Decide(Outcome{Project: "Shop", ScanID: 3, Status: "incomplete", Opened: []diff.Finding{need}}); ev == nil || ev.Kind != "incomplete" || !strings.Contains(ev.Text, "begin_checkout is required") {
		t.Fatalf("%+v", ev)
	}
}

func TestNoResult(t *testing.T) {
	x := diff.Finding{Severity: "error", Message: "timed out", Why: "came back, it was gone in scan #4"}
	ev := Decide(Outcome{Project: "Shop", ScanID: 5, Status: "error", Message: "timed out\nmore", Opened: []diff.Finding{x}})
	if ev.Kind != "scan_error" || ev.Text != "⚠️ TagProof could not scan *Shop* (scan #5): timed out\nThis came back, it was gone in scan #4." {
		t.Fatal(ev.Text)
	}
	if ev = Decide(Outcome{Project: "Shop", ScanID: 6, Status: "error", Message: "timed out"}); ev != nil {
		t.Fatal(ev.Text)
	}
	if ev = Decide(Outcome{Project: "Shop", ScanID: 7, Status: "passed", Back: true}); !strings.Contains(ev.Text, "pass again in scan #7 (it could not be scanned before)") {
		t.Fatal(ev.Text)
	}
	if ev = Decide(Outcome{Project: "Shop", ScanID: 7, Status: "failed", Back: true, Open: 2}); ev.Text != "✅ *Shop* can be scanned again since scan #7. 2 known errors still open." {
		t.Fatal(ev.Text)
	}
}
