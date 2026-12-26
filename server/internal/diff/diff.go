// Package diff compares the findings of two scans by issue fingerprint.
package diff

import "sort"

// Finding is the part of an issue that matters for comparing scans.
type Finding struct {
	Fingerprint string `json:"fingerprint"`
	Rule        string `json:"rule"`
	Severity    string `json:"severity"`
	Message     string `json:"message"`
	Journey     string `json:"journey"`
	Device      string `json:"device"`
	Event       string `json:"event,omitempty"` // the event of the plan it is about
	// Why says, in a comparison, what the finding cannot be told apart from.
	Why string `json:"why,omitempty"`
	// Where is read from the report of the scan, not from the database.
	Where *Where `json:"where,omitempty"`
}

// Where names the step in which a finding was seen. The address arrives masked.
type Where struct {
	Step    string `json:"step"`
	N       int    `json:"n"`
	Of      int    `json:"of"`
	Consent string `json:"consent"`
	URL     string `json:"url"`
	At      string `json:"at,omitempty"`
}

// StepFailed is the rule of a journey step that could not run; the steps after it are not checked.
const StepFailed = "step_failed"

// NotChecked is the rule of a required event that no step could check, or of a journey left out because it places an order.
const NotChecked = "requirement_not_checked"

type Result struct {
	// New: found now, not in the previous scan (or there it was only a warning and is now an error).
	New []Finding `json:"new"`
	// Resolved: in the previous scan, gone now.
	Resolved []Finding `json:"resolved"`
	// Unverified: in the previous scan and not seen now, but this scan did not look at the same thing: the settings
	// changed, the journey stopped early on that device, or the event itself was missing. Why says which.
	Unverified []Finding `json:"unverified,omitempty"`
	// Persisting: in both scans.
	Persisting []Finding `json:"persisting"`
}

func (r Result) NewErrors() int      { return count(r.New, "error") }
func (r Result) ResolvedErrors() int { return count(r.Resolved, "error") }

func count(fs []Finding, sev string) int {
	n := 0
	for _, f := range fs {
		if f.Severity == sev {
			n++
		}
	}
	return n
}

// Compare returns what changed from prev to cur. A nil prev means "first scan": everything is new. settings says how
// the two scans differed in what they were told to do, or is "": then nothing that is gone counts as resolved.
func Compare(prev, cur []Finding, settings string) Result {
	before := make(map[string]Finding, len(prev))
	for _, f := range prev {
		before[f.Fingerprint] = f
	}
	now := make(map[string]bool, len(cur))
	for _, f := range cur {
		now[f.Fingerprint] = true
	}
	was, is := stoppedIn(prev), stoppedIn(cur)
	silent := map[[3]string]bool{} // journey, device, event
	for _, f := range cur {
		if f.Event != "" && (f.Rule == missing || f.Rule == neverSeen) {
			silent[[3]string{f.Journey, f.Device, f.Event}] = true
		}
	}
	var r Result
	for _, f := range cur {
		old, seen := before[f.Fingerprint]
		switch {
		case !seen:
			if prev != nil && f.Rule != StepFailed && f.Rule != NotChecked {
				if settings != "" {
					f.Why = settings + ", so it may be older"
				} else if was.at(f) {
					f.Why = "the earlier scan did not get to the end here, so it may be older"
				}
			}
			r.New = append(r.New, f)
		case old.Severity == "warning" && f.Severity == "error":
			r.New = append(r.New, f) // escalated
		default:
			r.Persisting = append(r.Persisting, f)
		}
	}
	for _, f := range prev {
		if now[f.Fingerprint] {
			continue
		}
		switch {
		case settings != "":
			f.Why = settings
		case f.Rule == StepFailed || f.Rule == NotChecked:
		case is.at(f):
			f.Why = "the journey did not get to the end this time"
		case f.Rule != missing && f.Rule != neverSeen && f.Event != "" && (silent[[3]string{f.Journey, f.Device, f.Event}] || silent[[3]string{all, all, f.Event}]):
			f.Why = "the event itself was missing this time"
		}
		if f.Why != "" {
			r.Unverified = append(r.Unverified, f)
		} else {
			r.Resolved = append(r.Resolved, f)
		}
	}
	for _, s := range [][]Finding{r.New, r.Resolved, r.Unverified, r.Persisting} {
		sort.SliceStable(s, func(i, j int) bool { return s[i].Severity == "error" && s[j].Severity != "error" })
	}
	return r
}

const (
	missing   = "missing_event"
	neverSeen = "never_observed"
	all       = "(all)" // journey and device of a finding about the whole scan
)

// stopped holds the journeys, by device, that did not get to their end.
type stopped map[[2]string]bool

func stoppedIn(fs []Finding) stopped {
	s := stopped{}
	for _, f := range fs {
		if f.Rule == StepFailed || f.Rule == NotChecked && f.Journey != all {
			s[[2]string{f.Journey, f.Device}] = true
		}
	}
	return s
}

func (s stopped) at(f Finding) bool {
	return s[[2]string{f.Journey, f.Device}] || f.Journey == all && len(s) > 0
}
