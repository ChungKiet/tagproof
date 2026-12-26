package recon

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"
)

// Orders are followed from one comparison to the next: data that comes late settles what was open, and what a shop or a
// tool changes afterwards must not pass unseen.

// Snapshot is how every order stood in one comparison, for each tool that was compared.
type Snapshot map[string]map[string]Stand

// Stand is how one order stood. The full id is not kept, only its hash and its end.
type Stand struct {
	State string `json:"s"` // received, or the key of its group
	Day   string `json:"d"`
	ID    string `json:"i"` // masked
}

const received = "received"

// standing says for one tool how each order stands.
type standing struct {
	order *Order
	id    string
	state string
}

// Since is what became of the orders of an earlier comparison.
type Since struct {
	Run    int64     `json:"run"`
	At     time.Time `json:"at"`
	Note   string    `json:"note,omitempty"` // why they cannot be followed
	New    int       `json:"new"`            // orders that were not there
	Same   int       `json:"same"`           // orders that stand as they did
	Older  int       `json:"older"`          // orders from before the days that are compared now, or from days that are not loaded
	Groups []Group   `json:"groups"`
}

var sinceText = []Group{
	{Key: "since-lost", Class: Check, Of: "order", Title: "Had a purchase then, have none now",
		Why: "{tool} no longer shows a purchase it had. Data was deleted or filtered there, or this data covers less than the last.",
		Do:  "Look one up in {tool}. If it is there, load or export these days again."},
	{Key: "since-gone", Class: Unclear, Of: "order", Title: "Not in the orders any more", Why: "They were there last time, on days that are still compared. They were deleted in the shop, or the export has another filter."},
	{Key: "since-waits", Class: Unclear, Of: "order", Title: "Judged then, open now", Why: "This time their day is not covered, or the data contradicts itself about them."},
	{Key: "since-arrived", Class: Explained, Of: "order", Title: "Received after all", Why: "Last time {tool} had no purchase for them. It came later."},
	{Key: "since-settled", Class: Explained, Of: "order", Title: "Waited then, judged now", Why: "Last time they were too recent, or their day was not there yet."},
	{Key: "since-shop", Class: Explained, Of: "order", Title: "Changed by the shop", Why: "They were cancelled, refunded or restored since, or the statuses that are left out are others now."},
}

// Snapshot tells how the orders stand. The salt keeps ids of two projects from having the same hash.
func (r *Result) Snapshot(salt string) Snapshot {
	out := Snapshot{}
	for i := range r.Destinations {
		d := &r.Destinations[i]
		if d.Locked == "" && len(d.standings) > 0 {
			out[d.Name] = d.snapshot(salt)
		}
	}
	return out
}

func (d *Destination) snapshot(salt string) map[string]Stand {
	out := map[string]Stand{}
	twice := map[string]bool{}
	for _, s := range d.standings {
		k := hashID(salt, s.id)
		if _, ok := out[k]; ok {
			twice[k] = true
		}
		out[k] = Stand{s.state, s.order.Created.Format(time.DateOnly), Mask(s.id)}
	}
	for k := range twice { // which of them is which cannot be told
		delete(out, k)
	}
	return out
}

func hashID(salt, id string) string {
	sum := sha256.Sum256([]byte(salt + "\x00" + NormID(id)))
	return hex.EncodeToString(sum[:12])
}

// settled says what a state amounts to: r received, m missing, x left out, w not judged.
func settled(state string) byte {
	switch state {
	case received:
		return 'r'
	case "missing":
		return 'm'
	case "excluded", "offsite":
		return 'x'
	}
	return 'w'
}

// Follow says what became of the orders since an earlier comparison.
func (r *Result) Follow(run int64, at time.Time, before Snapshot, salt string, max int) {
	for i := range r.Destinations {
		d := &r.Destinations[i]
		was, ok := before[d.Name]
		if !ok || d.Locked != "" || len(d.standings) == 0 {
			continue
		}
		d.follow(&Since{Run: run, At: at}, was, salt, max)
	}
}

func (d *Destination) follow(s *Since, was map[string]Stand, salt string, max int) {
	now := d.snapshot(salt)
	first := ""
	for _, x := range now {
		if first == "" || x.Day < first {
			first = x.Day
		}
	}
	g := newGroups(DisplayName(d.Name), max)
	g.texts = sinceText
	order := func(key string, x standing, why string) { g.order(key, x.order, x.id, "", why) }
	for _, x := range d.standings {
		k := hashID(salt, x.id)
		if _, ok := now[k]; !ok {
			continue
		}
		old, ok := was[k]
		if !ok {
			s.New++
			continue
		}
		result := map[byte]string{'r': "received", 'm': "without a purchase"}[settled(x.state)]
		switch from, to := settled(old.State), settled(x.state); {
		case from == to:
			s.Same++
		case to == 'x':
			order("since-shop", x, "left out now")
		case from == 'x':
			order("since-shop", x, "counts again")
		case to == 'w':
			order("since-waits", x, "")
		case from == 'w':
			order("since-settled", x, result)
		case to == 'r':
			order("since-arrived", x, "")
		default:
			order("since-lost", x, "")
		}
	}
	kept, inside := 0, 0
	for k, old := range was {
		_, here := now[k]
		switch {
		case here:
			kept, inside = kept+1, inside+1
		case old.Day < first || d.notLoaded(old.Day):
			s.Older++
		default:
			inside++
			g.add("since-gone", Item{ID: old.ID, Day: old.Day})
		}
	}
	// Another column of ids, or another shop: everything would seem to be gone and new.
	if inside > 0 && kept*2 < inside {
		*s = Since{Run: s.Run, At: s.At, Note: fmt.Sprintf("Only %d of %s of that comparison are found again. The files may hold another kind of number, or another shop, so the orders are not followed.", kept, count(inside, "order"))}
		s.Groups, d.Since = []Group{}, s
		return
	}
	s.Groups = g.list()
	d.Since = s
}

// notLoaded says whether the orders of a day are not there because the day was not loaded.
func (d *Destination) notLoaded(day string) bool {
	if d.gaps == nil {
		return false
	}
	return d.gaps(day)
}
