package api

import (
	"strings"

	"tagproof/server/internal/scanner"
)

type buttonGroup struct {
	Label, Suggested string
	Devices          []scanner.ButtonCheck
}

// Match labels across devices, retaining the individual observations even when they disagree.
func buttonGroups(checks []scanner.ButtonCheck) []buttonGroup {
	var groups []buttonGroup
	seen := make(map[[2]string]int)
nextCheck:
	for _, check := range checks {
		key := [2]string{check.Kind, check.Label}
		i, ok := seen[key]
		if !ok {
			i = len(groups)
			seen[key] = i
			groups = append(groups, buttonGroup{Label: check.Label, Suggested: check.Suggested})
		}
		for j := range groups[i].Devices {
			row := &groups[i].Devices[j]
			if row.Status == check.Status && row.Detail == check.Detail && row.Suggested == check.Suggested {
				row.Device += " + " + check.Device
				continue nextCheck
			}
		}
		groups[i].Devices = append(groups[i].Devices, check)
	}
	return groups
}

// wayRow is one way for a visitor to reach the business, and whether a tool learned of it.
type wayRow struct {
	Name, Note string
	Devices    []wayAnswer // one answer, or one for the computer and one for the phone
}

type wayAnswer struct{ Device, Class, Says string } // Class: of the square. An empty frame here is a sign, not a proof.

var wayAnswers = map[string]wayAnswer{
	"seen":         {"", "ok", "Click event seen"},
	"unseen":       {"", "none", "No matching event"},
	"review":       {"", "part", "Check event"},
	"measured":     {"", "ok", "Measured"},
	"not_measured": {"", "none", "Not measured"},
}

func wayAnswerOf(status, device string) wayAnswer {
	a, ok := wayAnswers[status]
	if !ok {
		a = wayAnswer{"", "off", "Not tested"}
	}
	a.Device = device
	return a
}

// waysOf puts the clicks that were tried and the enquiries into one list: both ask whether a tool learned of it.
func waysOf(checks []scanner.ButtonCheck, leads []scanner.AuditLead) []wayRow {
	var rows []wayRow
	for _, g := range buttonGroups(checks) {
		row := wayRow{Name: g.Label}
		var notes []string
		for _, c := range g.Devices {
			for _, device := range []string{"computer", "phone"} {
				if strings.Contains(c.Device, device) {
					row.Devices = append(row.Devices, wayAnswerOf(c.Status, device))
				}
			}
			if c.Detail == "" {
				continue
			}
			note := c.Detail
			if len(g.Devices) > 1 {
				note = "On the " + c.Device + ": " + note
			}
			notes = append(notes, strings.TrimRight(note, ".")+".")
		}
		if len(row.Devices) == 2 && row.Devices[0].Device == "phone" {
			row.Devices[0], row.Devices[1] = row.Devices[1], row.Devices[0]
		}
		row.Note = strings.Join(notes, " ")
		rows = append(rows, row)
	}
	for _, l := range leads {
		rows = append(rows, wayRow{Name: l.Name, Note: l.Note, Devices: []wayAnswer{wayAnswerOf(l.Result, "")}})
	}
	return rows
}
