package api

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"tagproof/server/internal/diff"
	"tagproof/server/internal/report"
	"tagproof/server/internal/store"
)

// ruleExpected says what a right site does, for the ticket of a rule.
var ruleExpected = map[string]string{
	"step_failed":             "The step can be done by a visitor, and the visit goes on to its end.",
	"missing_event":           "The event named below is sent once after its step.",
	"duplicate_event":         "The event is sent once after its step.",
	"unexpected_event":        "The event is not sent at this step.",
	"duplicate_transaction":   "One order is sent once to each tool, also when the confirmation page is opened again.",
	"value_mismatch":          "The value sent is the amount shown on the page.",
	"value_with_shipping":     "The purchase value holds the goods only. Shipping and tax have parameters of their own.",
	"value_unreadable":        "The amount on the page can be read with the selector in the journey.",
	"cross_tool_mismatch":     "All tools receive the same value, currency and order number for one action.",
	"inconsistent":            "All tools receive the same value, currency and order number for one action.",
	"missing_param":           "The parameter named below is sent with the event.",
	"wrong_type":              "The parameter has the type the tracking plan asks for.",
	"invalid_value":           "The parameter has a value the tracking plan allows.",
	"missing_items":           "The event lists its products.",
	"item_field":              "Each product has the fields the tracking plan asks for.",
	"item_missing_field":      "Each product has the fields the tracking plan asks for.",
	"item_wrong_type":         "The fields of each product have the type the tracking plan asks for.",
	"missing_event_id":        "The event carries an id, so that the copy from the server can be recognised.",
	"pii_leak":                "No readable email address, phone number or name is sent to a tool.",
	"consent_violation":       "Nothing is sent before the visitor accepts, or after a refusal, except Google signals with consent denied.",
	"consent_not_updated":     "After accepting, Google tags report consent as granted.",
	"unplanned_event":         "Every event sent is in the tracking plan.",
	"never_observed":          "The event is sent in at least one journey.",
	"requirement_not_checked": "A journey gets to the event on each device where it is required.",
	"gtm_tag_not_sent":        "A tag that fires in Google Tag Manager sends its request.",
	"hit_outside_gtm":         "The request comes from the tag manager container.",

	"server_event_missing":       "The server sends the same event as the browser.",
	"server_dedup_missing_id":    "Browser and server send the same event id.",
	"server_dedup_id_mismatch":   "Browser and server send the same event id.",
	"server_event_name_mismatch": "Browser and server use the same event name.",
	"server_double_count":        "An event sent by browser and server is counted once.",
	"server_identity_mismatch":   "Browser and server name the same visitor.",
	"server_value_mismatch":      "Browser and server send the same value.",
	"server_bad_timestamp":       "The server sends the time at which the event happened.",
	"server_unhashed_pii":        "Personal data from the server is hashed.",
	"server_missing_required":    "The server event has every field its tool requires.",
	"server_consent_violation":   "The server sends nothing for a visitor who refused.",
	"server_match_keys":          "The server event has enough keys to be matched with a visitor.",
}

const ticketPlaces = 8

// scanTicket writes the findings of one rule as a text to hand over. It holds what the page shows: messages and
// addresses arrive masked.
func scanTicket(g findingGroup, p *store.Project, sc *store.Scan, rep *report.Report) string {
	kind := "Fix"
	if g.Severity != "error" {
		kind = "Improve"
	}
	var b strings.Builder
	line := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	line("[%s] %s (%d)", kind, g.Label, len(g.Findings))
	line("\nSite: %s", cmp.Or(p.BaseURL, rep.BaseURL))
	line("Rule: %s", g.Rule)
	at := ""
	if sc.StartedAt != nil {
		at = ", " + sc.StartedAt.UTC().Format(time.DateTime) + " UTC"
	}
	line("Seen: scan #%d%s", sc.ID, at)
	line("\nExpected:\n%s", cmp.Or(ruleExpected[g.Rule], "What the tracking plan asks for."))
	line("\nActual:")
	var devices []string
	for i, f := range g.Findings {
		if !slices.Contains(devices, f.Device) && f.Device != "(all)" {
			devices = append(devices, f.Device)
		}
		if i == ticketPlaces {
			line("- and %d more in scan #%d", len(g.Findings)-i, sc.ID)
		}
		if i < ticketPlaces {
			line("- %s (%s, %s%s)", f.Message, f.Journey, f.Device, placeText(f.Where))
		}
	}
	line("\nSteps to repeat:")
	steps := stepsTo(g.Findings, rep)
	if len(steps) == 0 {
		steps = []string{"Run the journeys of the project again."}
	}
	for i, s := range steps {
		line("%d. %s", i+1, s)
	}
	if g.Hint != "" {
		line("\nHow to fix:\n%s", g.Hint)
	}
	on := ""
	if len(devices) > 0 {
		on = " on " + strings.Join(devices, " and ")
	}
	line("\nClose when:\nA new scan with the same plan gets to the same steps%s and no longer lists the rule %s there. If a step could not run, this stays open.", on, g.Rule)
	return strings.TrimSpace(b.String())
}

func placeText(w *diff.Where) string {
	if w == nil {
		return ""
	}
	s := fmt.Sprintf(", step %d of %d, cookies: %s", w.N, w.Of, strings.ToLower(w.Consent))
	if t := clockUTC(w.At); t != "" {
		s += ", " + t
	}
	return s
}

// stepsTo lists the steps of the first finding that names one.
func stepsTo(fs []diff.Finding, rep *report.Report) []string {
	for _, f := range fs {
		if f.Where == nil {
			continue
		}
		for _, run := range rep.Runs {
			if run.Journey != f.Journey || run.Device != f.Device || len(run.Steps) < f.Where.N {
				continue
			}
			out := []string{fmt.Sprintf("Open the site in a private window (%s).", f.Device)}
			for _, s := range run.Steps[:f.Where.N] {
				out = append(out, s.Label)
			}
			if f.Where.URL != "" {
				out[len(out)-1] += " (" + pagePath(f.Where.URL) + ")"
			}
			return out
		}
	}
	return nil
}
