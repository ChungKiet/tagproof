package api

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"tagproof/server/internal/pull"
)

// This preview only checks saved day boundaries and load quality. The reconciliation
// engine still decides which individual orders can be matched, including edge cases.
type periodCheck struct {
	From, To, Error     string
	Total, Ready, Empty int
	Warnings            []string
	Ranges              []dayRange
	Sources             []connRow
	Retry               bool
}

type dayRange struct {
	From, To, Reason string
	Days             int
	Ready            bool
}

func checkPeriod(rows []connRow, query url.Values, now time.Time) *periodCheck {
	var shop, ga connRow
	for _, c := range rows {
		if c.State == "unused" {
			continue
		}
		switch c.Slot {
		case "orders":
			shop = c
		case "tracked-ga4":
			ga = c
		}
	}
	if shop.Slot == "" || ga.Slot == "" {
		return nil
	}
	p := &periodCheck{Sources: []connRow{shop, ga}}
	if !query.Has("from") && !query.Has("to") {
		zone, err := time.LoadLocation(shop.Zone)
		if err != nil {
			zone = time.UTC
		}
		// The newest days are never ready: GA4 still changes them. Starting with them would look like something is missing.
		last := now.In(zone).Add(-pull.Settles-pull.Every).AddDate(0, 0, -1)
		p.From = last.AddDate(0, 0, -13).Format(time.DateOnly)
		p.To = last.Format(time.DateOnly)
	} else {
		p.From, p.To = query.Get("from"), query.Get("to")
	}
	// Iterate date labels in UTC. Actual source intervals below may be 23 or 25 hours.
	from, err1 := time.Parse(time.DateOnly, p.From)
	to, err2 := time.Parse(time.DateOnly, p.To)
	if err1 != nil || err2 != nil || from.Year() < 1 || to.Before(from) || to.After(from.AddDate(0, 0, 399)) {
		p.Error = "Choose a start and end date in order, up to 400 days."
		return p
	}

	if shop.Zone != ga.Zone {
		p.Warnings = append(p.Warnings, "Time zones differ. Only dates with identical start and end times count as full shared days.")
	}
	switch {
	case shop.Currency == "" || ga.Currency == "":
		p.Warnings = append(p.Warnings, "A reporting currency is missing. Check both currencies before comparing revenue.")
	case !strings.EqualFold(shop.Currency, ga.Currency):
		p.Warnings = append(p.Warnings, "Reporting currencies differ. Check each order’s currency before comparing revenue.")
	}
	for _, c := range p.Sources {
		switch c.State {
		case "needs_you":
			p.Warnings = append(p.Warnings, "Restore access to "+c.Who()+". This preview uses saved data.")
		case "loading", "waiting":
			p.Warnings = append(p.Warnings, c.Who()+" is waiting for a complete load. Saved days are shown below.")
		}
		if c.Reach > 0 {
			zone, err := time.LoadLocation(c.Zone)
			if err == nil && p.From < now.In(zone).AddDate(0, 0, -c.Reach).Format(time.DateOnly) {
				p.Warnings = append(p.Warnings, fmt.Sprintf("%s can only fetch the last %d days. Older gaps may need a file export.", c.Who(), c.Reach))
			}
		}
	}
	for date := from; !date.After(to); date = date.AddDate(0, 0, 1) {
		name := date.Format(time.DateOnly)
		a, b := shop.calendar[name], ga.calendar[name]
		reason, retry := dayProblem(a, b)
		p.Retry = p.Retry || retry
		ready := reason == ""
		p.Total++
		if ready {
			p.Ready++
			reason = "Both sources loaded"
			if a.Count == 0 {
				reason = "Both loaded, zero Shopify orders"
				p.Empty++
			}
		}
		n := len(p.Ranges)
		if n == 0 || p.Ranges[n-1].Reason != reason {
			p.Ranges = append(p.Ranges, dayRange{From: name, Reason: reason, Ready: ready})
		}
		last := &p.Ranges[len(p.Ranges)-1]
		last.To = name
		last.Days++
	}
	return p
}

func dayProblem(shop, ga pull.LoadedDay) (string, bool) {
	var reasons []string
	retry := false
	for i, d := range []pull.LoadedDay{shop, ga} {
		source := []string{"Shopify", "GA4"}[i]
		switch {
		case d.From.IsZero():
			reasons = append(reasons, source+" not loaded")
			retry = true
		case d.Incomplete:
			reasons = append(reasons, source+" returned partial data")
			retry = true
		case d.Retry:
			reasons = append(reasons, source+" needs a refresh")
			retry = true
		case !d.Final:
			reasons = append(reasons, source+" may still change")
		}
	}
	if len(reasons) == 0 && (!shop.From.Equal(ga.From) || !shop.To.Equal(ga.To)) {
		return "Different day boundaries", false
	}
	return strings.Join(reasons, ", "), retry
}
