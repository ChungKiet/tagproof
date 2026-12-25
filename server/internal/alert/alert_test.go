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
	ev = Decide(Outcome{Project: "Shop", ScanID: 8, Status: "passed", HadPrevious: true, PrevStatus: "failed", Diff: diff.Result{Resolved: []diff.Finding{f("x", "")}}})
	if !strings.Contains(ev.Text, "(1 error fixed)") {
		t.Fatal(ev.Text)
	}
}
