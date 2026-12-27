package api

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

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
		list = append(list, todo{x.Need.Level, levelKind[x.Need.Level], x.Name, x.Need.Why, x.Need.Href, levelDo[x.Need.Level]})
	}
	for _, x := range silent {
		if urgent && x.Level == needUnchecked {
			more++
			continue
		}
		list = append(list, x)
	}
	if can(r.Context(), analyst) {
		var own []todo
		if n := s.mine(r); n > 0 {
			own = append(own, todo{needNew, "Given to you", fmt.Sprintf("%d %s", n, plural(n, "problem is", "problems are")+" yours"), "Your team put your name on it", "/problems?who=me", "Open my list"})
		}
		if requests > 0 {
			own = append(own, todo{needUnchecked, "Requests", fmt.Sprintf("%d %s for daily checks", requests, plural(requests, "visitor asks", "visitors ask")), "They wait for your answer", "/audits", "Read and answer"})
		}
		list = append(own, list...)
	}
	if len(list) > maxTodos {
		more += len(list) - maxTodos
		list = list[:maxTodos]
	}
	return list, more
}

// silence says whether a shop is watched while nobody would hear of a problem. Nothing on the shop itself shows that.
func (s *Server) silence(r *http.Request, p *store.Project) []todo {
	if p.PausedAt != nil || p.Schedule == "" && !p.WatchChanges {
		return nil
	}
	if len(p.AlertTargets()) == 0 {
		return []todo{{needUnchecked, "No alerts", p.Name, "It is checked, but nobody is told when something breaks", fmt.Sprintf("/projects/%d#alerts", p.ID), "Say who is told"}}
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
	return []todo{{needBroken, "Alerts are lost", p.Name, "Messages do not reach " + strings.Join(lost, " and "), fmt.Sprintf("/projects/%d/messages", p.ID), "See why"}}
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
		if given[store.Subject{Project: x.ProjectID, Topic: x.Fingerprint}] {
			byProject[x.ProjectID] = append(byProject[x.ProjectID], x)
		}
	}
	for _, list := range byProject {
		n += len(problemRows(list)) // as the list of problems counts them
	}
	return n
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
	return out
}
