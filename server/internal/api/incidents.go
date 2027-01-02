package api

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"tagproof/server/internal/diff"
	"tagproof/server/internal/store"
)

// What is wrong now and since when, next to what a single scan found.

// problemRow is one problem of a project on the page. A problem in several steps is one row.
type problemRow struct {
	store.Incident
	Steps []int
	Label string
	Work  *workBox // nil: the reader is not to know about it
}

func (p problemRow) StepText() string {
	var n []string
	for _, s := range p.Steps {
		if s > 0 {
			n = append(n, fmt.Sprint(s))
		}
	}
	switch len(n) {
	case 0:
		return ""
	case 1:
		return "step " + n[0]
	}
	return "steps " + strings.Join(n, ", ")
}

// problemRows puts the steps of a problem together when they have the same history.
func problemRows(list []store.Incident) (out []problemRow) {
	at := map[string]int{}
	for _, x := range list {
		key := fmt.Sprint(x.Fingerprint, x.State, x.FirstScan, x.EndScan, x.Clean, x.Note)
		if i, ok := at[key]; ok {
			out[i].Steps = append(out[i].Steps, x.Step)
			continue
		}
		at[key] = len(out)
		out = append(out, problemRow{Incident: x, Steps: []int{x.Step}, Label: problemLabel(x)})
	}
	return out
}

func problemLabel(x store.Incident) string {
	if x.Kind == store.KindScanner {
		return "No result"
	}
	return ruleLabel(x.Rule)
}

const maxIncidents = 500

// devicesOf says on how many devices a shop is checked, as its last result says; 0 when nobody knows.
func devicesOf(scans []store.Scan) int {
	for i := range scans {
		if m := sheetOfScan(&scans[i]); m != nil {
			return len(m.Rows)
		}
	}
	return 0
}

// notChecked tells what could not be checked from what is wrong.
func notChecked(rows []problemRow) (wrong, unchecked []problemRow) {
	for _, x := range rows {
		if x.Rule == diff.NotChecked {
			unchecked = append(unchecked, x)
		} else {
			wrong = append(wrong, x)
		}
	}
	return wrong, unchecked
}

func (s *Server) uiProblems(w http.ResponseWriter, r *http.Request) { s.problemsPage(w, r, 200, nil) }

func (s *Server) problemsPage(w http.ResponseWriter, r *http.Request, code int, actErr error) {
	p := s.projectFor(w, r)
	if p == nil {
		return
	}
	ctx := r.Context()
	open, err1 := s.Store.Incidents(ctx, p.ID, true, maxIncidents)
	ended, err2 := s.Store.Incidents(ctx, p.ID, false, 100)
	all, err3 := s.Store.ListScans(ctx, p.ID, 60)
	view, err4 := s.causeView(r, p.ID)
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		s.broken(w, "problems", err)
		return
	}
	scans := results(all)
	found := map[int64][]diff.Finding{}
	for _, sc := range scans {
		fs, err := s.Store.Findings(ctx, sc.ID)
		if err != nil {
			s.broken(w, "problems", err)
			return
		}
		found[sc.ID] = fs
	}
	// A problem that came back is open. That it was gone once is part of its history, not a second problem.
	ended = slices.DeleteFunc(ended, func(x store.Incident) bool {
		return x.EndAt == nil || slices.ContainsFunc(open, func(o store.Incident) bool { return o.Fingerprint == x.Fingerprint && o.Step == x.Step })
	})
	devices := devicesOf(all)
	wrong, unchecked := notChecked(problemRows(open))
	d := s.page(r, "Problems · "+p.Name, "projects")
	lists := [3][]*cause{view.causes(p, devices, wrong, "open"), view.causes(p, devices, unchecked, "unchecked"), view.causes(p, devices, problemRows(ended), "gone")}
	for _, l := range lists {
		for _, c := range l {
			c.live(scans, found)
		}
	}
	f := s.siftOf(r, view)
	f.apply(lists[0])
	openFirst(lists[0], lists[1], lists[2])
	rows := 0
	for _, l := range lists {
		if len(l) > 0 {
			rows += 1 + len(l) // its name has a line too
		}
	}
	busy := len(all) > 0 && !all[0].Done()
	staff := can(ctx, analyst)
	d["Open"], d["Unchecked"], d["Gone"], d["Places"] = lists[0], lists[1], lists[2], [3]int{places(lists[0]), places(lists[1]), places(lists[2])}
	d["Rows"], d["Results"], d["Say"] = rows, scans, sayOfProblems(p, lists, scans, busy, staff)
	d["Sift"], d["Members"], d["Busy"] = f, view.members, busy
	d["Project"], d["Tab"], d["Error"], d["Past"] = p, "problems", actErr, merged(s.past(r, p.ID, 0), 12)
	s.tabCounts(r, p, d)
	s.renderCode(w, code, "problems", d)
}

// tabCounts puts the numbers next to the sections of a shop.
func (s *Server) tabCounts(r *http.Request, p *store.Project, d map[string]any) {
	open, err1 := s.Store.Incidents(r.Context(), p.ID, true, maxIncidents)
	n, err2 := s.Store.CountScans(r.Context(), p.ID)
	if err := errors.Join(err1, err2); err != nil {
		s.Log.Warn("numbers of a shop", "project", p.ID, "err", err)
		return
	}
	wrong, _ := notChecked(problemRows(open))
	d["OpenProblems"], d["ScanCount"] = len(wrong), n
}

// worksAgain names the step of a visit that a cause was about, when nothing was wrong with it but that it was not recorded.
func worksAgain(c *cause) string {
	if c.Rows[0].Rule != "missing_event" || c.Rows[0].State != store.IncidentFixed {
		return ""
	}
	_, step, _ := stepOf(c.Rows[0].Event)
	for _, x := range c.Rows {
		if _, other, _ := stepOf(x.Event); other != step {
			return ""
		}
	}
	switch step {
	case "": // an event nobody knows a step for
		return ""
	case "Any page":
		return "Page views work again"
	}
	return capital(step) + " works again"
}

func things(n int, still string) string {
	return fmt.Sprintf("%d %s %swrong", n, plural(n, "thing is", "things are"), still)
}

// sayOfProblems is the first line of the problems of a shop: how many there are, or that one was repaired just now.
func sayOfProblems(p *store.Project, lists [3][]*cause, scans []store.Scan, busy, staff bool) shopSay {
	open, unchecked, gone := lists[0], lists[1], lists[2]
	if len(scans) == 0 && len(open) == 0 {
		switch {
		case busy && staff:
			return shopSay{"The first scan is on its way", "What is wrong appears here when it is done."}
		case busy:
			return shopSay{"The first check is on its way", "What is wrong appears here when it is done."}
		case staff:
			return shopSay{"No scan yet", "Run a first scan to see what is wrong."}
		}
		return shopSay{"No check yet", "You will see here what is wrong, and when it is repaired."}
	}
	var last store.Scan
	if len(scans) > 0 {
		last = scans[len(scans)-1]
	}
	n := places(open)
	var mended []*cause
	for _, c := range gone {
		if c.Rows[0].EndScan == last.ID && c.Rows[0].State == store.IncidentFixed {
			mended = append(mended, c)
		}
	}
	if len(open) == 0 {
		say := shopSay{"No problem is open", fmt.Sprintf("Scan #%d did every visit to the end, %s.", last.ID, ago(last.FinishedAt))}
		if !staff {
			say = shopSay{"Nothing wrong was seen", fmt.Sprintf("The last check did every visit to the end, %s.", ago(last.FinishedAt))}
		}
		if last.Status != store.StatusPassed || len(unchecked) > 0 { // then the last scan is no proof that all is well
			say.More = map[bool]string{true: fmt.Sprintf("Scan #%d", last.ID), false: "The last check"}[staff] + " did not check everything. " + capital(ago(last.FinishedAt)) + ", nothing wrong was seen in the part it reached."
		}
		if n := len(gone); n > 0 && staff {
			say.More += fmt.Sprintf(" %d %s gone.", n, plural(n, "cause is", "causes are"))
		}
		return say
	}
	// A repair is the news only when the same scan brought no new problem.
	if len(mended) > 0 && !slices.ContainsFunc(open, func(c *cause) bool {
		return slices.ContainsFunc(c.Rows, func(x problemRow) bool { return x.FirstScan == last.ID })
	}) {
		say := ""
		if len(mended) == 1 {
			say = worksAgain(mended[0])
			if slices.ContainsFunc(append(slices.Clone(open), gone...), func(c *cause) bool {
				return c != mended[0] && c.Label == mended[0].Label && strings.HasPrefix(c.Where, strings.Split(mended[0].Where, ",")[0]) && (c.Kind == "open" || c.Rows[0].EndScan == last.ID)
			}) {
				say = "" // it is still missing somewhere, or nobody can say
			}
		}
		if !staff {
			return shopSay{cmp.Or(say, fmt.Sprintf("%d %s repaired", len(mended), plural(len(mended), "thing is", "things are"))),
				fmt.Sprintf("%s repaired %s. %s.", plural(len(mended), "It was", "They were"), atDay(p.Timezone, *mended[0].Rows[0].EndAt), things(len(open), "still "))}
		}
		k := places(mended)
		left := fmt.Sprintf("%d %s with %d %s %s still open.", n, plural(n, "problem", "problems"), len(open), plural(len(open), "cause", "causes"), plural(n, "is", "are"))
		if say != "" {
			return shopSay{say, fmt.Sprintf("Scan #%d did the same visit and no longer saw the problem. %s", last.ID, left)}
		}
		return shopSay{fmt.Sprintf("%d %s gone", k, plural(k, "problem is", "problems are")), fmt.Sprintf("Scan #%d did the same visits again and no longer saw %s. %s", last.ID, plural(k, "it", "them"), left)}
	}
	all := !slices.ContainsFunc(open, func(c *cause) bool {
		return slices.ContainsFunc(c.Rows, func(x problemRow) bool { return x.LastScan != last.ID })
	})
	if !staff {
		if !all || last.ID == 0 {
			return shopSay{things(len(open), ""), "Each stays here until a check does the same visit and no longer sees it."}
		}
		return shopSay{things(len(open), ""), fmt.Sprintf("The last check saw %s %s.", plural(len(open), "it", "them"), ago(last.FinishedAt))}
	}
	if !all || last.ID == 0 {
		return shopSay{causesSay(len(open), n), "Each stays open until a scan does the same visit to the end and no longer sees it."}
	}
	return shopSay{causesSay(len(open), n), fmt.Sprintf("The last scan saw %s %s. Repair one cause, then check again.", plural(n, "it", "them"), ago(last.FinishedAt))}
}

func causesSay(causes, problems int) string {
	return fmt.Sprintf("%d %s, %d %s", causes, plural(causes, "cause", "causes"), problems, plural(problems, "problem", "problems"))
}

// atDay is "today at 11:26" or "on 1 January at 11:26".
func atDay(zone string, t time.Time) string {
	day := dayWords(zone, t)
	if day != "today" {
		day = "on " + day
	}
	return day + " at " + inZone(zone, t).Format("15:04")
}

func (s *Server) apiIncidents(w http.ResponseWriter, r *http.Request) {
	p := s.apiProject(w, r)
	if p == nil {
		return
	}
	out := map[string]any{}
	for name, open := range map[string]bool{"open": true, "ended": false} {
		limit := maxIncidents
		if !open {
			limit = 100
		}
		list, err := s.Store.Incidents(r.Context(), p.ID, open, limit)
		if err == nil {
			out[name], err = s.incidentViews(r, p.ID, list)
		}
		if err != nil {
			s.fail(w, err)
			return
		}
	}
	writeJSON(w, 200, out)
}
