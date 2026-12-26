package alert

import (
	"strings"
	"testing"

	"tagproof/server/internal/diff"
)

func TestSameProblemOnTwoDevicesIsOneLine(t *testing.T) {
	f := func(msg, dev string) diff.Finding { return diff.Finding{Severity: "error", Message: msg, Device: dev} }
	ev := Decide(Outcome{Project: "Shop", ScanID: 7, Status: "failed", Errors: 3, After: "GTM-X version 2",
		Diff: diff.Result{New: []diff.Finding{f("no purchase", "desktop-chrome"), f("other", "iphone"), f("no purchase", "iphone")}}})
	want := "❌ *Shop*: 3 new tracking errors in scan #7 (3 open in total)\nFirst scan after: GTM-X version 2\n• no purchase (desktop-chrome, iphone)\n• other (iphone)"
	if ev == nil || ev.Text != want {
		t.Fatalf("%+v", ev)
	}
	// Passing at another address is no proof that the old errors were repaired.
	moved := f("x", "")
	moved.Why = "the website was changed"
	ev = Decide(Outcome{Project: "Shop", ScanID: 8, Status: "passed", HadPrevious: true, PrevStatus: "failed", Diff: diff.Result{Unverified: []diff.Finding{moved}}})
	if ev == nil || len(ev.Resolved) != 0 || !strings.Contains(ev.Text, "0 errors fixed, 1 cannot be compared: the website was changed") {
		t.Fatalf("%+v", ev)
	}
	ev = Decide(Outcome{Project: "Shop", ScanID: 8, Status: "passed", HadPrevious: true, PrevStatus: "failed", Diff: diff.Result{Resolved: []diff.Finding{f("x", "")}}})
	if !strings.Contains(ev.Text, "(1 error fixed)") {
		t.Fatal(ev.Text)
	}
}

func TestIncompleteScanIsNoPassAndNoTrackingError(t *testing.T) {
	stop := diff.Finding{Fingerprint: "s", Rule: diff.StepFailed, Severity: "error", Message: "Step \"Add to cart\" could not run", Device: "iphone"}
	o := Outcome{Project: "Shop", ScanID: 9, Status: "incomplete", Errors: 1, HadPrevious: true, PrevStatus: "passed", Diff: diff.Result{New: []diff.Finding{stop}}}
	ev := Decide(o)
	if ev == nil || ev.Kind != "incomplete" || !strings.Contains(ev.Text, "could not be checked to the end") || !strings.Contains(ev.Text, "Add to cart") {
		t.Fatalf("%+v", ev)
	}
	o.PrevStatus = "incomplete"
	if ev = Decide(o); ev != nil {
		t.Fatalf("the same state again must stay quiet: %+v", ev)
	}
}

func TestRequirementNotCheckedIsNoRecovery(t *testing.T) {
	n := diff.Finding{Fingerprint: "n", Rule: diff.NotChecked, Severity: "warning", Message: "begin_checkout is required, but no visit gets to it", Journey: "(all)", Device: "iphone"}
	ev := Decide(Outcome{Project: "Shop", ScanID: 3, Status: "incomplete", HadPrevious: true, PrevStatus: "failed", Diff: diff.Result{New: []diff.Finding{n}}})
	if ev == nil || ev.Kind != "incomplete" || !strings.Contains(ev.Text, "begin_checkout is required") {
		t.Fatalf("%+v", ev)
	}
}
