package api

import (
	"cmp"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"tagproof/server/internal/diff"
	"tagproof/server/internal/recon"
	"tagproof/server/internal/store"
)

//go:embed web/templates/*.html web/static
var webFS embed.FS

// exampleReport is a real report about the demo shop, made by scripts/demo-data.mjs.
//
//go:embed web/example-audit.html
var exampleReport []byte

var staticFS, _ = fs.Sub(webFS, "web/static")

// ---------- labels ----------

var ruleLabels = map[string]string{
	"step_failed": "Journey step failed", "missing_event": "Event not sent", "duplicate_event": "Event sent twice",
	"unexpected_event": "Event sent when it should not", "duplicate_transaction": "Order sent more than once", "value_with_shipping": "Value includes shipping or tax",
	"missing_param": "Missing parameter", "wrong_type": "Wrong parameter type", "invalid_value": "Invalid value",
	"missing_items": "Missing items", "item_field": "Item field problem", "item_missing_field": "Item field missing",
	"value_mismatch": "Value differs from the page", "cross_tool_mismatch": "Tools disagree", "inconsistent": "Tools disagree",
	"missing_event_id": "No deduplication id", "pii_leak": "Personal data sent",
	"consent_violation": "Ignores cookie consent", "consent_not_updated": "Consent not updated", "unplanned_event": "Not in tracking plan",
	"never_observed": "Never observed", "requirement_not_checked": "Required, but not checked", "gtm_tag_not_sent": "GTM tag fired, no request", "hit_outside_gtm": "Sent outside GTM",
	"server_event_missing": "No server-side twin", "server_dedup_missing_id": "Server copy has no shared id",
	"server_dedup_id_mismatch": "Browser and server ids differ", "server_event_name_mismatch": "Browser and server names differ",
	"server_double_count": "Counted by browser and server", "server_identity_mismatch": "Server uses another user id",
	"server_value_mismatch": "Server value differs", "server_bad_timestamp": "Bad server timestamp",
	"server_unhashed_pii": "Unhashed personal data (server)", "server_missing_required": "Server event incomplete",
	"server_consent_violation": "Server ignores consent", "server_match_keys": "Weak server matching",
}

func ruleLabel(rule string) string {
	if l, ok := ruleLabels[rule]; ok {
		return l
	}
	return strings.ReplaceAll(rule, "_", " ")
}

var triggerLabels = map[string]string{"manual": "manual", "schedule": "scheduled", "deploy": "deploy", "api": "api"}

// vendorOrder is the column order of the problem matrix and the event charts.
var vendorOrder = []string{"ga4", "meta", "tiktok", "gads", "datalayer"}

var vendorLabels = map[string]string{"ga4": "GA4", "meta": "Meta Pixel", "tiktok": "TikTok", "gads": "Google Ads", "datalayer": "dataLayer", "other": "Other"}

func vendorLabel(k string) string { return cmp.Or(vendorLabels[k], k) }

// vendorsOf says which tools a finding is about: from the fingerprint subject ("ga4.purchase",
// "ga4.purchase+meta.Purchase", "ga4"), else from the start of the message.
func vendorsOf(f diff.Finding) []string {
	var out []string
	if parts := strings.Split(f.Fingerprint, "|"); len(parts) >= 4 {
		for _, piece := range strings.Split(parts[3], "+") {
			k, _, _ := strings.Cut(piece, ".")
			if _, ok := vendorLabels[k]; ok && !slices.Contains(out, k) {
				out = append(out, k)
			}
		}
	}
	if len(out) > 0 {
		return out
	}
	for k, prefix := range map[string]string{"ga4": "GA4", "meta": "Meta", "tiktok": "TikTok", "gads": "Google Ads"} {
		if strings.HasPrefix(f.Message, prefix) {
			return []string{k}
		}
	}
	return []string{"other"}
}

type option struct {
	Value, Label string
	Checked      bool
	Selected     bool
}

var deviceOptions = []option{
	{Value: "desktop-chrome", Label: "Desktop Chrome"}, {Value: "desktop-safari", Label: "Desktop Safari"},
	{Value: "desktop-firefox", Label: "Desktop Firefox"}, {Value: "iphone", Label: "iPhone"},
	{Value: "android", Label: "Android"}, {Value: "ipad", Label: "iPad"},
}

// ---------- gate ----------

// partRow is one line of "how far it got".
type partRow struct{ Class, Name, State, Note string }

// partRows puts the parts of a check in words. Once it is over, what still ran is where it stopped.
func partRows(ps []store.Part, active bool) []partRow {
	out := make([]partRow, 0, len(ps))
	for _, p := range ps {
		r := partRow{Class: "wait", Name: p.Name, State: "Next", Note: p.Note}
		switch p.State {
		case "running":
			r.Class, r.State = "now", "Now"
			if !active {
				r.Class, r.State = "stop", "Stopped here"
			}
		case "done":
			r.Class, r.State = "ok", "Done"
		case "stopped":
			r.Class, r.State = "stop", "Stopped"
		case "skipped":
			r.State = "Left out"
		default:
			if !active {
				r.State = "Not reached"
			}
		}
		out = append(out, r)
	}
	return out
}

// undone says in words what a scan could not check. Empty when it checked everything.
func undone(fs []diff.Finding) string {
	var steps, events, orders, unsure int
	for _, f := range fs {
		switch {
		case f.Rule == diff.StepFailed:
			steps++
		case f.Rule == diff.NotChecked && f.Journey == "(all)":
			events++
		case f.Rule == diff.NotChecked && strings.Contains(f.Message, "nobody has confirmed"):
			unsure++
		case f.Rule == diff.NotChecked:
			orders++
		}
	}
	var out []string
	if steps == 1 {
		out = append(out, "1 step could not run, so the steps after it were not checked.")
	} else if steps > 1 {
		out = append(out, fmt.Sprintf("%d steps could not run, so the steps after them were not checked.", steps))
	}
	if events == 1 {
		out = append(out, "1 required event was not checked, because no visit gets to it.")
	} else if events > 1 {
		out = append(out, fmt.Sprintf("%d required events were not checked, because no visit gets to them.", events))
	}
	if orders > 0 {
		out = append(out, "The purchase was not fully checked: one test order is placed when you ask for it, and never more.")
	}
	if unsure > 0 {
		out = append(out, "A visit that looks like it buys something was not run, because nobody has confirmed what it does. The list of problems says how.")
	}
	return strings.Join(out, " ")
}

type gateInfo struct{ Class, Label, Short string }

func gateOf(status string) gateInfo {
	switch status {
	case store.StatusPassed:
		return gateInfo{"passing", "Ready to release", "passing"}
	case store.StatusFailed:
		return gateInfo{"blocked", "Release blocked", "blocked"}
	case store.StatusIncomplete:
		return gateInfo{"error", "Not fully checked", "incomplete"}
	case store.StatusQueued:
		return gateInfo{"running", "Queued", "queued"}
	case store.StatusRunning:
		return gateInfo{"running", "Scanning", "running"}
	case store.StatusError:
		return gateInfo{"error", "Could not run", "error"}
	case store.StatusCancelled:
		return gateInfo{"none", "Cancelled", "cancelled"}
	}
	return gateInfo{"none", "No scans yet", "no scans"}
}

// ---------- template helpers ----------

func ago(t *time.Time) string {
	if t == nil {
		return "–"
	}
	d := time.Since(*t)
	future := d < 0
	if future {
		d = -d
	}
	var s string
	switch {
	case d < 45*time.Second:
		return map[bool]string{true: "in a moment", false: "just now"}[future]
	case d < time.Hour:
		s = fmt.Sprintf("%d min", int(d.Minutes()+0.5))
	case d < 24*time.Hour:
		s = fmt.Sprintf("%d h", int(d.Hours()+0.5))
	case d < 14*24*time.Hour:
		s = fmt.Sprintf("%d days", int(d.Hours()/24+0.5))
	default:
		return t.Local().Format("2 Jan 2006")
	}
	if future {
		return "in " + s
	}
	return s + " ago"
}

// clock is a short timestamp: 09:41 today, "23 Dec, 09:41" otherwise.
func clock(t *time.Time) string {
	if t == nil {
		return "–"
	}
	l := t.Local()
	if y, m, d := l.Date(); y == time.Now().Year() && m == time.Now().Month() && d == time.Now().Day() {
		return l.Format("15:04")
	}
	return l.Format("2 Jan, 15:04")
}

// waits says that a scan is planned for later, so nothing is going on yet.
func waits(sc *store.Scan) bool {
	return sc.Status == store.StatusQueued && sc.NotBefore != nil && sc.NotBefore.After(time.Now())
}

// tells says that a scan has something to say about the state of a project, or soon will.
func tells(sc *store.Scan) bool { return sc.Status != store.StatusCancelled && !waits(sc) }

func scanTime(sc store.Scan) *time.Time {
	return cmp.Or(sc.FinishedAt, sc.StartedAt, &sc.QueuedAt)
}

type srcRowView struct {
	Prefix, Title, Hint string
	Src                 reconSourceRow
}

// clockUTC shows the time of day of a step.
func clockUTC(iso string) string {
	t, err := time.Parse(time.RFC3339, iso)
	if err != nil {
		return ""
	}
	return t.UTC().Format("15:04:05") + " UTC"
}

func pagePath(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return cmp.Or(u.RequestURI(), "/")
	}
	return raw
}

func host(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}
	return raw
}

func capital(s string) string { return strings.ToUpper(s[:min(1, len(s))]) + s[min(1, len(s)):] }

var funcs = template.FuncMap{
	"cell":      cellOf,
	"patchof":   examplePatch,
	"squareof":  func(class string) patch { return patch{Class: class} },
	"lower":     strings.ToLower,
	"breakable": breakable,
	"longday":   func(zone string, t *time.Time) string { return longDay(zone, *t) },
	"atday":     func(zone string, t *time.Time) string { return atDay(zone, *t) },
	"partpatch": partPatch,
	"hasPrefix": strings.HasPrefix,
	"waiting":   waiting,
	"orderkey":  store.NewToken,
	"parts":     partRows,
	"at":        clockUTC,
	"on": func(iso string) string {
		t, err := time.Parse(time.RFC3339, iso)
		if err != nil {
			return ""
		}
		return t.UTC().Format("2 Jan 2006, 15:04") + " UTC"
	},
	"seconds":   seconds,
	"megabytes": megabytes,
	"capital":   capital,
	"uncapital": func(s string) string { // what follows a comma; a name such as GA4 stays as it is
		if len(s) > 1 && s[0] >= 'A' && s[0] <= 'Z' && s[1] >= 'a' && s[1] <= 'z' {
			return strings.ToLower(s[:1]) + s[1:]
		}
		return s
	},
	"sentence": func(s string) string { return strings.TrimRight(capital(s), ". ") + "." },
	"pagepath": pagePath,
	"halftone": halftone,
	"dots":     dots,
	"areamark": areaMark,
	"health":   trackingHealth,
	"arearows": auditAreaRows,
	"alertsto": func(p any) string {
		switch p := p.(type) {
		case *store.Project:
			return alertsTo(*p)
		case store.Project:
			return alertsTo(p)
		}
		return ""
	},
	"areaname":  func(a string) string { return cmp.Or(auditAreas[a], a) },
	"ago":       ago,
	"day":       func(t *time.Time) string { return t.Format("2 Jan 2006") },
	"shareable": shareable,
	"now":       time.Now,
	"clock":     clock,
	"ptr":       func(t time.Time) *time.Time { return &t },
	"dur": func(a, b *time.Time) string {
		if a == nil || b == nil {
			return ""
		}
		d := b.Sub(*a).Round(time.Second)
		if d < time.Minute {
			return fmt.Sprintf("%ds", int(d.Seconds()))
		}
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	},
	"signed": func(n int) string {
		switch {
		case n > 0:
			return fmt.Sprintf("+%d", n)
		case n < 0:
			return fmt.Sprintf("−%d", -n)
		}
		return "±0"
	},
	"dict": func(kv ...any) map[string]any {
		out := map[string]any{}
		for i := 0; i+1 < len(kv); i += 2 {
			out[kv[i].(string)] = kv[i+1]
		}
		return out
	},
	"add":         func(a, b int) int { return a + b },
	"sub":         func(a, b int) int { return a - b },
	"join":        strings.Join,
	"upper":       strings.ToUpper,
	"host":        host,
	"gate":        gateOf,
	"moment":      moment,
	"inzone":      func(zone string, t *time.Time) time.Time { return inZone(zone, *t) },
	"device":      deviceRow,
	"hundredrows": hundredRows,
	"initials":    initials,
	"looksat":     looksAt,
	"resultof":    func(sc store.Scan, staff bool) string { return resultWord(sc, !staff) },
	"startedby":   func(sc store.Scan) string { return startedBy(&sc) },
	"bars":        bars,
	"span":        spanOf,
	"hundred":     hundred,
	"vendor":      vendorLabel,
	"plural":      plural,
	"scheduleFor": scheduleLabel,
	"zone":        zoneName,
	"clockin": func(zone string, t any) string {
		switch t := t.(type) {
		case time.Time:
			return clockIn(zone, t)
		case *time.Time:
			if t != nil {
				return clockIn(zone, *t)
			}
		}
		return "–"
	},
	"waits": func(sc any) bool {
		switch sc := sc.(type) {
		case store.Scan:
			return waits(&sc)
		case *store.Scan:
			return waits(sc)
		}
		return false
	},
	"basis":  recon.BasisText,
	"missed": func(received float64) float64 { return 1 - received },
	"pct":    func(p float64) string { return fmt.Sprintf("%.1f%%", p*100) },
	"srcRow": func(prefix, title, hint string, v any) srcRowView {
		r := srcRowView{Prefix: prefix, Title: title, Hint: hint}
		switch x := v.(type) {
		case *reconSourceRow:
			if x != nil {
				r.Src = *x
			}
		case reconSourceRow:
			r.Src = x
		}
		return r
	},
	"unit": unitText,
	"dot": func(n int) string {
		switch {
		case n > 10:
			return "s4"
		case n > 5:
			return "s3"
		case n > 2:
			return "s2"
		}
		return "s1"
	},
}

var pages = template.Must(template.New("").Funcs(funcs).ParseFS(webFS, "web/templates/*.html"))

const csp = "default-src 'none'; style-src 'self' 'unsafe-inline'; script-src 'self'; font-src 'self'; img-src 'self' data:; connect-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"

// page fills what every page needs.
func (s *Server) page(r *http.Request, title, stop string) map[string]any {
	theme := themeOf(r)
	d := map[string]any{"FreeAudit": s.FreeAudit != nil, "MailReady": s.MailReady, "Title": title, "Stop": stop, "Auth": s.Token != "", "SignUp": s.SignUp && s.Token != "", "GoogleIn": s.googleOn(), "Flash": flash(r), "Version": s.version(),
		"Theme": theme, "NextTheme": nextTheme(theme), "Path": r.URL.RequestURI(), "Requests": 0}
	a := accessOf(r)
	if stop == "" || a == nil {
		return d
	}
	// A page behind the sign-in. request is what renderCode takes out the forms and links with that are not for this reader.
	d["request"], d["Can"] = r, map[string]bool{"analyst": a.Role.Can(analyst), "owner": a.Role.Can(owner), "operator": a.Role.Can(operator)}
	d["Workspace"], d["User"] = a.Workspace, a.User
	if ws := s.workspaces(r, a); len(ws) > 1 {
		d["Workspaces"] = ws
	}
	if a.Role.Can(analyst) {
		n, err := s.Store.OpenRequests(r.Context())
		if err != nil {
			s.Log.Warn("open requests", "err", err)
		}
		d["Requests"] = n
	}
	return d
}

// alertsTo names the destinations for people; of a webhook only the host, the rest is a secret.
func alertsTo(p store.Project) string {
	var out []string
	var mails []string
	for _, t := range p.AlertTargets() {
		if a, ok := strings.CutPrefix(t, "mailto:"); ok {
			mails = append(mails, a)
		} else {
			out = append(out, host(t))
		}
	}
	if len(mails) > 0 {
		out = append([]string{strings.Join(mails, ", ")}, out...)
	}
	return strings.Join(out, " and ")
}

func (s *Server) version() string { return cmp.Or(s.Version, "dev") }

func (s *Server) render(w http.ResponseWriter, name string, data map[string]any) {
	s.renderCode(w, 200, name, data)
}

// renderCode sends the headers before the status: set after it, they are lost.
func (s *Server) renderCode(w http.ResponseWriter, code int, name string, data map[string]any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	policy := csp
	if name == "public" && s.FreeAudit != nil {
		policy = strings.Replace(csp, "script-src 'self'", "script-src 'self' https://challenges.cloudflare.com; frame-src https://challenges.cloudflare.com", 1)
		w.Header().Set("Referrer-Policy", "no-referrer")
	}
	if (name == "login" || name == "signup") && s.googleOn() { // the form of the button ends up there
		policy = strings.Replace(policy, "form-action 'self'", "form-action 'self' "+s.GoogleIn.Origin(), 1)
	}
	w.Header().Set("Content-Security-Policy", policy)
	w.Header().Set("Cache-Control", "no-store")
	r, _ := data["request"].(*http.Request)
	if r == nil || can(r.Context(), operator) {
		w.WriteHeader(code)
		if err := pages.ExecuteTemplate(w, name, data); err != nil {
			s.Log.Error("render", "page", name, "err", err)
		}
		return
	}
	var page strings.Builder
	if err := pages.ExecuteTemplate(&page, name, data); err != nil {
		s.Log.Error("render", "page", name, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(code)
	io.WriteString(w, s.trim(r, accessOf(r), page.String()))
}

var flashes = map[string]string{"created": "Project created", "saved": "Settings saved", "deleted": "Project deleted", "queued": "Scan queued", "paused": "Automatic checks paused", "resumed": "Automatic checks run again", "cancelled": "Scan cancelled", "signedin": "Signed in", "watch-on": "Changes on the site now start a scan", "watch-off": "Changes on the site no longer start a scan", "recon-saved": "Data sources saved", "file-saved": "File saved", "connected": "Connected. The first load takes some minutes", "connect-again": "That key is no longer kept. Check it again", "connect-dropped": "The key is forgotten", "connect-dropped-google": "The key is forgotten here. Google still lists the access: you can remove it at myaccount.google.com/connections", "disconnected-revoked": "Disconnected. What was loaded is deleted, and Google ended the access", "disconnected-google": "Disconnected here, and what was loaded is deleted. Google still lists the access: remove it at myaccount.google.com/connections when no project needs it", "loading": "Loading now", "disconnected": "Disconnected. The key and what was loaded are deleted", "recon-queued": "Reconciliation queued",
	"branding": "Report branding saved", "shared": "Share link created", "share-longer": "The link has a new end date", "deleted-later": "Project deleted. Some of its files were in use; they are removed within the hour", "unshared": "Share link turned off", "audit-deleted": "Audit deleted", "test-queued": "A test message is on its way. Below you see what becomes of it", "added": "Saved. A test message is on its way, and below you see what becomes of it", "recipient-off": "Taken off. Nothing more is sent there", "resend": "The message goes out again", "resend-not": "Nothing to send again: that message is on its way or was accepted", "upgraded": "Plan upgraded. A scan with the new checks is waiting", "restored": "Earlier plan restored. A scan with it is waiting", "upgrade-dropped": "Proposal removed. Your plan is unchanged", "request-dropped": "Request removed", "approved": "Approved. Every scan is compared with this version",
	"joined": "Welcome", "password": "New password saved. Other devices were signed out", "account": "Saved", "sessions": "Signed out on all other devices", "role": "Changed. It counts from their next page on", "member-off": "Removed. They can open nothing here any more", "invite-off": "Invitation withdrawn", "token-off": "API token deleted. It stopped working", "workspace": "Workspace created. Now invite its owner", "task": "Saved", "note": "Note added. Only your team sees it", "note-off": "Note deleted", "report-approved": "Approved. Now send it", "report-open": "The approval is taken back", "workspace-off": "Workspace deleted, with everything in it", "workspace-later": "Workspace deleted. Some of its files were in use; they are removed within the hour"}

func flash(r *http.Request) string { return flashes[r.URL.Query().Get("done")] }

// ---------- YAML facts (no YAML dependency: the scanner validated these files on save) ----------

var (
	reNameItem = regexp.MustCompile(`(?m)^(\s*)-\s*name:\s*["']?(.+?)["']?\s*(?:#.*)?$`)
	rePlanID   = regexp.MustCompile(`(?m)^\s*-\s*id:\s*\S`)
	reDest     = regexp.MustCompile(`(?m)^\s*destination:\s*["']?([a-z0-9_]+)`)
)

// journeyNames returns the names of the journeys (the least indented "- name:" items).
func journeyNames(yaml string) []string {
	ms := reNameItem.FindAllStringSubmatch(yaml, -1)
	minIndent := -1
	for _, m := range ms {
		if minIndent < 0 || len(m[1]) < minIndent {
			minIndent = len(m[1])
		}
	}
	var out []string
	for _, m := range ms {
		if len(m[1]) == minIndent && !slices.Contains(out, m[2]) {
			out = append(out, m[2])
		}
	}
	return out
}

func planEvents(yaml string) int { return len(rePlanID.FindAllString(yaml, -1)) }

func planVendors(yaml string) []string {
	var out []string
	for _, m := range reDest.FindAllStringSubmatch(yaml, -1) {
		if !slices.Contains(out, m[1]) {
			out = append(out, m[1])
		}
	}
	return out
}

// ---------- shared pieces ----------

type stripBar struct {
	Class string
	ID    int64
	Title string
}

// Square is the same as a small square: black, framed in red, dashed, or only a dash for what is still on its way.
func (b stripBar) Square() string {
	return map[string]string{"f": "none", "e": "off", "n": "na"}[b.Class] + map[bool]string{true: "ok"}[b.Class == ""]
}

// strip is the run history as tiny bars, oldest first.
func strip(scans []store.Scan, n int) []stripBar {
	var out []stripBar
	for _, sc := range scans {
		if len(out) == n {
			break
		}
		if !tells(&sc) {
			continue
		}
		c := map[string]string{store.StatusFailed: "f", store.StatusError: "e", store.StatusIncomplete: "e", store.StatusQueued: "n", store.StatusRunning: "n"}[sc.Status]
		out = append(out, stripBar{c, sc.ID, fmt.Sprintf("Scan #%d, %s", sc.ID, gateOf(sc.Status).Short)})
	}
	slices.Reverse(out)
	return out
}

type logEntry struct {
	At          *time.Time
	Project     string
	ProjectID   int64
	ScanID      int64
	Kind        string // hot | good | ""
	Head, Tail  string
	Delta       string
	DeltaIsWord bool
}

// changeLog turns scans (newest first) into log lines with the change in errors since the previous completed scan.
func changeLog(scans []store.Scan, project string, projectID int64, n int) []logEntry {
	var out []logEntry
	for i, sc := range scans {
		if len(out) == n {
			break
		}
		e := logEntry{At: scanTime(sc), Project: project, ProjectID: projectID, ScanID: sc.ID}
		e.Head = fmt.Sprintf("scan #%d", sc.ID)
		if sc.Trigger == "deploy" {
			e.Head = strings.TrimSpace("deploy "+sc.TriggerRef) + ", " + e.Head
		}
		switch sc.Status {
		case store.StatusFailed:
			e.Kind, e.Tail = "hot", fmt.Sprintf("blocked, %d %s", sc.Errors, map[bool]string{true: "error", false: "errors"}[sc.Errors == 1])
		case store.StatusPassed:
			e.Kind, e.Tail = "good", "passed"
		case store.StatusIncomplete:
			e.Tail = "not fully checked"
		case store.StatusError:
			e.Tail = "could not run"
		default:
			e.Tail = sc.Status
			if waits(&sc) {
				e.Tail = "starts " + ago(sc.NotBefore)
			}
		}
		if sc.Done() {
			before := false
			for _, prev := range scans[i+1:] {
				if before = prev.Done(); before {
					if d := sc.Errors - prev.Errors; d != 0 {
						e.Delta = funcs["signed"].(func(int) string)(d)
					}
					break
				}
			}
			if e.Kind == "hot" && e.Delta == "" && before {
				e.Kind = "" // still blocked, nothing new: not worth the red
			}
		}
		out = append(out, e)
	}
	return out
}

// ---------- projects ----------

type projectRow struct {
	store.Project
	Latest   *store.Scan
	Gate     gateInfo
	Strip    []stripBar
	Delta    int
	HasDelta bool
	Journeys int
	Need     attention
	Sheet    *sheet         // of the latest finished scan
	Wall     []wallPair     // the same in the columns all shops share
	Wrong    []problemGroup // for who may only look
	Silent   bool           // alerts reach nobody
	Told     bool           // somebody is to hear of a problem
	JustIn   bool           // the last check ended while the reader was away for a moment
}

// Shown is the group of the shop in the list: passed, blocked or unclear.
func (p projectRow) Shown() string {
	switch p.Gate.Class {
	case "passing":
		return "passed"
	case "blocked":
		return "blocked"
	}
	return "unclear"
}

func (s *Server) uiProjects(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ps, err := s.Store.ListProjects(ctx)
	if err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	rows := make([]projectRow, 0, len(ps))
	var silent []todo
	var activity []logEntry
	var blocked, unchecked, urgent, needs, scans7, deploys7, openErrors int
	var lastScan, nextRun *time.Time
	ruleCount, ruleProjects := map[string]int{}, map[string]map[int64]bool{}
	week := time.Now().Add(-7 * 24 * time.Hour)
	refresh := false
	for _, p := range ps {
		row := projectRow{Project: p, Gate: gateOf(""), Journeys: len(journeyNames(p.Journeys))}
		scans, _ := s.Store.ListScans(ctx, p.ID, 40)
		row.Strip = strip(scans, 30)
		if i := slices.IndexFunc(scans, func(sc store.Scan) bool { return tells(&sc) }); i >= 0 {
			row.Latest = &scans[i]
			row.Gate = gateOf(scans[i].Status)
			if !scans[i].Done() && scans[i].Status != store.StatusError {
				refresh = true
			}
			if t := scanTime(scans[i]); lastScan == nil || t.After(*lastScan) {
				lastScan = t
			}
		}
		if row.Gate.Class == "blocked" {
			blocked++
		} else if row.Gate.Class != "passing" {
			unchecked++
		}
		var latestDone *store.Scan
		for i := range scans {
			if !scans[i].Done() {
				continue
			}
			if latestDone == nil {
				latestDone = &scans[i]
			} else {
				if row.Latest == latestDone && comparableScans(latestDone, &scans[i]) {
					row.Delta, row.HasDelta = latestDone.Errors-scans[i].Errors, true
				}
				break
			}
		}
		for _, sc := range scans {
			if sc.QueuedAt.Before(week) || !tells(&sc) {
				continue
			}
			scans7++
			if sc.Trigger == "deploy" {
				deploys7++
			}
		}
		if latestDone != nil {
			openErrors += latestDone.Errors
		}
		row.Sheet = sheetOfScan(latestDone)
		row.Wall = row.Sheet.wall()
		if !can(ctx, analyst) {
			if row.Wrong, err = s.wrongAt(ctx, p.ID); err != nil {
				s.broken(w, "projects", err)
				return
			}
		}
		if latestDone != nil && latestDone.Status == store.StatusFailed {
			if fs, err := s.Store.Findings(ctx, latestDone.ID); err == nil {
				for _, f := range fs {
					if f.Severity != "error" {
						continue
					}
					ruleCount[f.Rule]++
					if ruleProjects[f.Rule] == nil {
						ruleProjects[f.Rule] = map[int64]bool{}
					}
					ruleProjects[f.Rule][p.ID] = true
				}
			}
		}
		if p.NextRunAt != nil && (nextRun == nil || p.NextRunAt.Before(*nextRun)) {
			nextRun = p.NextRunAt
		}
		if row.Need, err = s.attentionOf(ctx, &p, scans); err != nil {
			s.broken(w, "projects", err)
			return
		}
		if row.Need.urgent() {
			urgent++
		}
		if row.Need.Level != needNothing {
			needs++
		}
		row.JustIn = latestDone != nil && fresh(latestDone.FinishedAt)
		if can(ctx, analyst) {
			lost := s.silence(r, &p)
			row.Silent, row.Told = len(lost) > 0, len(p.AlertTargets()) > 0
			silent = append(silent, lost...)
		}
		activity = append(activity, changeLog(scans, p.Name, p.ID, 8)...)
		rows = append(rows, row)
	}
	slices.SortStableFunc(activity, func(a, b logEntry) int { return b.At.Compare(*a.At) })
	if len(activity) > 9 {
		activity = activity[:9]
	}
	byAttention(rows, func(x projectRow) (attention, string) { return x.Need, x.Name })
	d := s.page(r, "Projects", "projects")
	d["Unchecked"] = unchecked
	if len(rows) == 0 && can(ctx, analyst) {
		s.allowance(r, d)
		if a, err := s.Store.LatestPrivateAudit(ctx); err == nil {
			d["Latest"] = a
		}
	}
	d["Rows"], d["Activity"], d["Blocked"], d["OpenErrors"] = rows, activity, blocked, openErrors
	d["LastScan"], d["NextRun"] = lastScan, nextRun
	d["Week"] = map[string]int{"Scans": scans7, "Deploys": deploys7}
	if len(ruleCount) > 0 {
		top := ""
		for k, v := range ruleCount {
			if top == "" || v > ruleCount[top] || (v == ruleCount[top] && k < top) {
				top = k
			}
		}
		d["TopRule"] = map[string]any{"Rule": top, "Label": ruleLabel(top), "Count": ruleCount[top], "Projects": len(ruleProjects[top])}
	}
	if refresh {
		d["SoftRefresh"] = 5
	}
	d["Trouble"] = s.serverTrouble(r)
	requests, _ := d["Requests"].(int)
	d["Todos"], d["MoreTodos"] = s.todos(r, rows, silent, requests)
	d["WallSteps"] = wallSteps
	d["Passing"], d["Urgent"], d["Needs"], d["Gaps"] = len(rows)-blocked-unchecked, urgent, needs, gaps(rows)
	s.render(w, "projects", d)
}

// A running scan, an incomplete visit or a change of plan cannot count as a fix.
func comparableScans(a, b *store.Scan) bool {
	complete := func(sc *store.Scan) bool { return sc.Status == store.StatusPassed || sc.Status == store.StatusFailed }
	return complete(a) && complete(b) && a.Setup != "" && a.Setup == b.Setup && a.AllowOrders == b.AllowOrders && a.ProjectID == b.ProjectID
}

func (p projectRow) RecentBars() []stripBar {
	return p.Strip[max(0, len(p.Strip)-8):]
}

// Course says how the last check compares with the one before, when the two may be compared.
func (p projectRow) Course() string {
	switch {
	case !p.HasDelta || p.Delta == 0:
		return ""
	case p.Delta < 0:
		return fmt.Sprintf("%d fewer %s than before", -p.Delta, plural(-p.Delta, "error", "errors"))
	}
	return fmt.Sprintf("%d more %s than before", p.Delta, plural(p.Delta, "error", "errors"))
}

// ---------- project ----------

type vendorSeries struct {
	Key, Label string
	Latest     int
	Delta      int
	HasDelta   bool
	Vals       []int // per scan, oldest first
	Down       bool
}

// vendorSeriesFor sums event counts per tool per scan (oldest first) into small multiples.
func vendorSeriesFor(vols []store.EventVolume) []vendorSeries {
	var scanIDs []int64
	per := map[string]map[int64]int{}
	for _, v := range vols {
		if !slices.Contains(scanIDs, v.ScanID) {
			scanIDs = append(scanIDs, v.ScanID)
		}
		if per[v.Destination] == nil {
			per[v.Destination] = map[int64]int{}
		}
		per[v.Destination][v.ScanID] += v.Count
	}
	slices.Sort(scanIDs)
	keys := slices.Collect(func(yield func(string) bool) {
		for k := range per {
			if !yield(k) {
				return
			}
		}
	})
	slices.SortFunc(keys, func(a, b string) int { return cmp.Compare(vendorRank(a), vendorRank(b)) })
	var out []vendorSeries
	for _, k := range keys {
		vals := make([]int, len(scanIDs))
		for i, id := range scanIDs {
			vals[i] = per[k][id]
		}
		vs := vendorSeries{Key: k, Label: vendorLabel(k), Latest: vals[len(vals)-1], Vals: vals}
		if len(vals) > 1 {
			vs.Delta, vs.HasDelta = vals[len(vals)-1]-vals[len(vals)-2], true
			vs.Down = vs.Delta < 0
		}
		out = append(out, vs)
	}
	return out
}

func vendorRank(k string) int {
	if i := slices.Index(vendorOrder, k); i >= 0 {
		return i
	}
	return len(vendorOrder)
}

type journeyStat struct {
	Name             string
	Errors, Warnings int
}

func journeyStats(names []string, fs []diff.Finding) []journeyStat {
	idx := map[string]int{}
	var out []journeyStat
	for _, n := range names {
		idx[n] = len(out)
		out = append(out, journeyStat{Name: n})
	}
	for _, f := range fs {
		i, ok := idx[f.Journey]
		if !ok {
			i = len(out)
			idx[f.Journey] = i
			out = append(out, journeyStat{Name: f.Journey})
		}
		if f.Severity == "error" {
			out[i].Errors++
		} else {
			out[i].Warnings++
		}
	}
	return out
}

func (s *Server) uiProject(w http.ResponseWriter, r *http.Request) {
	if p := s.projectFor(w, r); p != nil {
		s.projectPage(w, r, p)
	}
}

// projectPage also answers a form on it that could not be done: what was typed, and why not.
func (s *Server) projectPage(w http.ResponseWriter, r *http.Request, p *store.Project) {
	ctx := r.Context()
	client, preview := asClient(r), can(ctx, analyst)
	if client {
		r = lookAsViewer(r)
		ctx = r.Context()
	}
	scans, err := s.Store.ListScans(ctx, p.ID, 100)
	if err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	d := s.page(r, p.Name, "projects")
	d["Preview"], d["Client"] = client && preview, client
	if !client && can(ctx, owner) {
		if raw, err := s.Store.Setting(ctx, proofKey(p.ID)); err == nil {
			d["DomainProof"] = readProof(raw, proofHost(p.BaseURL))
			d["DomainOpen"] = r.URL.Query().Get("domain") == "1"
		}
	}
	var busy, waiting *store.Scan
	var done []*store.Scan
	for i := range scans {
		sc := &scans[i]
		if waits(sc) {
			waiting = sc
		}
		if !tells(sc) {
			continue
		}
		if (sc.Status == store.StatusQueued || sc.Status == store.StatusRunning) && busy == nil {
			busy = sc
		}
		if sc.Done() {
			done = append(done, sc)
		}
	}
	var found []diff.Finding
	var streak, affected int
	if len(done) > 0 {
		last := done[0]
		d["LastDone"] = last
		for _, sc := range done {
			if sc.Status != last.Status {
				break
			}
			streak++
		}
		if fs, err := s.Store.Findings(ctx, last.ID); err == nil {
			found = fs
			js := journeyStats(journeyNames(p.Journeys), fs)
			for _, j := range js {
				if j.Errors > 0 {
					affected++
				}
			}
			d["JourneyStats"], d["Undone"] = js, undone(fs)
		}
		passed := 0
		for _, sc := range done {
			if sc.Status == store.StatusPassed {
				passed++
			}
		}
		d["PassRate"], d["Completed"] = passed*100/len(done), len(done)
	} else {
		var js []journeyStat
		for _, n := range journeyNames(p.Journeys) {
			js = append(js, journeyStat{Name: n})
		}
		d["JourneyStats"] = js
	}
	if runs, err := s.Store.ListReconRuns(ctx, p.ID, 20); err == nil {
		for _, rr := range runs {
			if rr.Status == "done" {
				d["Recon"], d["ReconDests"] = rr, reconDestRows(rr.Summary.Destinations)
				break
			}
		}
	}
	if wa, err := s.Store.GetWatch(ctx, p.ID); err == nil && p.WatchChanges {
		d["Watch"], d["Live"] = wa, liveRows(wa)
	}
	if vols, err := s.Store.EventVolumes(ctx, p.ID, 12); err == nil && len(vols) > 0 {
		d["Vendors"] = vendorSeriesFor(vols)
	}
	d["Upgrade"], d["OldPlan"] = s.upgradeOf(ctx, p), missesPageViews(p)
	d["Project"], d["Scans"], d["Busy"] = p, scans, busy
	d["Waiting"], d["Coming"] = waiting, comingRuns(p, 3)
	if open, err := s.Store.Incidents(ctx, p.ID, true, maxIncidents); err == nil {
		d["OpenProblems"] = len(slices.DeleteFunc(problemRows(open), func(x problemRow) bool { return x.Rule == diff.NotChecked }))
	}
	if last, ok := d["LastDone"].(*store.Scan); ok {
		d["Sheet"] = sheetOfScan(last)
	}
	d["Runs"] = sheetRuns(done)
	d["Recipients"] = s.recipients(r, p)
	if !client {
		d["Say"] = sayOfShop(p, done, found, streak, affected, len(journeyNames(p.Journeys)))
		d["Ahead"], d["Over"], d["Later"] = ahead(p, busy, waiting), overTime(done), laterRuns(p, comingRuns(p, 3))
		if len(done) == 0 {
			d["First"] = firstSheet(p)
		}
	}
	if can(ctx, analyst) {
		d["DeployURL"] = s.PublicURL + "/hooks/deploy/" + p.DeployToken
	}
	d["PlanEvents"], d["JourneyCount"] = planEvents(p.Plan), len(journeyNames(p.Journeys))
	d["Tab"] = ""
	if busy != nil && len(p.AlertTargets()) > 0 { // no refresh while there is a form to fill in
		d["Refresh"] = 5
	}
	if client {
		s.clientPage(w, r, p, d)
		return
	}
	s.render(w, "project", d)
}

// sheetRun is one of the last checks of a shop, which can be laid on the table in place of the latest.
type sheetRun struct {
	store.Scan
	Sheet *sheet
	Last  bool
}

const maxRuns = 11

// sheetRuns takes the finished scans, newest first, and gives the last ones in the order they happened.
func sheetRuns(done []*store.Scan) (out []sheetRun) {
	for _, sc := range done {
		if len(out) == maxRuns {
			break
		}
		if m := sheetOfScan(sc); m != nil {
			out = append(out, sheetRun{*sc, m, false})
		}
	}
	if len(out) == 0 {
		return nil
	}
	slices.Reverse(out)
	out[len(out)-1].Last = true
	return out
}

func (s *Server) projectFor(w http.ResponseWriter, r *http.Request) *store.Project {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return nil
	}
	p, err := s.Store.GetProject(r.Context(), id)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}
	return p
}

func (s *Server) uiStartScan(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if _, err := s.Store.GetProject(r.Context(), id); err != nil {
		http.NotFound(w, r)
		return
	}
	var sc *store.Scan
	var err error
	if r.PostFormValue("order") == "1" { // the button that says so; the page it was on names the confirmation
		sc, _, err = s.enqueueOrder(r, id, "manual", "", r.PostFormValue("order_key"))
	} else {
		sc, _, err = s.Store.EnqueueManual(r.Context(), id)
	}
	if errors.Is(err, errHeld) {
		s.refused(w, r, http.StatusForbidden, err.Error())
		return
	}
	if errors.Is(err, store.ErrOrderKey) || errors.Is(err, store.ErrOrderUsed) {
		http.Error(w, "No order was placed: this page is out of date. Go back, reload it and press the button again.", http.StatusConflict)
		return
	}
	if err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/scans/%d?done=queued", sc.ID), http.StatusSeeOther)
}

// ---------- about ----------

func (s *Server) uiAbout(w http.ResponseWriter, r *http.Request) {
	d := s.page(r, "About", "about")
	d["PublicURL"] = s.PublicURL
	s.render(w, "about", d)
}

// sameOrigin blocks cross-site form posts (CSRF) to the UI's state-changing endpoints.
func sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" {
		return site == "same-origin" || site == "none"
	}
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		return err == nil && strings.EqualFold(u.Host, r.Host)
	}
	return true // non-browser client
}

func (s *Server) staticFile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "public, max-age=300")
	http.StripPrefix("/static/", http.FileServerFS(staticFS)).ServeHTTP(w, r)
}

// ---------- scan when something changes on the site ----------

type liveRow struct{ Name, Value string }

// liveRows lists what is live on a watched site: containers first, then the theme.
func liveRows(wa *store.Watch) (out []liveRow) {
	for _, k := range slices.Sorted(maps.Keys(wa.Live)) {
		if k == "theme" {
			out = append(out, liveRow{"Shopify theme", cmp.Or(wa.Live[k].Name, wa.Live[k].ID)})
		} else {
			out = append(out, liveRow{k, "version " + wa.Live[k].Name})
		}
	}
	return out
}

func (s *Server) uiWatch(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	on := r.PostFormValue("on") == "1"
	if err := s.Store.SetWatch(r.Context(), id, on); errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	} else if err != nil {
		s.Log.Error("watch", "project", id, "err", err)
		http.Error(w, "internal error", 500)
		return
	}
	done := "watch-off"
	if on {
		done = "watch-on"
	}
	http.Redirect(w, r, fmt.Sprintf("/projects/%d?done=%s", id, done), http.StatusSeeOther)
}
