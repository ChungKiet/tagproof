// Package recon reconciles real orders against the purchases analytics tools received.
//
// A tracking test proves one journey works; reconciliation measures what real customers' data lost:
// which orders never reached GA4 or Meta, which were received twice, which carried the wrong value,
// and which segments (device, browser, channel, day) lose the most.
package recon

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// NormID makes order ids comparable across systems: Shopify exports "#1001", GA4 usually gets "1001".
func NormID(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimLeft(s, "#")
	return strings.ToLower(strings.TrimSpace(s))
}

func normHeader(s string) string {
	s = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(s, "\ufeff")))
	var b strings.Builder
	under := false
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			under = false
		} else if !under && b.Len() > 0 {
			b.WriteByte('_')
			under = true
		}
	}
	return strings.TrimRight(b.String(), "_")
}

// columns maps logical fields to column indexes using the first alias present in the header.
// Underscores do not count, so API field names work too: "transactionId" is transaction_id.
func columns(header []string, aliases map[string][]string) map[string]int {
	idx := map[string]int{}
	for i, h := range header {
		idx[strings.ReplaceAll(normHeader(h), "_", "")] = i
	}
	out := map[string]int{}
	for field, names := range aliases {
		for _, n := range names {
			if i, ok := idx[strings.ReplaceAll(n, "_", "")]; ok {
				out[field] = i
				break
			}
		}
	}
	return out
}

func cell(rec []string, cols map[string]int, field string) string {
	i, ok := cols[field]
	if !ok || i >= len(rec) {
		return ""
	}
	return strings.TrimSpace(rec[i])
}

var timeLayouts = []string{
	time.RFC3339Nano, "2006-01-02 15:04:05 -0700", "2006-01-02 15:04:05Z07:00", "2006-01-02T15:04:05",
	"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02", "20060102",
}

var reWord = regexp.MustCompile(`\pL{2,}`)

// quoted is a value from a file, for an error message. In a file whose columns are mixed up it may be a customer's name or
// address, and the message goes to logs and alerts: words are left out, except months.
func quoted(s string) string {
	if strings.Contains(s, "@") {
		return "(an email address)"
	}
	if r := []rune(s); len(r) > 40 {
		s = string(r[:40]) + "…"
	}
	return strconv.Quote(reWord.ReplaceAllStringFunc(s, func(w string) string {
		for _, layout := range []string{"January", "Jan"} {
			if _, err := time.Parse(layout, w); err == nil {
				return w
			}
		}
		switch strings.ToUpper(w) {
		case "AM", "PM", "UTC", "GMT":
			return w
		}
		return "…"
	}))
}

// Precision is how much a written time says.
type Precision int

const (
	Day   Precision = iota // a date
	Local                  // a time without a time zone
	Exact                  // a moment
)

// ParseTime accepts the formats shop exports and analytics exports use; also Unix seconds/ms/µs. A time without a time
// zone is taken to be one of zone (nil: UTC).
func ParseTime(s string, zone *time.Location) (time.Time, Precision, error) {
	s = strings.TrimSpace(s)
	if zone == nil {
		zone = time.UTC
	}
	for _, l := range timeLayouts {
		if t, err := time.ParseInLocation(l, s, zone); err == nil {
			switch {
			case strings.Contains(l, "07"):
				return t, Exact, nil
			case strings.Contains(l, "15"):
				return t, Local, nil
			}
			return t, Day, nil
		}
	}
	// The hours and minutes of GA4: 2026120114, 202612011430. No Unix time of our days begins with 20 and is as long.
	if strings.HasPrefix(s, "20") && (len(s) == 10 || len(s) == 12) {
		if t, err := time.ParseInLocation("200601021504"[:len(s)], s, zone); err == nil {
			return t, Local, nil
		}
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		switch {
		case n > 1e15:
			return time.UnixMicro(n).UTC(), Exact, nil
		case n > 1e12:
			return time.UnixMilli(n).UTC(), Exact, nil
		case n > 1e9:
			return time.Unix(n, 0).UTC(), Exact, nil
		}
	}
	return time.Time{}, 0, fmt.Errorf("unrecognised date %s (write it like 2026-12-25 14:30)", quoted(s))
}

// ParseMoney reads "1,234.50", "1.234,50", "$29.00", "29 €". Empty means "no value".
func ParseMoney(s string) (float64, bool, error) {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsDigit(r) || r == '.' || r == ',' || r == '-' {
			b.WriteRune(r)
		}
	}
	t := b.String()
	if strings.Trim(t, "-.,") == "" {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "", "-", "–", "—", "n/a", "na", "null", "none", "nan", "(not set)":
			return 0, false, nil
		}
		return 0, false, fmt.Errorf("unrecognised amount %s", quoted(s)) // perhaps the wrong column
	}
	dot, comma := strings.LastIndex(t, "."), strings.LastIndex(t, ",")
	switch {
	case dot >= 0 && comma >= 0 && comma > dot: // 1.234,50
		t = strings.ReplaceAll(t, ".", "")
		t = strings.Replace(t, ",", ".", 1)
	case dot >= 0 && comma >= 0: // 1,234.50
		t = strings.ReplaceAll(t, ",", "")
	case comma >= 0 && len(t)-comma-1 == 2 && strings.Count(t, ",") == 1: // 29,90
		t = strings.Replace(t, ",", ".", 1)
	case comma < 0 && strings.Count(t, ".") > 1: // 1.234.000
		t = strings.ReplaceAll(t, ".", "")
	default: // 1,234 or plain
		t = strings.ReplaceAll(t, ",", "")
	}
	v, err := strconv.ParseFloat(t, 64)
	if err != nil {
		return 0, false, fmt.Errorf("unrecognised amount %s", quoted(s))
	}
	return v, true, nil
}
