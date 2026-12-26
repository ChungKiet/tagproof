package recon

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

// Amount is a sum in one currency. Without a currency the file did not name one.
type Amount struct {
	Currency string  `json:"currency"`
	Value    float64 `json:"value"`
}

// Sums holds one amount per currency: amounts in different currencies are never added.
type Sums []Amount

func (s *Sums) Add(currency string, v float64) {
	for i := range *s {
		if (*s)[i].Currency == currency {
			(*s)[i].Value += v
			return
		}
	}
	*s = append(*s, Amount{currency, v})
}

func (s Sums) tidy() Sums {
	for i := range s {
		s[i].Value = round2(s[i].Value)
	}
	slices.SortFunc(s, func(a, b Amount) int { return strings.Compare(a.Currency, b.Currency) })
	return s
}

func (a Amount) String() string { return strings.TrimSpace(Money(a.Value) + " " + a.Currency) }

func (s Sums) join(text func(Amount) string) string {
	var out []string
	for _, a := range s {
		if a.Value != 0 || len(s) == 1 {
			out = append(out, text(a))
		}
	}
	if len(out) == 0 {
		return "0.00"
	}
	return strings.Join(out, " and ")
}

// String lists the amounts: "1,200.00 USD and 300.00 EUR".
func (s Sums) String() string { return s.join(Amount.String) }

func (s Sums) signed() string {
	return s.join(func(a Amount) string {
		if a.Value > 0 {
			return "+" + a.String()
		}
		return a.String()
	})
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

// Money formats an amount with thousands separators.
func Money(v float64) string {
	s := fmt.Sprintf("%.2f", math.Abs(v))
	whole, dec, _ := strings.Cut(s, ".")
	var b strings.Builder
	if v < 0 {
		b.WriteByte('-')
	}
	for i, r := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String() + "." + dec
}
