package api

import (
	"fmt"
	"sort"
	"strings"

	"tagproof/server/internal/scanner"
	"tagproof/server/internal/store"
)

// Scores describe observed browser checks, independent of the release gate.
// Keep the coverage signature separate so a skipped area cannot improve a trend.
type healthScore struct {
	Points, Checked, Total, Passed, Improve, Failed int
	Omitted                                         []string
	coverage                                        string
}

func trackingHealth(areas []store.AuditArea) healthScore {
	h := healthScore{Total: len(auditAreas)}
	states := map[string]string{}
	for _, a := range areas {
		if _, ok := auditAreas[a.Area]; !ok {
			continue
		}
		if prev, exists := states[a.Area]; exists && prev != a.Status {
			states[a.Area] = "conflict"
			continue
		}
		states[a.Area] = a.Status
	}
	var included []string
	for key, name := range auditAreas {
		switch states[key] {
		case "pass":
			h.Passed++
		case "warning":
			h.Improve++
		case "fail":
			h.Failed++
		default:
			h.Omitted = append(h.Omitted, name)
			continue
		}
		included = append(included, key)
	}
	sort.Strings(h.Omitted)
	sort.Strings(included)
	h.coverage = strings.Join(included, ",")
	h.Checked = len(included)
	if h.Checked > 0 {
		h.Points = (100*h.Passed + 50*h.Improve + h.Checked/2) / h.Checked
	}
	return h
}

type auditPoint struct {
	ID               int64
	Date             string
	Score            healthScore
	Errors, Warnings int
}

type auditHistory struct {
	Rows   []auditPoint
	Change string
}

func historyFor(list []store.Audit) auditHistory {
	var t auditHistory
	for _, a := range list {
		if !a.Done() || a.Public {
			continue
		}
		when := a.QueuedAt
		if a.FinishedAt != nil {
			when = *a.FinishedAt
		}
		t.Rows = append(t.Rows, auditPoint{a.ID, when.UTC().Format("02 Jan 2006 · 15:04"), trackingHealth(a.Areas), a.Errors, a.Warnings})
	}
	if len(t.Rows) < 2 {
		return t
	}
	last, prior := t.Rows[0].Score, t.Rows[1].Score
	switch {
	case last.Checked == 0 || prior.Checked == 0 || last.coverage != prior.coverage:
		t.Change = "Different coverage · scores not compared"
	case last.Points == prior.Points:
		t.Change = "Score unchanged"
	default:
		t.Change = fmt.Sprintf("%+d points since the previous report", last.Points-prior.Points)
	}
	return t
}

// A device contrast is evidence for a place to investigate, never a proven cause.
type investigation struct {
	Title, Proof, Check string
}

func investigate(rep *scanner.AuditReport) []investigation {
	if rep == nil {
		return nil
	}
	type counts struct {
		phone, computer *int
		invalid         bool
	}
	type key struct{ vendor, stage string }
	by := map[key]counts{}
	for _, c := range rep.Matrix {
		k := key{c.Vendor, c.Stage}
		v := by[k]
		switch c.Device {
		case "phone":
			if v.phone != nil {
				v.invalid = true
			}
			v.phone = c.Count
		case "computer":
			if v.computer != nil {
				v.invalid = true
			}
			v.computer = c.Count
		}
		by[k] = v
	}
	var result []investigation
	for _, stage := range []string{"product", "add_to_cart", "checkout"} {
		event := map[string]string{"product": "Product view", "add_to_cart": "Add to cart", "checkout": "Checkout"}[stage]
		for _, vendor := range []string{"ga4", "meta", "tiktok"} {
			v := by[key{vendor, stage}]
			if v.invalid || v.phone == nil || v.computer == nil {
				continue
			}
			tool := map[string]string{"ga4": "GA4", "meta": "Meta Pixel", "tiktok": "TikTok"}[vendor]
			for _, f := range rep.Findings {
				if f.Certainty != "confirmed" {
					continue
				}
				suffix := vendor + "-" + stage
				missing := f.ID == "shop-missing-"+suffix
				repeat := f.ID == "duplicate-"+suffix || strings.HasPrefix(f.ID, "duplicate-"+suffix+"-")
				if !missing && !repeat {
					continue
				}
				phone, computer := *v.phone, *v.computer
				if phone < 0 || computer < 0 {
					continue
				}
				which := ""
				if computer == 1 && ((missing && phone == 0) || (repeat && phone > 1)) {
					which = "phone"
				}
				if phone == 1 && ((missing && computer == 0) || (repeat && computer > 1)) {
					which = "computer"
				}
				if which == "" {
					continue
				}
				check := "Compare the " + which + " template and trigger with the other device. Repeat the same action on the same product with the same cookie choice."
				if repeat {
					check = "Inspect the " + which + " event timeline for two senders, such as a theme script and a tag manager. Repeat one action and check each destination ID."
				}
				result = append(result, investigation{tool + " · " + event, fmt.Sprintf("Phone %d · Computer %d", phone, computer), check})
				break
			}
		}
	}
	return result
}
