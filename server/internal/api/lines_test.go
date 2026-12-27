package api

import (
	"strings"
	"testing"

	"tagproof/server/internal/report"
	"tagproof/server/internal/scanner"
)

func classes(l line) string {
	var out []string
	for _, k := range l.Marks {
		out = append(out, k.Class)
	}
	return strings.Join(out, " ")
}

func TestAuditLines(t *testing.T) {
	n := func(i int) *int { return &i }
	cell := func(vendor, stage, device string, count *int) scanner.AuditCell {
		return scanner.AuditCell{Vendor: vendor, Stage: stage, Device: device, Count: count}
	}
	rep := &scanner.AuditReport{IsShop: true, Matrix: []scanner.AuditCell{
		cell("meta", "page", "computer", n(2)), cell("meta", "product", "computer", n(1)), cell("meta", "add_to_cart", "computer", n(1)), cell("meta", "checkout", "computer", n(1)),
		cell("ga4", "page", "computer", n(2)), cell("ga4", "product", "computer", n(1)), cell("ga4", "add_to_cart", "computer", n(1)), cell("ga4", "checkout", "computer", nil),
		cell("meta", "page", "phone", n(3)), cell("meta", "product", "phone", n(1)), cell("meta", "add_to_cart", "phone", n(0)), cell("meta", "checkout", "phone", n(1)),
		cell("ga4", "page", "phone", n(5)), cell("ga4", "product", "phone", n(2)), cell("ga4", "add_to_cart", "phone", n(1)),
	}}
	m := auditLines(rep)
	if m == nil || len(m.Lines) != 3 || len(m.Stops) != 5 {
		t.Fatalf("%+v", m)
	}
	// The same result on both devices is one line; a stage nobody reached and one the report does not name are not a pass.
	if l := m.Lines[0]; l.Name != vendorLabel("ga4") || l.Sub != "computer and phone" || classes(l) != "sent sent sent off off" {
		t.Errorf("GA4: %+v", l)
	}
	if l := m.Lines[1]; l.Sub != "computer" || classes(l) != "sent sent sent sent off" {
		t.Errorf("Meta on a computer: %+v", l)
	}
	if l := m.Lines[2]; l.Sub != "phone" || classes(l) != "sent sent gap sent off" {
		t.Errorf("Meta on a phone: %+v", l)
	}
	if !m.Gap() || !m.Off() {
		t.Error("the legend lacks a sign that is used")
	}

	// No shop, no walk through it and no report: no diagram.
	other := *rep
	other.IsShop = false
	onlyPages := &scanner.AuditReport{IsShop: true, Matrix: []scanner.AuditCell{cell("ga4", "page", "computer", n(1)), cell("ga4", "product", "computer", nil)}}
	if auditLines(&other) != nil || auditLines(onlyPages) != nil || auditLines(nil) != nil || auditLines(&scanner.AuditReport{IsShop: true}) != nil {
		t.Error("a diagram without anything to draw")
	}
}

func TestScanLines(t *testing.T) {
	rep := &report.Report{}
	add := func(event string, status ...string) {
		c := report.Coverage{PlanEvent: event}
		for i, s := range status {
			if s != "" {
				c.Devices = append(c.Devices, report.CoverageDevice{Device: []string{"desktop", "phone"}[i], Status: s})
			}
		}
		rep.Coverage = append(rep.Coverage, c)
	}
	if scanLines(rep) != nil || scanLines(nil) != nil {
		t.Error("nothing is required, nothing to draw")
	}
	add("optional")
	add("view_item", "sent", "sent")
	add("add_to_cart", "sent", "missing")
	add("newsletter_sign_up", "not_checked")
	m := scanLines(rep)
	if strings.Join(m.Stops, ",") != "Product page,Add to cart,newsletter sign up" || len(m.Lines) != 2 || m.Down {
		t.Fatalf("%+v", m)
	}
	if m.Lines[0].Sub != "desktop" || classes(m.Lines[0]) != "sent sent off" || classes(m.Lines[1]) != "sent gap none" || !m.None() {
		t.Errorf("%+v", m.Lines)
	}
	for i := range maxAcross {
		add("more"+strings.Repeat("e", i), "sent")
	}
	if !scanLines(rep).Down {
		t.Error("too many stops for one row still stand in one")
	}

	// Tools with their own names for a step share the stop, and each has its own line.
	rep = &report.Report{}
	add("meta.AddToCart", "sent", "missing")
	add("ga4.purchase", "sent", "sent")
	add("ga4.add_to_cart", "sent", "sent")
	add("ga4.begin_checkout", "sent")
	m = scanLines(rep)
	if strings.Join(m.Stops, ",") != "Add to cart,Checkout,Purchase" || len(m.Lines) != 4 {
		t.Fatalf("%+v", m)
	}
	if l := m.Lines[0]; l.Name != "GA4" || l.Sub != "desktop" || classes(l) != "sent sent sent" {
		t.Errorf("%+v", l)
	}
	if l := m.Lines[3]; l.Name != vendorLabel("meta") || l.Sub != "phone" || classes(l) != "gap none none" {
		t.Errorf("%+v", l)
	}
	// A second requirement for the same step may not cover up the first.
	add("ga4.page_view", "missing")
	add("ga4.PageView", "sent")
	if m = scanLines(rep); len(m.Stops) != 5 || !m.Gap() {
		t.Errorf("%+v", m)
	}
}

func TestDevicesOfALine(t *testing.T) {
	m := &lineMap{}
	for _, d := range []string{"computer", "phone", "tablet"} {
		m.add("GA4", d, []stopMark{markSent})
	}
	if len(m.Lines) != 1 || m.Lines[0].Sub != "computer, phone and tablet" {
		t.Errorf("%+v", m.Lines)
	}
}
