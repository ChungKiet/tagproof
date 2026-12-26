package recon

import (
	"fmt"
	"strings"
)

// DisplayName is how a destination is written in findings.
func DisplayName(n string) string {
	switch strings.ToLower(n) {
	case "ga4":
		return "GA4"
	case "meta":
		return "Meta"
	case "tiktok":
		return "TikTok"
	case "ads":
		return "Google Ads"
	}
	return n
}

// findings puts what the comparison found into sentences, for people and for alerts. What has an explanation is no
// finding. A gap is told as a gap in tracking: the shop has the money.
func (d *Destination) findings(opt Options) []Finding {
	var out []Finding
	name := DisplayName(d.Name)
	subject := ""
	add := func(sev, kind, format string, a ...any) {
		out = append(out, Finding{Severity: sev, Destination: d.Name, Kind: kind, Subject: subject, Text: fmt.Sprintf(format, a...)})
	}
	if d.Locked != "" {
		add("critical", "locked", "%s The orders were not compared one by one.", d.Locked)
		return append(out, d.notes...)
	}
	if d.NotCompared > 0 {
		if d.Orders == 0 && d.loaded {
			add("warning", "not_compared", "Nothing was compared: the data of %s for the days of these orders was not loaded.", name)
			return out
		}
		if d.Orders == 0 {
			add("critical", "not_compared", "The %s file and the orders have no day in common, so nothing was compared. Export both for the same dates.", name)
			return out
		}
		if n, when := d.holesOf("period"); n > 0 {
			if d.loaded {
				add("warning", "not_compared", "%s (%s) %s not compared: the data of %s for those days was not loaded.", count(n, "order"), when, plural(n, "was", "were"), name)
			} else {
				add("warning", "not_compared", "%s (%s) %s not compared: the %s file does not cover those days. Export both for the same dates.",
					count(n, "order"), when, plural(n, "was", "were"), name)
			}
		}
		if n, when := d.holesOf("period_open"); n > 0 {
			add("serious", "not_compared", "The %s file holds none of the %s %s. Either the export does not cover those days, or %s recorded no purchases then. They are not counted as missing: export both for the same dates to find out.",
				name, count(n, "order"), when, name)
		}
	}
	if d.OutsideHits > 0 && d.loaded {
		add("warning", "outside_hits", "%s in %s %s from days whose orders were not loaded, and %s not compared.", count(d.OutsideHits, "purchase"), name, plural(d.OutsideHits, "is", "are"), plural(d.OutsideHits, "was", "were"))
	} else if d.OutsideHits > 0 {
		add("warning", "outside_hits", "%s in the %s file %s from days the orders file does not cover, and %s not compared.", count(d.OutsideHits, "purchase"), name, plural(d.OutsideHits, "is", "are"), plural(d.OutsideHits, "was", "were"))
	}
	out = append(out, d.notes...)
	if d.Orders == 0 {
		return out
	}
	miss := 1 - d.Match.P
	sev := "warning"
	if miss >= 0.2 {
		sev = "critical"
	} else if miss >= 0.1 {
		sev = "serious"
	}
	if d.Missing > 0 {
		hint := ""
		if d.NoID > 0 {
			hint = fmt.Sprintf(" Up to %d of them may be among the purchases without an id.", min(d.NoID, d.Missing))
		}
		if d.incomplete != "" {
			sev = "warning"
			hint += " Some may have arrived all the same: " + d.incomplete + "."
		}
		add(sev, "missing", "%s has no purchase for %d of %s (%s), order value %s.%s", name, d.Missing, count(d.Orders, "order"), pct(miss), d.MissingValue, hint)
	}
	for _, s := range d.Segments {
		subject = s.Dimension + "=" + s.Value
		for _, f := range s.Flags {
			switch f {
			case "low_match":
				if s.ExplainedBy != "" {
					continue // reported through the dimension that explains it
				}
				add("serious", "segment_low_match", "%s receives only %s of orders with %s = %s (%d orders, 95%% CI %s–%s), against %s overall.",
					name, pct(s.Match.P), s.Dimension, s.Value, s.Orders, pct(s.Match.Lo), pct(s.Match.Hi), pct(d.Match.P))
			case "high_duplicates":
				add("warning", "segment_duplicates", "%s received %s of %s = %s orders more than once, against %s overall.",
					name, pct(s.Duplicate.P), s.Dimension, s.Value, pct(ratio(d.Duplicated, d.Matched)))
			case "high_mismatch":
				add("serious", "segment_mismatch", "%s records a different value for %s of %s = %s orders, against %s overall.",
					name, pct(s.Mismatch.P), s.Dimension, s.Value, pct(ratio(d.Mismatched, d.Matched)))
			}
		}
	}
	subject = ""
	if d.Duplicated > 0 {
		s := "warning"
		if ratio(d.Duplicated, d.Matched) >= 0.02 {
			s = "serious"
		}
		add(s, "duplicates", "%s received %s more than once (%s, value %s if it counts them again).", name, count(d.Duplicated, "order"), count(d.ExtraHits, "extra purchase"), d.RepeatValue)
	}
	if n := d.Mismatched - d.NoValue - d.CurrencyDiff; n > 0 {
		sev, hint := "serious", ""
		if !d.goodsKnown && strings.EqualFold(d.Name, "ga4") {
			// GA4 leaves shipping and tax out by definition, so this is no proof without the subtotal.
			sev, hint = "warning", " GA4 leaves shipping and tax out of the value by definition: add the Subtotal column to the orders file to tell that from a real error."
		}
		add(sev, "value_mismatch", "%s recorded a different value for %s, compared with %s; net difference %s.%s", name, count(n, "order"), BasisText(d.Basis), d.ValueGap.signed(), hint)
	}
	if d.NoValue > 0 {
		add("serious", "no_value", "%s received %s without a value.", name, count(d.NoValue, "purchase"))
	}
	if d.CurrencyDiff > 0 {
		add("serious", "currency", "%s received %s in a different currency than the order.", name, count(d.CurrencyDiff, "purchase"))
	}
	if d.NoID > 0 {
		add("serious", "no_id", "%s received %s without an order id: nothing says which orders they belong to, and repeats cannot be recognised.", name, count(d.NoID, "purchase"))
	}
	if d.Orphans > 0 {
		add("warning", "orphans", "%s received %s whose transaction id matches no order (e.g. %s): test orders, or an id that is not the order number.",
			name, count(d.Orphans, "purchase"), strings.Join(d.unknownIDs[:min(3, len(d.unknownIDs))], ", "))
	}
	if n := d.Undecided; n > 0 {
		add("warning", "undecided", "%s cannot be decided: the files contradict themselves about them. They are in no share.", count(n, "order"))
	}
	return out
}
