package api

import (
	"fmt"
	"html/template"
	"slices"
	"sort"
	"strings"

	"tagproof/server/internal/scanner"
	"tagproof/server/internal/store"
)

// Scores describe observed browser checks, independent of the release gate.
// Keep the coverage signature separate so a skipped area cannot improve a trend.
type healthScore struct {
	Points, Checked, Total, Passed, Improve, Failed int
	Omitted                                         []string
	Untracked                                       bool // no tool on the site: nothing to score
	coverage                                        string
	results                                         map[string]string
}

func trackingHealth(areas []store.AuditArea) healthScore {
	h := healthScore{Total: len(auditAreas)}
	states, notes := map[string]string{}, map[string]string{}
	for _, a := range areas {
		if _, ok := auditAreas[a.Area]; !ok {
			continue
		}
		if prev, exists := states[a.Area]; exists && prev != a.Status {
			states[a.Area] = "conflict"
			continue
		}
		states[a.Area], notes[a.Area] = a.Status, a.Note
	}
	// The words of src/audit/findings.ts. Reports from before it had the first ones only said the second.
	h.Untracked = notes["pages"] == "No tracking was found" || states["pages"] == "warning" && notes["consent"] == "No banner, and no known tracking tool runs"
	var included []string
	for key, name := range auditAreas {
		switch states[key] {
		case "pass":
			h.Passed++
		case "warning":
			h.Improve++
		case "fail":
			h.Failed++
		default:
			h.Omitted = append(h.Omitted, name)
			continue
		}
		included = append(included, key)
	}
	sort.Strings(h.Omitted)
	sort.Strings(included)
	h.coverage = strings.Join(included, ",")
	h.results = states
	h.Checked = len(included)
	if h.Scored() {
		h.Points = (100*h.Passed + 50*h.Improve + h.Checked/2) / h.Checked
	}
	return h
}

// Scored says whether there is a number. Where no tool runs, the parts that are in order say nothing about tracking.
func (h healthScore) Scored() bool { return h.Checked > 0 && !h.Untracked }

// halftone draws a score of the past as a hundred dots, one for each point, from the bottom up.
func halftone(points int) template.HTML {
	row := func(b *strings.Builder, n, y int) {
		for x := range n {
			fmt.Fprintf(b, "M%d %dh0", x*10+5, 95-y*10)
		}
	}
	var off, on strings.Builder
	for y := range 10 {
		row(&off, 10, y)
		if n := min(10, points-y*10); n > 0 {
			fmt.Fprintf(&on, `<path class="on" style="--i:%d" d="`, y)
			row(&on, n, y)
			on.WriteString(`"/>`)
		}
	}
	return template.HTML(`<svg class="ht" viewBox="0 0 100 100" aria-hidden="true"><path class="off" d="` + off.String() + `"/>` + on.String() + `</svg>`)
}

// dots draws the score of this report as a hundred dots: in one long row, and in four rows for a phone. Also in src/audit/score.ts.
func dots(points int) template.HTML {
	var rest, got strings.Builder
	for y := range 4 {
		fmt.Fprintf(&rest, "M5 %dH246", y*10+5)
		if n := min(25, points-y*25); n > 0 {
			fmt.Fprintf(&got, "M5 %dH%d", y*10+5, n*10-4)
		}
	}
	long := ""
	if points > 0 {
		long = fmt.Sprintf("M5 6H%d", points*10-4)
	}
	return template.HTML(`<svg class="dots long" viewBox="0 0 1000 12" aria-hidden="true"><path class="rest" d="M5 6H996"/><path class="got" d="` + long +
		`"/></svg><svg class="dots block" viewBox="0 0 250 40" aria-hidden="true"><path class="rest" d="` + rest.String() + `"/><path class="got" d="` + got.String() + `"/></svg>`)
}

var areaMarks = map[string]string{
	"ok":   `<rect x="1" y="1" width="26" height="26" fill="currentColor"/><path class="in" d="m8 14.5 4.2 4.2L20.5 10"/>`,
	"warn": `<path d="M2 9V2h7M19 2h7v7M26 19v7h-7M9 26H2v-7"/><path d="M14 8v8M14 19.5v.5"/>`,
	"bad":  `<path d="M2 2h24v24H2zM9.5 9.5l9 9M18.5 9.5l-9 9"/>`,
	"none": `<path stroke-width="1.5" stroke-dasharray="4 3.3" d="M2 2h24v24H2z"/><path d="M10 14h8"/>`,
}

// areaMark is the sign of one part of the check: filled, an open frame, a red frame, or dashes where nobody looked.
func areaMark(class string) template.HTML {
	return template.HTML(`<svg class="mk mk-` + class + `" viewBox="0 0 28 28" aria-hidden="true">` + areaMarks[class] + `</svg>`)
}

type auditPoint struct {
	ID               int64
	Date             string
	Score            healthScore
	Errors, Warnings int
}

// Bars are ordered by audit sequence. A missing score is never a zero.
type scoreBar struct {
	auditPoint
	Comparable bool
}

type auditHistory struct {
	Bars               []scoreBar
	Improved, Declined []string
	Rows               []auditPoint
	Change             string
}

func historyFor(list []store.Audit) auditHistory {
	var t auditHistory
	for _, a := range list {
		if !a.Done() || a.Public {
			continue
		}
		when := a.QueuedAt
		if a.FinishedAt != nil {
			when = *a.FinishedAt
		}
		t.Rows = append(t.Rows, auditPoint{a.ID, when.UTC().Format("02 Jan 2006 · 15:04"), trackingHealth(a.Areas), a.Errors, a.Warnings})
	}
	if len(t.Rows) < 2 {
		return t
	}
	last, prior := t.Rows[0].Score, t.Rows[1].Score
	for _, p := range slices.Backward(t.Rows) {
		t.Bars = append(t.Bars, scoreBar{p, p.Score.Scored() && p.Score.coverage == last.coverage})
	}
	if last.Scored() && prior.Scored() && last.coverage == prior.coverage {
		weight := map[string]int{"pass": 2, "warning": 1, "fail": 0}
		for key, name := range auditAreas {
			curr, ok := weight[last.results[key]]
			if !ok {
				continue
			}
			switch old := weight[prior.results[key]]; {
			case curr > old:
				t.Improved = append(t.Improved, name)
			case curr < old:
				t.Declined = append(t.Declined, name)
			}
		}
		slices.Sort(t.Improved)
		slices.Sort(t.Declined)
	}
	switch {
	case !last.Scored() || !prior.Scored() || last.coverage != prior.coverage:
		t.Change = "Different coverage · scores not compared"
	case last.Points == prior.Points:
		t.Change = "Score unchanged"
	default:
		t.Change = fmt.Sprintf("%+d points since the previous report", last.Points-prior.Points)
	}
	return t
}

// A device contrast is evidence for a place to look at first, never a proven cause.
type investigation struct {
	ID, Proof, Check    string
	Stage, Device, Tool string
	Missing             bool
}

func investigate(rep *scanner.AuditReport) []investigation {
	if rep == nil {
		return nil
	}
	type counts struct {
		phone, computer         *int
		seenPhone, seenComputer bool
		invalid                 bool
	}
	type key struct{ vendor, stage string }
	by := map[key]counts{}
	for _, c := range rep.Matrix {
		k := key{c.Vendor, c.Stage}
		v := by[k]
		switch c.Device {
		case "phone":
			if v.seenPhone {
				v.invalid = true
			}
			v.phone, v.seenPhone = c.Count, true
		case "computer":
			if v.seenComputer {
				v.invalid = true
			}
			v.computer, v.seenComputer = c.Count, true
		}
		by[k] = v
	}
	var result []investigation
	for _, stage := range []string{"product", "add_to_cart", "checkout"} {
		event := map[string]string{"product": "Product view", "add_to_cart": "Add to cart", "checkout": "Checkout"}[stage]
		for _, vendor := range []string{"ga4", "meta", "tiktok"} {
			v := by[key{vendor, stage}]
			if v.invalid || v.phone == nil || v.computer == nil {
				continue
			}
			tool := map[string]string{"ga4": "GA4", "meta": "Meta Pixel", "tiktok": "TikTok"}[vendor]
			for _, f := range rep.Findings {
				if f.Certainty != "confirmed" {
					continue
				}
				suffix := vendor + "-" + stage
				missing := f.ID == "shop-missing-"+suffix
				repeat := f.ID == "duplicate-"+suffix || strings.HasPrefix(f.ID, "duplicate-"+suffix+"-")
				if !missing && !repeat {
					continue
				}
				phone, computer := *v.phone, *v.computer
				if phone < 0 || computer < 0 {
					continue
				}
				which := ""
				if computer == 1 && ((missing && phone == 0) || (repeat && phone > 1)) {
					which = "phone"
				}
				if phone == 1 && ((missing && computer == 0) || (repeat && computer > 1)) {
					which = "computer"
				}
				if which == "" {
					continue
				}
				n, other, check := phone, "computer", ""
				if which == "computer" {
					n, other = computer, "phone"
				}
				if missing {
					check = "The " + other + " gets one event and the " + which + " none. Compare the template and the trigger of the two, with the same product and cookie choice."
				} else {
					check = fmt.Sprintf("The %s sends %d events for one action and the %s one. Look for two senders, such as a theme script and a tag manager. Repeat one action and check each destination ID.", which, n, other)
				}
				result = append(result, investigation{
					ID: f.ID, Proof: fmt.Sprintf("Phone %d · Computer %d", phone, computer),
					Check: check, Tool: tool, Stage: event, Device: which, Missing: missing,
				})
				break
			}
		}
	}
	return result
}

// clues says for a finding where to look first. Several tools that miss the same action on the same device may share one
// trigger, even when each has a tag of its own.
func clues(rows []investigation) map[string]string {
	type key struct{ stage, device string }
	tools := map[key][]string{}
	for _, r := range rows {
		if k := (key{r.Stage, r.Device}); r.Missing && !slices.Contains(tools[k], r.Tool) {
			tools[k] = append(tools[k], r.Tool)
		}
	}
	out := map[string]string{}
	for _, r := range rows {
		out[r.ID] = r.Check
		names := tools[key{r.Stage, r.Device}]
		if !r.Missing || len(names) < 2 {
			continue
		}
		both, other := "both", "computer"
		if len(names) > 2 {
			both = "all"
		}
		if r.Device == "computer" {
			other = "phone"
		}
		out[r.ID] = listOf(names) + " " + both + " miss it on the " + r.Device + ", and each got one event on the " + other + ". They may share one trigger. " +
			"Do the step once on each device with the same product and cookie choice, and compare the data layer event in Tag Assistant. " +
			"No event there: look at the shop's own code. An event there: look at the tag triggers and consent checks."
	}
	return out
}
