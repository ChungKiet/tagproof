package api

import (
	"net/http"
	"strings"

	"tagproof/server/internal/diff"
	"tagproof/server/internal/store"
)

// A client opens the page of their shop with three questions: does it work, what is wrong, and is somebody watching?
// They get a page that answers these and nothing about how the checks are run. Who runs the checks can look at the same
// page before they invite a client.

// asClient says whether the reader gets the page of a client.
func asClient(r *http.Request) bool {
	return !can(r.Context(), analyst) || r.URL.Query().Get("view") == "client"
}

// lookAsViewer takes the rights of a viewer for one page, so that a preview shows what a viewer gets. It never gives any.
func lookAsViewer(r *http.Request) *http.Request {
	a := accessOf(r)
	if a == nil || !a.Role.Can(analyst) {
		return r
	}
	b := *a
	b.Role = viewer
	return r.WithContext(withAccess(r.Context(), &b))
}

func (s *Server) clientPage(w http.ResponseWriter, r *http.Request, p *store.Project, d map[string]any) {
	open, err := s.Store.Incidents(r.Context(), p.ID, true, maxIncidents)
	if err != nil {
		s.broken(w, "clientproject", err)
		return
	}
	var wrong []problemRow
	for _, x := range problemRows(open) {
		if x.Rule != diff.NotChecked && x.Kind == store.KindTracking {
			wrong = append(wrong, x)
		}
	}
	d["Groups"] = groupProblems(wrong)
	s.render(w, "clientproject", d)
}

// Hint is what to do about the problems of a group, Means only what they are.
func (g problemGroup) Hint() string { return ruleHint(g.Rows[0].Rule) }

func (g problemGroup) Means() string {
	first, _, _ := strings.Cut(g.Hint(), ". ")
	if first == "" {
		return g.Rows[0].Message
	}
	return strings.TrimSuffix(first, ".") + "."
}

// Since is when the oldest problem of the group was first seen.
func (g problemGroup) Since() *store.Incident {
	old := &g.Rows[0].Incident
	for i := range g.Rows {
		if g.Rows[i].FirstAt.Before(old.FirstAt) {
			old = &g.Rows[i].Incident
		}
	}
	return old
}

// clientWords says a problem to the owner of a shop: what goes wrong, and what that does to them. No names of
// parameters, no advice for the developer: that is on the page of the problems.
var clientWords = map[string][2]string{
	"missing_event":              {"A step of your customers is not recorded", "They did it, but the tool was never told. Its numbers are too low, and ads learn from less than what happened."},
	"never_observed":             {"An expected signal was never seen", "It may not work at all. Nobody can rely on it yet."},
	"duplicate_event":            {"A step is recorded twice", "The numbers for it can look better than they are."},
	"unexpected_event":           {"Something is recorded that did not happen", "The numbers for it are too high, for example purchases nobody made."},
	"duplicate_transaction":      {"The same order is sent more than once", "A tool that does not notice counts the revenue again."},
	"missing_param":              {"A detail is missing", "The step is recorded, but without everything your reports need."},
	"wrong_type":                 {"A number is sent as text", "The tool may not add it up, so totals can be too low."},
	"invalid_value":              {"A value is not one that was agreed", "Reports that use it can be wrong."},
	"missing_items":              {"The products are missing", "Reports by product stay empty."},
	"item_field":                 {"The details of a product are wrong", "Reports by product can be wrong."},
	"item_missing_field":         {"The details of a product are incomplete", "Reports by product have gaps."},
	"value_mismatch":             {"The amount sent is not the amount on the page", "Revenue in the tool can differ from your shop."},
	"value_with_shipping":        {"The amount sent includes shipping or tax", "Revenue in GA4 is higher than the goods you sold."},
	"cross_tool_mismatch":        {"The tools are told different amounts", "Their reports will not agree with each other."},
	"inconsistent":               {"The tools are told different amounts", "Their reports will not agree with each other."},
	"missing_event_id":           {"The ad tool cannot recognise a repeat", "If your server reports the same order too, it can count twice."},
	"pii_leak":                   {"Personal data reaches a tool", "An email address, phone number or name was sent readably. The tools forbid that, and it can break privacy law."},
	"consent_violation":          {"Visitors are tracked without their consent", "Data was sent before they agreed to cookies, or after they refused. That is a legal risk."},
	"consent_not_updated":        {"The cookie choice does not reach the tools", "They do not know what the visitor decided, so data can be missing or not allowed."},
	"unplanned_event":            {"Something is recorded that nobody asked for", "It may be harmless. Somebody should say whether it is wanted."},
	"gtm_tag_not_sent":           {"A tag starts but sends nothing", "The tool behind it receives no data."},
	"hit_outside_gtm":            {"Data is sent past your tag manager", "It does not follow the rules set there, for example for cookies."},
	"server_event_missing":       {"Your server does not report a step", "What browsers block stays unknown to the tool."},
	"server_dedup_missing_id":    {"An order can count twice", "Browser and server both report it, and the tool cannot see that it is the same one."},
	"server_dedup_id_mismatch":   {"An order can count twice", "Browser and server report it under different numbers."},
	"server_event_name_mismatch": {"An order can count twice", "Browser and server call the same step by different names."},
	"server_double_count":        {"An order can count twice", "Browser and server both report it."},
	"server_identity_mismatch":   {"One customer looks like two", "Browser and server describe the same person differently."},
	"server_value_mismatch":      {"Browser and server report different amounts", "The revenue in the tool depends on which one it believes."},
	"server_bad_timestamp":       {"Your server reports the wrong time", "The tool can refuse the data or put it on the wrong day."},
	"server_unhashed_pii":        {"Your server sends personal data readably", "It should be made unreadable first. The tools ask for that."},
	"server_missing_required":    {"Your server sends incomplete data", "The tool can refuse it."},
	"server_consent_violation":   {"Your server reports visitors who refused cookies", "That is a legal risk."},
	"server_match_keys":          {"The ad tool recognises few customers", "Fewer sales are credited to your ads."},
	"step_failed":                {"A visit could not be finished", "What comes after that step was not checked."},
}

// Plainly is the group in the words for the owner of a shop.
func (g problemGroup) Plainly() [2]string {
	if w, ok := clientWords[g.Rows[0].Rule]; ok {
		return w
	}
	return [2]string{g.Label, g.Means()}
}
