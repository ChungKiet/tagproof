package api

import "tagproof/server/internal/scanner"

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
