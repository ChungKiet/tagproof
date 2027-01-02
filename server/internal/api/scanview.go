package api

import (
	"cmp"
	"fmt"
	"html/template"
	"slices"
	"strings"
	"time"

	"tagproof/server/internal/diff"
	"tagproof/server/internal/report"
	"tagproof/server/internal/store"
)

// What the page of a scan shows: the answer, the gate, the sheet with its release marks, and every problem of one kind in
// one card.

// notLooked are the rules that say that something was left out, not that something is wrong.
func notLooked(rule string) bool { return rule == diff.StepFailed || rule == diff.NotChecked }

// caseVisit is one visit with what was found in it, step by step.
type caseVisit struct {
	Journey, Device string
	N               int
	Steps           []caseStep
}

type caseStep struct {
	Where *diff.Where
	Cases []caseLine
}

type caseLine struct {
	diff.Finding
	New bool
}

// scanKind is a card: all findings of one rule.
type scanKind struct {
	findingGroup
	Plain  [2]string // for who may only look
	Where  string
	Pair   *fixPair
	Visits []caseVisit
	New    int
	Open   bool
	Sevs   string
}

func scanKinds(groups []findingGroup, m *sheet, journeys int, fresh map[string]bool) []scanKind {
	out := make([]scanKind, 0, len(groups))
	for i, g := range groups {
		k := scanKind{findingGroup: g, Pair: m.Pair(g.Rule), Open: i == 0}
		k.Plain = problemGroup{Label: g.Label, Rows: []problemRow{{Incident: store.Incident{Finding: g.Findings[0]}}}}.Plainly()
		var sevs, where []string
		for _, f := range g.Findings {
			if !slices.Contains(sevs, f.Severity) {
				sevs = append(sevs, f.Severity)
			}
			isNew := fresh[f.Fingerprint]
			if isNew {
				k.New++
			}
			v := slices.IndexFunc(k.Visits, func(v caseVisit) bool { return v.Journey == f.Journey && v.Device == f.Device })
			if v < 0 {
				v = len(k.Visits)
				k.Visits = append(k.Visits, caseVisit{Journey: f.Journey, Device: f.Device})
				if f.Journey != "(all)" {
					where = append(where, f.Journey)
				}
			}
			visit := &k.Visits[v]
			visit.N++
			at := slices.IndexFunc(visit.Steps, func(s caseStep) bool { return sameStep(s.Where, f.Where) })
			if at < 0 {
				at = len(visit.Steps)
				visit.Steps = append(visit.Steps, caseStep{Where: f.Where})
			}
			visit.Steps[at].Cases = append(visit.Steps[at].Cases, caseLine{f, isNew})
		}
		k.Sevs = strings.Join(sevs, " ")
		if g.Rule == "consent_violation" { // its others are the cookies that were stored
			tools := strings.Split(g.Vendors, ", ")
			if i := slices.Index(tools, vendorLabel("other")); i >= 0 && slices.ContainsFunc(g.Findings, func(f diff.Finding) bool { return strings.Contains(f.Message, "cookies are stored") }) {
				tools[i] = "cookies"
			}
			k.Vendors = capital(listOf(tools))
		}
		slices.Sort(where)
		where = slices.Compact(where)
		switch n := len(where); {
		case n == 0:
			k.Where = "No visit gets to it"
		case n == 1 && journeys != 1:
			k.Where = "Only in: " + where[0]
		case n == 1:
			k.Where = where[0]
		case n >= journeys:
			k.Where = fmt.Sprintf("In all %d visits", n)
		default:
			k.Where = fmt.Sprintf("In %d of %d visits", n, journeys)
		}
		out = append(out, k)
	}
	return out
}

func sameStep(a, b *diff.Where) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.N == b.N && a.Step == b.Step && a.URL == b.URL && a.Consent == b.Consent
}

// link gives the squares of a scan the card they lead to.
func (m *sheet) link(fs []diff.Finding) {
	if m == nil {
		return
	}
	has := func(rule string) bool {
		return slices.ContainsFunc(fs, func(f diff.Finding) bool { return f.Rule == rule })
	}
	for i := range m.Rows {
		for j := range m.Rows[i].Cells {
			c := &m.Rows[i].Cells[j]
			if !c.Bad {
				continue
			}
			for _, rule := range map[string][]string{"early": {"consent_violation"}, "none": {"missing_event"}, "some": {"missing_event"}, "twice": {"duplicate_event", "duplicate_transaction"}}[c.Class] {
				if has(rule) {
					c.Find = rule
					break
				}
			}
		}
	}
	m.Linked = true
}

// mendScan marks what was wrong in the scan before and is right now. A column of moments that must stay empty is only on a
// sheet when a case was found, so a repaired one is put back to show that it is empty.
func (m *sheet) mendScan(before *sheet, d *diff.Result) {
	if m == nil || before == nil || d == nil {
		return
	}
	gone := func(rules ...string) bool {
		in := func(fs []diff.Finding) bool {
			return slices.ContainsFunc(fs, func(f diff.Finding) bool { return slices.Contains(rules, f.Rule) })
		}
		return in(d.Resolved) && !in(d.Unverified)
	}
	row := func(name string) int {
		return slices.IndexFunc(m.Rows, func(r sheetRow) bool { return r.Name == name })
	}
	if gone("consent_violation") {
		at := 0
		for j, c := range before.Cols {
			if c.Note == "" {
				continue
			}
			if i := slices.IndexFunc(m.Cols, func(x sheetCol) bool { return x.Name == c.Name }); i >= 0 {
				at = i + 1
				continue
			}
			if at == 0 && !slices.ContainsFunc(m.Cols, func(x sheetCol) bool { return x.Note != "" }) {
				m.Cols[0].Class = "cut"
			}
			m.Cols = slices.Insert(slices.Clone(m.Cols), at, sheetCol{c.Name, c.Note, ""})
			for i := range m.Rows {
				p := patch{Class: "na", Word: "no case found"}
				if o := slices.IndexFunc(before.Rows, func(r sheetRow) bool { return r.Name == m.Rows[i].Name }); o >= 0 && before.Rows[o].Cells[j].Bad {
					p = patch{Class: "clear", Word: "nothing was sent", Fixed: true}
				}
				m.Rows[i].Cells = slices.Insert(slices.Clone(m.Rows[i].Cells), at, p)
			}
			at++
		}
	}
	if !gone("missing_event") && !gone("duplicate_event", "duplicate_transaction") {
		return
	}
	for _, old := range before.Rows {
		i := row(old.Name)
		if i < 0 {
			continue
		}
		for j, p := range old.Cells {
			if c := m.cell(i, before.Cols[j].Name); p.Bad && c != nil && c.Class == "ok" {
				c.Fixed = true
			}
		}
	}
}

// mendedRow is a line of what was repaired since the scan before.
type mendedRow struct {
	findingGroup
	Plain [2]string
	Patch patch
}

func mendedRows(d *diff.Result, m *sheet) (out []mendedRow) {
	solid := patch{Class: "ok"}
	if m != nil {
		for i, t := range m.Tools {
			solid.Inks = append(solid.Inks, inkMark{Key: t.Key, At: i})
		}
	} else {
		solid = examplePatch("ok")
	}
	for _, g := range groupFindings(d.Resolved) {
		r := mendedRow{findingGroup: g, Patch: solid, Plain: problemGroup{Label: g.Label, Rows: []problemRow{{Incident: store.Incident{Finding: g.Findings[0]}}}}.Plainly()}
		if privacyRules[g.Rule] {
			r.Patch = patch{Class: "clear"}
		}
		out = append(out, r)
	}
	return out
}

// ---------- what was not checked ----------

// leftOut is a part of the visit nobody saw, with the reasons.
type leftOut struct {
	Step   string
	Events []string
	Why    []string
}

func leftOuts(rep *report.Report, fs []diff.Finding) (out []leftOut) {
	at := func(step string) *leftOut {
		i := slices.IndexFunc(out, func(x leftOut) bool { return x.Step == step })
		if i < 0 {
			i = len(out)
			out = append(out, leftOut{Step: step})
		}
		return &out[i]
	}
	if rep != nil {
		type why struct{ step, text string }
		var order []why
		devices := map[why][]string{}
		for _, c := range rep.Coverage {
			_, step, _ := stepOf(c.PlanEvent)
			for _, d := range c.Devices {
				if d.Status == "sent" || d.Status == "missing" {
					continue
				}
				x := at(step)
				if !slices.Contains(x.Events, c.PlanEvent) {
					x.Events = append(x.Events, c.PlanEvent)
				}
				w := why{step, d.Reason}
				if d.Reason == "" {
					continue
				}
				if devices[w] == nil {
					order = append(order, w)
				}
				if n := deviceRow(d.Device); !slices.Contains(devices[w], n) {
					devices[w] = append(devices[w], n)
				}
			}
		}
		for _, w := range order {
			x := at(w.step)
			x.Why = append(x.Why, listOf(devices[w])+": "+strings.TrimRight(w.text, ". ")+".")
		}
	}
	for _, f := range fs {
		if !notLooked(f.Rule) || f.Rule == diff.NotChecked && f.Journey == "(all)" && rep != nil {
			continue // the reasons of the report say more than "no visit gets to it"
		}
		name, who := "Part of a visit", f.Journey+", "+deviceRow(f.Device)
		if f.Journey == "(all)" {
			who = ""
		}
		if f.Where != nil {
			name = f.Where.Step
			who += fmt.Sprintf(", step %d of %d", f.Where.N, f.Where.Of)
		}
		x := at(name)
		x.Why = append(x.Why, strings.TrimPrefix(who+": ", ": ")+f.Message)
	}
	return out
}

// missedStep names the one step of a visit that was not checked, when it is only one.
func missedStep(m *sheet) string {
	if m == nil {
		return ""
	}
	var open []string
	for j, c := range m.Cols {
		for _, r := range m.Rows {
			if (r.Cells[j].Class == "off" || r.Cells[j].Class == "part") && !slices.Contains(open, c.Name) {
				open = append(open, c.Name)
			}
		}
	}
	if len(open) != 1 {
		return ""
	}
	if open[0] == "Any page" {
		return "A page view"
	}
	if open[0] == "Add to cart" {
		return open[0]
	}
	return "The " + strings.ToLower(open[0])
}

// ---------- the answer ----------

func took(sc *store.Scan) string {
	return funcs["dur"].(func(a, b *time.Time) string)(sc.StartedAt, sc.FinishedAt)
}

// sayOfScan is the first line for who runs the checks.
func sayOfScan(sc *store.Scan, p *store.Project, kinds int, m *sheet, fs []diff.Finding) shopSay {
	switch {
	case waits(sc):
		return shopSay{"Starts " + ago(sc.NotBefore), fmt.Sprintf("%s, at %s in %s. One more deploy before that starts the wait again.", capital(startedBy(sc)), clockIn(p.Timezone, *sc.NotBefore), zoneName(p.Timezone))}
	case sc.Status == store.StatusQueued:
		return shopSay{"Waiting for its turn", "It starts by itself. You can close this page and come back."}
	case sc.Status == store.StatusRunning:
		return shopSay{"Scanning", "Real browsers walk through the visits of this shop on each device. You can close this page and come back."}
	case sc.Status == store.StatusCancelled:
		return shopSay{"This scan was cancelled", sc.Message + " It says nothing about the tracking. The next scan is compared with the one before it."}
	case sc.Status == store.StatusError:
		then := " Run it again to repeat it from the start."
		if strings.HasPrefix(sc.Message, "invalid configuration") {
			then = " Change the settings of the project, then run it again."
		}
		return shopSay{"The scan could not run", strings.TrimRight(sc.Message, ". ") + "." + then}
	}
	more := fmt.Sprintf("Started %s, finished %s after %s. %d %s, %d %s captured.", startedBy(sc), moment(p.Timezone, sc.FinishedAt), took(sc), sc.Runs, plural(sc.Runs, "visit", "visits"), sc.Hits, plural(sc.Hits, "hit", "hits"))
	left := undone(fs)
	errors, warnings := 0, 0
	for _, f := range fs {
		if notLooked(f.Rule) {
			continue
		}
		if f.Severity == "error" {
			errors++
		} else {
			warnings++
		}
	}
	switch {
	case sc.Status == store.StatusIncomplete:
		say := "Not everything was checked"
		if step := missedStep(m); step != "" {
			say = step + " was not checked"
		}
		return shopSay{say, strings.TrimSpace(left + " No tracking error in the part that was checked. " + more)}
	case errors > 0:
		say := fmt.Sprintf("%d %s", errors, plural(errors, "problem", "problems"))
		if kinds > 1 {
			say += fmt.Sprintf(" of %d kinds", kinds)
		} else if errors > 1 {
			say += " of 1 kind"
		}
		return shopSay{say, strings.TrimSpace(more + " " + left)}
	case warnings > 0:
		return shopSay{"Nothing blocks the release", fmt.Sprintf("%d %s to review. %s", warnings, plural(warnings, "warning", "warnings"), more)}
	}
	return shopSay{"Every step is told once", more}
}

// checkedAt says to the owner of a shop when it was: "Checked today at 10:54."
func checkedAt(zone string, t *time.Time) string {
	if t == nil {
		return ""
	}
	l := inZone(zone, *t)
	if l.Format(time.DateOnly) == inZone(zone, time.Now()).Format(time.DateOnly) {
		return l.Format("Checked today at 15:04.")
	}
	return l.Format("Checked on 2 January at 15:04.")
}

// clientSayOfScan is the same for who may only look.
func clientSayOfScan(sc *store.Scan, p *store.Project, kinds []scanKind, d *diff.Result, mended []mendedRow, visits int, m *sheet) shopSay {
	when := checkedAt(p.Timezone, sc.FinishedAt)
	switch {
	case waits(sc):
		return shopSay{"A check starts " + ago(sc.NotBefore), "The result appears here."}
	case sc.Status == store.StatusQueued || sc.Status == store.StatusRunning:
		return shopSay{"Your shop is being checked", "Real browsers walk through it. The result appears here."}
	case sc.Status == store.StatusCancelled:
		return shopSay{"This scan was cancelled", "It says nothing about your shop. Your team runs the next one."}
	case sc.Status == store.StatusError:
		return shopSay{"This check could not run", "It says nothing about your shop. Your team sees why and runs it again."}
	case sc.Status == store.StatusIncomplete:
		say := "Not everything was checked"
		if step := missedStep(m); step != "" {
			say = step + " was not checked"
		}
		return shopSay{say, "Nothing wrong was seen in the rest. " + when}
	case sc.Errors == 0:
		return shopSay{"Everything we check works", when}
	}
	wrong, cases := 0, 0
	seen := map[string]bool{}
	for _, k := range kinds {
		if k.Severity != "error" {
			continue
		}
		wrong++
		for _, v := range k.Visits {
			for _, s := range v.Steps {
				for _, c := range s.Cases {
					if c.Severity == "error" {
						cases++
					}
				}
			}
			seen[v.Journey] = true
		}
	}
	still, tail := "", fmt.Sprintf("%s seen %d %s, in %d of %d visits. ", plural(wrong, "It was", "They were"), cases, plural(cases, "time", "times"), len(seen), max(visits, len(seen)))
	if d != nil && len(d.New) == 0 {
		still = "still "
	}
	if n := len(mended); n > 0 {
		tail = fmt.Sprintf("%d %s repaired since the last check. ", n, plural(n, "thing was", "things were"))
	}
	tense := plural(wrong, "thing was wrong", "things were wrong")
	if still != "" {
		tense = plural(wrong, "thing is still wrong", "things are still wrong")
	}
	return shopSay{fmt.Sprintf("%d %s", wrong, tense), tail + when}
}

// ---------- the release marks ----------

// releaseMark is one of the checks a release has to pass.
type releaseMark struct {
	Class, Label, Says, Find string
}

// Where steps failed and nothing was sent at all, a check without a problem proves nothing.
func releaseMarks(fs []diff.Finding, hits int, server bool) []releaseMark {
	checks := buildGate(fs)
	blind := hits == 0 && checks[0].Class == "none"
	out := make([]releaseMark, 0, len(checks))
	for _, c := range checks {
		r := releaseMark{Class: c.Class, Label: c.Label, Says: "Passed", Find: c.Find}
		switch {
		case c.Class == "bad":
			r.Says = fmt.Sprintf("%d %s", c.Errors, plural(c.Errors, "problem", "problems"))
		case c.Class == "warn":
			r.Says = fmt.Sprintf("%d %s", c.Warnings, plural(c.Warnings, "warning", "warnings"))
		case c.Class == "none":
			r.Says = "Not fully checked"
		case c.Label == serverCheck && !server:
			r.Class, r.Says = "none", "None expected by the plan"
		case blind:
			r.Class, r.Says = "none", "Not checked"
		}
		out = append(out, r)
	}
	return out
}

// ---------- the wait after a deploy ----------

// minutes draws the wait after a deploy, a dot for each minute.
func minutes(p *store.Project, sc *store.Scan) template.HTML {
	n := p.DeployDelay
	if n < 2 || sc.NotBefore == nil {
		return ""
	}
	per := 1
	for n/per > 90 {
		per += 4 + per%5 // 5, 10, 15 minutes for a long wait
	}
	all := n / per
	gone := min(all, max(0, int(float64(n)-time.Until(*sc.NotBefore).Minutes())/per))
	got := ""
	if gone > 0 {
		got = fmt.Sprintf(`<path class="got" d="M5 6H%d"/>`, 10*gone-4)
	}
	return template.HTML(fmt.Sprintf(`<svg class="minutes" viewBox="0 0 %d 12" style="max-width:%dpx" aria-hidden="true"><path class="rest" d="M5 6H%d"/>%s</svg>`, 10*all, 20*all, 10*all-4, got))
}

// perMinute says what one dot of that picture stands for.
func perMinute(p *store.Project) string {
	per := 1
	for p.DeployDelay/per > 90 {
		per += 4 + per%5
	}
	return fmt.Sprintf("One dot is %s.", map[bool]string{true: "one minute", false: fmt.Sprintf("%d minutes", per)}[per == 1])
}

// otherScans are the ones around this one, for who wants to compare.
func otherScans(scans []store.Scan, id int64) []store.Scan {
	return slices.DeleteFunc(slices.Clone(scans), func(x store.Scan) bool { return x.ID == id })[:min(6, max(0, len(scans)-1))]
}

// resultWord is the result of a scan in one word.
func resultWord(sc store.Scan, client bool) string {
	if waits(&sc) {
		return "waiting"
	}
	w := gateOf(sc.Status).Short
	switch {
	case w == "passing":
		return "passed"
	case w == "blocked" && client:
		return "something wrong"
	case w == "incomplete" && client:
		return "partly checked"
	}
	return cmp.Or(w, sc.Status)
}
