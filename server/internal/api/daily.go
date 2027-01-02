package api

import (
	"cmp"
	"fmt"
	"html/template"
	"regexp"
	"slices"
	"strings"
	"time"

	"tagproof/server/internal/diff"
	"tagproof/server/internal/report"
	"tagproof/server/internal/schedule"
	"tagproof/server/internal/store"
)

// What the pages of a shop and of a scan say in their first line, and the pictures on them.

// inZone is a moment as the clocks of a project show it, in parts.
func inZone(zone string, t time.Time) time.Time {
	loc, err := schedule.Zone(zone)
	if err != nil {
		loc = time.Local
	}
	return t.In(loc)
}

// moment is 15:04 today and "2 Jan, 15:04" on other days.
func moment(zone string, t *time.Time) string {
	if t == nil {
		return "–"
	}
	l, now := inZone(zone, *t), inZone(zone, time.Now())
	if l.Format(time.DateOnly) == now.Format(time.DateOnly) {
		return l.Format("15:04")
	}
	return l.Format("2 Jan, 15:04")
}

// startedBy says who or what started a scan.
func startedBy(sc *store.Scan) string {
	switch sc.Trigger {
	case "manual":
		return "by hand"
	case "schedule":
		return "by schedule"
	case "deploy":
		return "after " + deployName(sc.TriggerRef)
	case "api":
		return strings.TrimSpace("through the API " + sc.TriggerRef)
	}
	return strings.TrimSpace(strings.ReplaceAll(sc.Trigger, "_", " ") + " " + sc.TriggerRef)
}

// deployName is "deploy v1.4.2", or what changed on the site where the watch started the scan: "GTM-ABC 42".
func deployName(ref string) string {
	if name, _, was := strings.Cut(ref, " (was "); was {
		return name
	}
	if ref == "" {
		return "a deploy"
	}
	return "deploy " + ref
}

func kindOfDevice(row string) string {
	l := strings.ToLower(row)
	for _, k := range []string{"iphone", "android", "phone", "pixel", "galaxy"} {
		if strings.Contains(l, k) {
			return "phones"
		}
	}
	if strings.Contains(l, "desktop") || strings.Contains(l, "computer") {
		return "computers"
	}
	return row
}

// shopSay is the answer at the top of the page of a shop.
type shopSay struct{ Say, More string }

// stoppedAt finds the one square that turned from told to not told. Only then may the page say that this step stopped.
// runs are the finished scans, newest first.
func stoppedAt(done []*store.Scan, fs []diff.Finding) (step, device string, began, before *store.Scan) {
	if len(done) < 2 || done[0].Status != store.StatusFailed {
		return
	}
	for _, f := range fs {
		if f.Severity == "error" && f.Rule != "missing_event" {
			return
		}
	}
	m := sheetOfScan(done[0])
	if m == nil {
		return
	}
	row, col, bad := 0, 0, 0
	for i, r := range m.Rows {
		for j, p := range r.Cells {
			if p.Bad {
				row, col, bad = i, j, bad+1
			}
		}
	}
	if bad != 1 || m.Rows[row].Cells[col].Class != "none" {
		return
	}
	began = done[0]
	for _, sc := range done[1:] {
		if !comparableScans(done[0], sc) {
			return "", "", nil, nil
		}
		old := sheetOfScan(sc)
		if old == nil || row >= len(old.Rows) || old.Rows[row].Name != m.Rows[row].Name {
			return "", "", nil, nil
		}
		switch p := old.cell(row, m.Cols[col].Name); {
		case p == nil:
			return "", "", nil, nil
		case p.Class == "ok":
			return m.Cols[col].Name, kindOfDevice(m.Rows[row].Name), began, sc
		case p.Class != "none":
			return "", "", nil, nil
		}
		began = sc
	}
	return "", "", nil, nil
}

func sayOfShop(p *store.Project, done []*store.Scan, fs []diff.Finding, streak, affected, journeys int) shopSay {
	if len(done) == 0 {
		return shopSay{"No scan yet", "Run the first one to see what each tool receives on your journeys."}
	}
	l := done[0]
	heard := fmt.Sprintf("%d %s captured", l.Hits, plural(l.Hits, "hit", "hits"))
	if l.Warnings > 0 {
		heard += fmt.Sprintf(", %d %s", l.Warnings, plural(l.Warnings, "warning", "warnings"))
	}
	heard += "."
	switch l.Status {
	case store.StatusPassed:
		and := ""
		if streak > 1 {
			and = fmt.Sprintf(", and so did the %s before it", map[bool]string{true: "one", false: fmt.Sprint(streak - 1)}[streak == 2])
		}
		return shopSay{"Every step is told once", fmt.Sprintf("Scan #%d passed %s%s. %s", l.ID, ago(l.FinishedAt), and, heard)}
	case store.StatusIncomplete:
		return shopSay{"Not everything was checked", fmt.Sprintf("Scan #%d is not a pass. %s", l.ID, cmp.Or(undone(fs), "Not everything that is required could be checked."))}
	}
	if step, device, began, before := stoppedAt(done, fs); began != nil {
		if step == "Any page" {
			step = "Page views"
		}
		by := ""
		if began.Trigger == "deploy" {
			by = ", " + startedBy(began)
		}
		return shopSay{step + " stopped on " + device, fmt.Sprintf("Scan #%d found it %s%s. In the scan of %s this square was still black.", began.ID, ago(began.FinishedAt), by, moment(p.Timezone, before.FinishedAt))}
	}
	say := fmt.Sprintf("%d %s", l.Errors, plural(l.Errors, "problem", "problems"))
	if affected > 0 {
		say += fmt.Sprintf(" in %d of %d %s", affected, journeys, plural(journeys, "journey", "journeys"))
	}
	more := fmt.Sprintf("Scan #%d blocked the release, %s. ", l.ID, ago(l.FinishedAt))
	if streak > 1 {
		more = fmt.Sprintf("Scan #%d blocked the release, %s, as did the %s before it. ", l.ID, ago(l.FinishedAt), map[bool]string{true: "one", false: fmt.Sprint(streak - 1)}[streak == 2])
	}
	return shopSay{say, more + heard}
}

// ---------- the scans of a shop in a line ----------

// Result is what a run in the line says under its time.
func (x sheetRun) Result() string {
	switch {
	case x.Errors > 0:
		return fmt.Sprintf("%d wrong", x.Errors)
	case x.Status == store.StatusIncomplete:
		return "partly checked"
	}
	return "passed"
}

// Deploy is what went live before the run.
func (x sheetRun) Deploy() string {
	if x.Trigger != "deploy" {
		return ""
	}
	return deployName(x.TriggerRef)
}

// planned is a scan that is still to come.
type planned struct {
	Label, Day, Time string
}

// ahead lists what comes after the last finished scan: one that runs, one that waits for its deploy, and the next by schedule.
func ahead(p *store.Project, busy, waiting *store.Scan) (out []planned) {
	if busy != nil {
		out = append(out, planned{fmt.Sprintf("scan #%d", busy.ID), "Now", gateOf(busy.Status).Short})
	}
	if waiting != nil {
		out = append(out, planned{deployName(waiting.TriggerRef), inZone(p.Timezone, *waiting.NotBefore).Format("2 Jan"), ago(waiting.NotBefore)})
	}
	if p.PausedAt == nil && p.NextRunAt != nil {
		t := inZone(p.Timezone, *p.NextRunAt)
		out = append(out, planned{"next", t.Format("2 Jan"), t.Format("15:04")})
	}
	return out
}

// laterRuns are the days after the next one, for "then 11 Jan and 18 Jan".
func laterRuns(p *store.Project, coming []time.Time) string {
	var days []string
	for _, t := range coming[min(1, len(coming)):] {
		f := "2 Jan"
		if l := inZone(p.Timezone, t); slices.Contains(days, l.Format(f)) || l.Format(f) == inZone(p.Timezone, coming[0]).Format(f) {
			f = "15:04"
		}
		days = append(days, inZone(p.Timezone, t).Format(f))
	}
	return strings.Join(days, " and ")
}

var (
	reJourneyItem = regexp.MustCompile(`^(\s*)-\s*name:`)
	reDevices     = regexp.MustCompile(`^\s*devices?:\s*(.*)$`)
	reListItem    = regexp.MustCompile(`^\s*-\s*["']?([a-z0-9][\w .-]*?)["']?\s*$`)
	reExpects     = regexp.MustCompile(`\bevent:\s*["']?([\w.-]+)`)
)

// firstSheet is the sheet before the first scan: the squares it will fill, and none of them checked.
func firstSheet(p *store.Project) *sheet {
	var order []string
	devicesOf := map[string][]string{}
	refuses := false
	var devices, events []string
	flush := func() {
		if len(p.Devices) > 0 {
			devices = p.Devices
		}
		for _, e := range events {
			if devicesOf[e] == nil {
				order = append(order, e)
			}
			for _, d := range devices {
				if !slices.Contains(devicesOf[e], d) {
					devicesOf[e] = append(devicesOf[e], d)
				}
			}
		}
		devices, events = nil, nil
	}
	indent, listing := -1, false
	for _, line := range strings.Split(strings.ReplaceAll(p.Journeys, "\r", ""), "\n") {
		if m := reJourneyItem.FindStringSubmatch(line); m != nil && (indent < 0 || len(m[1]) <= indent) {
			flush()
			indent = len(m[1])
		}
		if m := reDevices.FindStringSubmatch(line); m != nil {
			listing = m[1] == ""
			for _, d := range strings.Split(strings.Trim(m[1], "[] "), ",") {
				if d = strings.Trim(d, ` "'`); d != "" {
					devices = append(devices, d)
				}
			}
			continue
		}
		if m := reListItem.FindStringSubmatch(line); m != nil && listing {
			devices = append(devices, m[1])
			continue
		}
		listing = false
		if m := reExpects.FindStringSubmatch(line); m != nil {
			events = append(events, m[1])
		}
		refuses = refuses || strings.Contains(line, "consent: denied")
	}
	flush()
	rep := &report.Report{}
	for _, e := range order {
		c := report.Coverage{PlanEvent: e}
		for _, d := range devicesOf[e] {
			c.Devices = append(c.Devices, report.CoverageDevice{Device: d, Status: "not_checked"})
		}
		rep.Coverage = append(rep.Coverage, c)
	}
	m := scanSheet(rep)
	if m == nil || !refuses {
		return m
	}
	m.Cols[0].Class = "cut"
	m.Cols = append([]sheetCol{{"Before the cookie answer", "must stay empty", ""}, {"After a refusal", "must stay empty", ""}}, m.Cols...)
	for i := range m.Rows {
		open := patch{Class: "off", Word: "not checked"}
		m.Rows[i].Cells = append([]patch{open, open}, m.Rows[i].Cells...)
	}
	return m
}

// spanOf writes two dates as "1 to 19 December".
func spanOf(p [2]string) string {
	a, errA := time.Parse(time.DateOnly, p[0])
	b, errB := time.Parse(time.DateOnly, p[1])
	switch {
	case errA != nil || errB != nil:
		return strings.Trim(p[0]+" to "+p[1], " to")
	case a.Equal(b):
		return a.Format("2 January")
	case a.Month() == b.Month() && a.Year() == b.Year():
		return a.Format("2") + " to " + b.Format("2 January")
	}
	return a.Format("2 January") + " to " + b.Format("2 January")
}

// ---------- pictures ----------

// bars draws the last scans of a tool, oldest first.
func bars(vals []int) template.HTML {
	if len(vals) < 2 {
		return ""
	}
	top := max(slices.Max(vals), 1)
	var d strings.Builder
	for i, v := range vals {
		fmt.Fprintf(&d, "M%d 40V%.1f", 5+14*i, 40-36*float64(v)/float64(top))
	}
	return template.HTML(fmt.Sprintf(`<svg class="bars" viewBox="0 0 %d 40" aria-hidden="true"><path d="%s"/></svg>`, 14*len(vals), d.String()))
}

// hundred is a line of a hundred dots, of which so many are large.
func hundred(n int) template.HTML {
	n = min(100, max(0, n))
	got := ""
	if n > 0 {
		got = fmt.Sprintf(`<path class="got" d="M5 6H%d"/>`, 10*n-4)
	}
	return template.HTML(`<svg class="hund" viewBox="0 0 1000 12" aria-hidden="true"><path class="rest" d="M5 6H996"/>` + got + `</svg>`)
}

// overTime draws the finished scans, oldest first: hits above the line, problems below it. done is newest first.
func overTime(done []*store.Scan) template.HTML {
	if len(done) < 2 {
		return ""
	}
	done = slices.Clone(done[:min(len(done), 24)])
	slices.Reverse(done)
	hits, errs := 1, 1
	for _, sc := range done {
		hits, errs = max(hits, sc.Hits), max(errs, sc.Errors)
	}
	var up, down strings.Builder
	for i, sc := range done {
		x := 14 + 30*i
		if sc.Hits > 0 {
			fmt.Fprintf(&up, "M%d 62V%.0f", x, 62-50*float64(sc.Hits)/float64(hits))
		}
		if sc.Errors > 0 {
			fmt.Fprintf(&down, "M%d 65V%.0f", x, 65+max(3, 28*float64(sc.Errors)/float64(errs)))
		}
	}
	w := 30 * len(done)
	return template.HTML(fmt.Sprintf(`<svg class="over" viewBox="0 0 %d 96" style="max-width:%dpx" role="img" aria-label="Hits above the line, problems below, for the last %d finished scans. Most hits %d, most problems %d."><path class="ups" d="%s"/><path class="line" d="M0 63H%d"/><path class="downs" d="%s"/></svg>`,
		w, 56*len(done), len(done), hits, slices.MaxFunc(done, func(a, b *store.Scan) int { return a.Errors - b.Errors }).Errors, up.String(), w, down.String()))
}
