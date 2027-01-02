package api

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"tagproof/server/internal/diff"
	"tagproof/server/internal/store"
)

// The first page answers one question for everybody who opens it: is there something for me to do? What that is depends
// on the reader. Who runs the checks gets the shops, the requests and the problems given to them; who may only look gets
// their shops in plain words.

const maxTodos = 4 // more is a list, and the list is below

type todo struct {
	Level string // as attention.Level, for the colour
	Kind  string // the word above it
	Title string
	Why   string
	Href  string
	Do    string // the words of the link
	Patch patch  // the square of the shop
	N     int    // or a number, where it is about several things

	// When the page is opened again and this is no longer on it, Done says so. That is true only once the shop has nothing
	// of a higher or the same Rank: see "what was done since the last look" in app.js.
	Key, Done string
}

func (t todo) Rank() int { return attention{Level: t.Level}.Rank() }

// Rank is higher the sooner somebody should look; 0 when nothing is the matter.
func (a attention) Rank() int { return len(needOrder) - 1 - slices.Index(needOrder, a.Level) }

// done is what may be said of a shop once its entry is gone.
func (a attention) done() string {
	switch {
	case a.Level == needNew || a.Level == needKnown:
		return "has no open problem left"
	case a.Level == needUnchecked:
		return "was checked"
	case strings.Contains(a.Why, "orders"):
		return "loads its orders again"
	}
	return "is checked again"
}

// levelKind and levelDo say in words what a level of attention means and what to do about it.
var (
	levelKind = map[string]string{needNew: "New problem", needBroken: "Checks do not run", needUnchecked: "Not checked", needKnown: "Known problem"}
	levelDo   = map[string]string{needNew: "See what broke", needBroken: "See what stopped", needUnchecked: "Open the shop", needKnown: "Open the list"}
)

// urgent says whether somebody should look today.
func (a attention) urgent() bool { return a.Level == needNew || a.Level == needBroken }

// gaps says whether a shop has no complete and recent result. Then the page may not say that all is well, not even when the
// last result was a pass: it can be weeks old.
func gaps(rows []projectRow) bool {
	return slices.ContainsFunc(rows, func(x projectRow) bool {
		return x.Need.Level == needUnchecked || x.Gate.Class != "passing" && x.Gate.Class != "blocked"
	})
}

// todos lists what waits for this reader, the most pressing first. rows are sorted by attention.
// silent are the shops whose alerts reach nobody.
func (s *Server) todos(r *http.Request, rows []projectRow, silent []todo, requests int) (list []todo, more int) {
	urgent := slices.ContainsFunc(rows, func(x projectRow) bool { return x.Need.urgent() })
	for _, x := range rows {
		if x.Need.Level == needNothing || x.Need.Level == needUnchecked && x.Need.Why == "The first check is on its way" {
			continue
		}
		if urgent && !x.Need.urgent() { // what can wait does not stand beside what cannot
			more++
			continue
		}
		square := patch{Class: "off"} // nobody looked, or the checks do not run
		if x.Need.Level == needNew || x.Need.Level == needKnown {
			square = x.Sheet.Worst()
		}
		list = append(list, todo{Level: x.Need.Level, Kind: levelKind[x.Need.Level], Title: x.Name, Why: x.Need.Why, Href: x.Need.Href, Do: levelDo[x.Need.Level], Patch: square, Key: fmt.Sprintf("shop-%d", x.ID), Done: x.Need.done()})
	}
	for _, x := range silent {
		if urgent && x.Level == needUnchecked {
			more++
			continue
		}
		list = append(list, x)
	}
	var own []todo
	if can(r.Context(), analyst) {
		if n := s.mine(r); n > 0 {
			own = append(own, todo{Level: needNew, Kind: "Given to you", Title: fmt.Sprintf("%d %s", n, plural(n, "problem is", "problems are")+" yours"), Why: "Your team put your name on it", Href: "/problems?who=me", Do: "Open my list", N: n, Key: "mine", Done: "Nothing is left on your list"})
		}
		if requests > 0 {
			own = append(own, todo{Level: needUnchecked, Kind: "Requests", Title: fmt.Sprintf("%d %s for daily checks", requests, plural(requests, "visitor asks", "visitors ask")), Why: "They wait for your answer", Href: "/audits", Do: "Read and answer", N: requests, Key: "requests", Done: "No request waits for an answer"})
		}
	}
	if room := maxTodos - len(own); len(list) > room { // the list below has the shops, not the reader's own work
		more += len(list) - room
		list = list[:room]
	}
	if can(r.Context(), owner) { // who answers for the shops reads of them first, who works on them of their own work
		return append(list, own...), more
	}
	return append(own, list...), more
}

// silence says whether a shop is watched while nobody would hear of a problem. Nothing on the shop itself shows that.
func (s *Server) silence(r *http.Request, p *store.Project) []todo {
	if p.PausedAt != nil || p.Schedule == "" && !p.WatchChanges {
		return nil
	}
	if len(p.AlertTargets()) == 0 {
		return []todo{{Level: needUnchecked, Kind: "No alerts", Title: p.Name, Why: "It is checked, but nobody is told when something breaks", Href: fmt.Sprintf("/projects/%d#alerts", p.ID), Do: "Say who is told", Patch: patch{Class: "off"}, Key: fmt.Sprintf("alerts-%d", p.ID), Done: "tells somebody when something breaks"}}
	}
	var lost []string
	for _, x := range s.recipients(r, p) {
		if x.Last != nil && x.Last.Trouble() {
			lost = append(lost, x.To)
		}
	}
	if len(lost) == 0 {
		return nil
	}
	return []todo{{Level: needBroken, Kind: "Alerts are lost", Title: p.Name, Why: "Messages do not reach " + strings.Join(lost, " and "), Href: fmt.Sprintf("/projects/%d/messages", p.ID), Do: "See why", Patch: patch{Class: "off"}, Key: fmt.Sprintf("alerts-%d", p.ID), Done: "loses no alert any more"}}
}

// mine counts the open problems the reader looks after.
func (s *Server) mine(r *http.Request) (n int) {
	a := accessOf(r)
	if a == nil || a.User == nil {
		return 0
	}
	work, err := s.Store.WorkOf(r.Context(), 0, 0)
	if err != nil {
		s.Log.Warn("problems of somebody", "err", err)
		return 0
	}
	given := map[store.Subject]bool{}
	for sub, w := range work {
		if sub.Project != 0 && w.Task != nil && w.Task.UserID == a.User.ID {
			given[sub] = true
		}
	}
	if len(given) == 0 {
		return 0
	}
	open, err := s.Store.OpenEverywhere(r.Context(), maxIncidents)
	if err != nil {
		s.Log.Warn("problems of somebody", "err", err)
		return 0
	}
	byProject := map[int64][]store.Incident{}
	for _, x := range open {
		if x.Rule != diff.NotChecked && given[store.Subject{Project: x.ProjectID, Topic: x.Fingerprint}] {
			byProject[x.ProjectID] = append(byProject[x.ProjectID], x)
		}
	}
	for _, list := range byProject {
		n += len(problemRows(list)) // as the list of problems counts them
	}
	return n
}

// wallPair is one step of a shop in the table of all shops: a square for each device, in the order of its sheet.
type wallPair struct {
	Step  string
	Cells []patch
}

// wallSteps are the columns of that table. Every shop has the same, so that a column can be read from top to bottom.
var wallSteps = func() (out []string) {
	out = append(out, "Cookies")
	for _, st := range steps {
		out = append(out, st.Name)
	}
	return out
}()

// wall lays the sheet of a shop into the columns all shops share. A step the plan does not ask for stays a dash.
func (m *sheet) wall() (out []wallPair) {
	for _, step := range wallSteps {
		w := wallPair{Step: step}
		if m == nil {
			w.Cells = []patch{{Class: "off", Word: "not checked"}}
			out = append(out, w)
			continue
		}
		for i := range m.Rows {
			p := patch{Class: "na", Word: "not asked for"}
			if step == "Cookies" {
				p.Word = "no case found"
				for _, quiet := range []string{"After a refusal", "Before the cookie answer"} {
					if c := m.cell(i, quiet); c != nil && c.Bad {
						p = *c
					}
				}
			} else if c := m.cell(i, step); c != nil {
				p = *c
			}
			w.Cells = append(w.Cells, p)
		}
		out = append(out, w)
	}
	return out
}

// wrongAt lists what is wrong in a shop, in groups, as its owner reads it.
func (s *Server) wrongAt(ctx context.Context, project int64) ([]problemGroup, error) {
	open, err := s.Store.Incidents(ctx, project, true, maxIncidents)
	if err != nil {
		return nil, err
	}
	var wrong []problemRow
	for _, x := range problemRows(open) {
		if x.Rule != diff.NotChecked && x.Kind == store.KindTracking {
			wrong = append(wrong, x)
		}
	}
	return groupProblems(wrong), nil
}

// problemGroup puts the open problems of one kind together: fourteen trackers that ignore the cookie choice are one thing
// to repair, not fourteen.
type problemGroup struct {
	Label string
	Rows  []problemRow
}

func (g problemGroup) Tools() (out []string) {
	seen := map[string]bool{}
	for _, x := range g.Rows {
		for _, v := range vendorsOf(x.Finding) {
			if v = vendorLabel(v); !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
	}
	return out
}

// groupProblems keeps the order: a group stands where its first problem stood.
func groupProblems(rows []problemRow) (out []problemGroup) {
	at := map[string]int{}
	for _, x := range rows {
		i, ok := at[x.Label]
		if !ok {
			i = len(out)
			at[x.Label] = i
			out = append(out, problemGroup{Label: x.Label})
		}
		out[i].Rows = append(out[i].Rows, x)
	}
	// The first one is the headline on the page of a client: what is most serious, not what was found last.
	slices.SortStableFunc(out, func(a, b problemGroup) int { return b.weight() - a.weight() })
	return out
}

// privacyRules are the problems that can break the law, not only a report.
var privacyRules = map[string]bool{"consent_violation": true, "server_consent_violation": true, "pii_leak": true, "server_unhashed_pii": true}

func (g problemGroup) weight() (n int) {
	for _, x := range g.Rows {
		if privacyRules[x.Rule] {
			return 2
		}
		if x.Severity == "error" {
			n = 1
		}
	}
	return n
}
