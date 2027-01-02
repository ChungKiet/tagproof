package api_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestButtonChecksByRole(t *testing.T) {
	e := newTwo(t)
	a, err := e.st.GetAudit(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(a.ReportDir, "audit.json")
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	data["profile"] = map[string]any{
		"type": "Software / SaaS", "reason": "Account and demo actions.",
		"buttons": []map[string]string{
			{"kind": "demo", "label": "See demo", "suggested": "demo_click", "device": "computer", "status": "seen", "detail": "GA4"},
			{"kind": "demo", "label": "See demo", "suggested": "demo_click", "device": "phone", "status": "unseen", "detail": "No matching browser event."},
			{"kind": "trial", "label": "Start a trial", "suggested": "trial_click", "device": "computer", "status": "unseen", "detail": "No matching browser event."},
			{"kind": "trial", "label": "Start a trial", "suggested": "trial_click", "device": "phone", "status": "unseen", "detail": "No matching browser event."},
		}}
	raw, err = json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"owner", "analyst", "viewer"} {
		t.Run(role, func(t *testing.T) {
			resp, body := e.ask("south "+role, "GET", "/audits/1", nil)
			if resp.StatusCode != 200 {
				t.Fatal(resp.StatusCode)
			}
			mustContain(t, body, "Likely site type: Software / SaaS", "Button tracking", "Click event seen", "No matching event", "<b>computer</b>", "<b>phone</b>", "<b>computer &#43; phone</b>")
			if strings.Count(body, "<h3>See demo</h3>") != 1 {
				t.Error("group buttons by device")
			}
			for text, want := range map[string]bool{"Copy developer checklist": role != "viewer", "Share report": role != "viewer", "Delete this audit": role == "owner", "Check again": role != "viewer", "Read-only report": true, "From a finding to a repair": role == "analyst", "From this report to a result": role == "owner", "How to use this report": role == "viewer", "Get the one-page summary": role == "viewer"} {
				if strings.Contains(body, text) != want {
					t.Errorf("%s visibility %q should be %t", role, text, want)
				}
			}
			_, list := e.ask("south "+role, "GET", "/audits", nil)
			if strings.Contains(list, "Start the audit") != (role != "viewer") || strings.Contains(list, "Your name on reports") != (role == "owner") {
				t.Error("list controls")
			}
		})
	}
}
