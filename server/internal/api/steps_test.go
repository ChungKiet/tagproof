package api

import (
	"strings"
	"testing"

	"tagproof/server/internal/store"
)

func titles(list []auditStep) (all, next string) {
	for _, x := range list {
		all += x.Title + "|"
		if x.Next {
			next += x.Title
		}
	}
	return all, next
}

func TestAuditStepsFollowTheWork(t *testing.T) {
	a, work := &store.Audit{}, &workBox{Work: &store.Work{}}
	if list := auditSteps(a, false, nil, true, false, false, false); list != nil {
		t.Errorf("a viewer gets steps of the team: %v", list)
	}
	if all, next := titles(auditSteps(a, true, work, true, false, false, false)); all != "Approve the report|Give it to somebody|Share it|Keep it that way|" || next != "Approve the report" {
		t.Errorf("owner: %s next %s", all, next)
	}
	a.ApprovedBy, work.Task = "Ana", &store.Task{Name: "Ben"}
	list := auditSteps(a, true, work, true, false, false, false)
	if _, next := titles(list); next != "Share it" || list[0].Text != "Approved by Ana." || list[1].Text != "With Ben." {
		t.Errorf("after the first two: %+v", list)
	}
	if all, next := titles(auditSteps(a, false, work, true, false, false, false)); !strings.HasPrefix(all, "Give it to somebody|Prove the repair|") || next != "Prove the repair" {
		t.Errorf("analyst: %s next %s", all, next)
	}
	if all, _ := titles(auditSteps(a, true, work, false, false, false, false)); strings.Contains(all, "Keep it that way") {
		t.Errorf("offers to repeat what has nothing to repeat: %s", all)
	}
	if _, next := titles(auditSteps(a, true, work, true, true, true, true)); next != "" {
		t.Errorf("all is done, but next is %s", next)
	}
}

// A site without any tool was called healthy, because its page addresses hold no email address.
func TestNoScoreWithoutATool(t *testing.T) {
	now := []store.AuditArea{{Area: "consent", Status: "skipped", Note: "No banner, and no known tracking tool runs"}, {Area: "pages", Status: "warning", Note: "No tracking was found"}, {Area: "privacy", Status: "pass"}}
	old := []store.AuditArea{{Area: "consent", Status: "pass", Note: "No banner, and no known tracking tool runs"}, {Area: "leads", Status: "pass", Note: "What was tested is measured"}, {Area: "pages", Status: "warning", Note: "1 thing to improve"}, {Area: "privacy", Status: "pass"}}
	for _, areas := range [][]store.AuditArea{now, old} {
		if h := trackingHealth(areas); !h.Untracked || h.Scored() || h.Points != 0 {
			t.Errorf("scored: %+v", h)
		}
	}
	for _, r := range auditAreaRows(old)[:2] {
		if r.Class != "none" {
			t.Errorf("%s is called %s without a tool", r.Name, r.Label)
		}
	}
	// Installed and silent is a fault, and has a score.
	if h := trackingHealth([]store.AuditArea{old[0], {Area: "pages", Status: "fail", Note: "1 problem"}}); h.Untracked || h.Points != 50 {
		t.Errorf("silent: %+v", h)
	}
}

func TestHalftoneHasADotForEachPoint(t *testing.T) {
	for _, n := range []int{0, 1, 10, 67, 100} {
		_, on, _ := strings.Cut(string(halftone(n)), `class="off"`)
		if got := strings.Count(on, "h0") - 100; got != n {
			t.Errorf("%d points are %d dots", n, got)
		}
	}
}
