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
	// Step counts from 1; 0 is a finding about the whole journey. It is the first step when there are several.
	Step int `json:"step,omitempty"`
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
	was, unproven := stoppedIn(prev), Absence(cur)
	var r Result
	for _, f := range cur {
		old, seen := before[f.Fingerprint]
		switch {
		case !seen:
			if prev != nil && f.Rule != StepFailed && f.Rule != NotChecked {
				if settings != "" {
					f.Why = settings + ", so it may be older"
				} else if was.at(f) != "" {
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
		if f.Why = settings; f.Why == "" {
			f.Why = unproven(f)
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

// Absence tells for a problem that is not among the findings of a scan why that is no proof of a repair, or "" when it
// is one: the scan did the same thing, to the end, and the tool still sent the event.
func Absence(cur []Finding) func(Finding) string {
	is := stoppedIn(cur)
	silent := map[[3]string]bool{} // journey, device, event
	for _, f := range cur {
		if f.Event != "" && (f.Rule == missing || f.Rule == neverSeen) {
			silent[[3]string{f.Journey, f.Device, f.Event}] = true
		}
	}
	return func(f Finding) string {
		if f.Rule == NotChecked {
			return ""
		}
		if s := is[[2]string{f.Journey, f.Device}]; f.Rule == StepFailed && s.why != "" && (f.Step == 0 || s.step > f.Step) {
			return "" // it got past this step
		}
		if why := is.at(f); why != "" {
			return why
		}
		if f.Rule != missing && f.Rule != neverSeen && f.Event != "" && (silent[[3]string{f.Journey, f.Device, f.Event}] || silent[[3]string{all, all, f.Event}]) {
			return "the event itself was missing this time"
		}
		return ""
	}
}

// stopped holds the journeys, by device, that did not get to their end, and why.
type stopped map[[2]string]stop

type stop struct {
	why  string
	step int
}

const (
	stoppedEarly = "the journey did not get to the end this time"
	leftOut      = "the visit that buys was left out this time"
)

func stoppedIn(fs []Finding) stopped {
	s := stopped{}
	for _, f := range fs {
		k := [2]string{f.Journey, f.Device}
		if f.Rule == StepFailed {
			s[k] = stop{stoppedEarly, f.Step}
		} else if f.Rule == NotChecked && f.Journey != all && s[k].why == "" {
			s[k] = stop{why: leftOut}
		}
	}
	return s
}

func (s stopped) at(f Finding) string {
	if why := s[[2]string{f.Journey, f.Device}].why; why != "" || f.Journey != all || len(s) == 0 {
		return why
	}
	for _, x := range s {
		if x.why == stoppedEarly {
			return stoppedEarly
		}
	}
	return leftOut
}
