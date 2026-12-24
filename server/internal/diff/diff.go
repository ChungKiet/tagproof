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
}

type Result struct {
	// New: found now, not in the previous scan (or there it was only a warning and is now an error).
	New []Finding `json:"new"`
	// Resolved: in the previous scan, gone now.
	Resolved []Finding `json:"resolved"`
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
	var r Result
	for _, f := range cur {
		now[f.Fingerprint] = true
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
		if !now[f.Fingerprint] {
			r.Resolved = append(r.Resolved, f)
		}
	}
	for _, s := range [][]Finding{r.New, r.Resolved, r.Persisting} {
		sort.SliceStable(s, func(i, j int) bool { return s[i].Severity == "error" && s[j].Severity != "error" })
	}
	return r
}
