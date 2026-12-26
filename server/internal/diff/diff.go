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
	// Unverified: in the previous scan and not seen now, but the journey stopped early on that device,
	// so it may well still be there.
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

// Compare returns what changed from prev to cur. A nil prev means "first scan": everything is new.
func Compare(prev, cur []Finding) Result {
	before := make(map[string]Finding, len(prev))
	for _, f := range prev {
		before[f.Fingerprint] = f
	}
	now := make(map[string]bool, len(cur))
	stopped := map[[2]string]bool{} // journey, device
	var r Result
	for _, f := range cur {
		now[f.Fingerprint] = true
		if f.Rule == StepFailed || f.Rule == NotChecked && f.Journey != "(all)" {
			stopped[[2]string{f.Journey, f.Device}] = true
		}
		old, seen := before[f.Fingerprint]
		switch {
		case !seen:
			r.New = append(r.New, f)
		case old.Severity == "warning" && f.Severity == "error":
			r.New = append(r.New, f) // escalated
		default:
			r.Persisting = append(r.Persisting, f)
		}
	}
	for _, f := range prev {
		switch {
		case now[f.Fingerprint]:
		case f.Rule != StepFailed && f.Rule != NotChecked && (stopped[[2]string{f.Journey, f.Device}] || f.Journey == "(all)" && len(stopped) > 0):
			r.Unverified = append(r.Unverified, f)
		default:
			r.Resolved = append(r.Resolved, f)
		}
	}
	for _, s := range [][]Finding{r.New, r.Resolved, r.Unverified, r.Persisting} {
		sort.SliceStable(s, func(i, j int) bool { return s[i].Severity == "error" && s[j].Severity != "error" })
	}
	return r
}
