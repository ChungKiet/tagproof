package api

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"tagproof/server/internal/pull"
	"tagproof/server/internal/store"
)

// Somebody with twenty shops opens the list to find the one that needs them. So the shops are not sorted by name but by
// what is the matter: something new broke, the checks themselves do not run, nobody has looked, a problem that is known.

const (
	needNew       = "new"       // a problem that began a short time ago
	needBroken    = "broken"    // the checks do not run, so silence means nothing
	needUnchecked = "unchecked" // no complete result, or an old one
	needKnown     = "known"     // a problem that has been there for a while
	needNothing   = ""

	newFor    = 72 * time.Hour
	staleFrom = 7 * 24 * time.Hour
	lateFrom  = 15 * time.Minute // the scheduler looks every minute
)

var needOrder = []string{needNew, needBroken, needUnchecked, needKnown, needNothing}

type attention struct {
	Level string `json:"level"`
	Why   string `json:"why,omitempty"`
	Href  string `json:"-"`
	count int
}

// attend looks at one project. scans are its latest, the newest first.
func attend(p *store.Project, scans []store.Scan, open []store.Incident, sources []store.Connection, now time.Time) attention {
	at := fmt.Sprintf("/projects/%d", p.ID)
	var done, last *store.Scan
	active := false
	for i := range scans {
		sc := &scans[i]
		if !tells(sc) {
			continue
		}
		if last == nil {
			last = sc
		}
		if sc.Done() {
			done = sc
			break
		}
		active = active || sc.Status != store.StatusError
	}

	fresh, known, unread := 0, 0, 0
	var since time.Time
	for _, x := range open {
		switch {
		case x.Kind == store.KindCheck:
			unread++
		case x.Kind != store.KindTracking:
		case now.Sub(x.FirstAt) < newFor:
			if fresh++; since.IsZero() || x.FirstAt.Before(since) {
				since = x.FirstAt
			}
		default:
			known++
		}
	}
	if fresh > 0 {
		return attention{needNew, fmt.Sprintf("%d new %s since %s", fresh, plural(fresh, "problem", "problems"), since.UTC().Format("2 Jan")), at + "/problems", fresh}
	}

	switch {
	case last != nil && last.Status == store.StatusError:
		return attention{needBroken, "The last check did not run", fmt.Sprintf("/scans/%d", last.ID), 1}
	case p.PausedAt == nil && p.Schedule != "" && p.NextRunAt == nil:
		return attention{needBroken, "The schedule is not valid, so nothing starts", at + "/settings#schedule", 1}
	case p.PausedAt == nil && p.NextRunAt != nil && now.Sub(*p.NextRunAt) > lateFrom && !active:
		return attention{needBroken, "The check planned for " + p.NextRunAt.UTC().Format("2 Jan, 15:04") + " UTC has not started", at, 1}
	}
	for _, c := range sources {
		if pull.NeedsPerson(c.State) {
			return attention{needBroken, "The orders cannot be loaded any more", at + "/recon", 1}
		}
	}

	switch {
	case done == nil && active:
		return attention{needUnchecked, "The first check is on its way", fmt.Sprintf("/scans/%d", last.ID), 0}
	case done == nil:
		return attention{needUnchecked, "Never checked", at, 0}
	case now.Sub(*scanTime(*done)) > staleFrom:
		why := fmt.Sprintf("Not checked for %d days", int(now.Sub(*scanTime(*done)).Hours()/24))
		if p.PausedAt != nil {
			why += ", paused"
		}
		return attention{needUnchecked, why, at, 0}
	case unread > 0 || done.Status == store.StatusIncomplete:
		unread = max(unread, 1)
		return attention{needUnchecked, fmt.Sprintf("%d %s could not be checked", unread, plural(unread, "thing", "things")), fmt.Sprintf("/scans/%d", done.ID), unread}
	}
	if known > 0 {
		return attention{needKnown, fmt.Sprintf("%d known %s", known, plural(known, "problem", "problems")), at + "/problems", known}
	}
	return attention{}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// attentionOf reads what attend needs.
func (s *Server) attentionOf(ctx context.Context, p *store.Project, scans []store.Scan) (attention, error) {
	open, err := s.Store.Incidents(ctx, p.ID, true, 200)
	if err != nil {
		return attention{}, err
	}
	sources, err := s.Store.Connections(ctx, p.ID)
	if err != nil {
		return attention{}, err
	}
	return attend(p, scans, open, sources, time.Now()), nil
}

// byAttention sorts what needs somebody to the top; then by how much there is, then by name.
func byAttention[T any](list []T, of func(T) (attention, string)) {
	slices.SortStableFunc(list, func(x, y T) int {
		a, an := of(x)
		b, bn := of(y)
		return cmp.Or(cmp.Compare(slices.Index(needOrder, a.Level), slices.Index(needOrder, b.Level)), cmp.Compare(b.count, a.count), cmp.Compare(strings.ToLower(an), strings.ToLower(bn)))
	})
}
