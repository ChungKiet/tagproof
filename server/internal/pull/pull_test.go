package pull_test

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/pull"
	"tagproof/server/internal/pull/fakeapi"
	"tagproof/server/internal/recon"
	"tagproof/server/internal/store"
	"tagproof/server/internal/vault"
)

const zoneName = "America/New_York"

type lab struct {
	*testing.T
	api    *fakeapi.API
	st     *store.Store
	run    *pull.Runner
	now    time.Time
	log    bytes.Buffer
	slept  []time.Duration
	id     int64
	db     string
	dialer pull.Dialer
}

// A shop with orders for some days, seen at noon of 20 December 2026. The clocks of New York changed on 1 November.
func newLab(t *testing.T, days, perDay, lost int) *lab {
	l := &lab{T: t, api: fakeapi.New(zoneName)}
	l.now = time.Date(2026, 12, 20, 17, 0, 0, 0, time.UTC)
	l.api.Now = func() time.Time { return l.now }
	l.api.Fill(days, perDay, lost)
	srv := httptest.NewServer(l.api)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	l.db = filepath.Join(dir, "t.db")
	st, err := store.Open(l.db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	v, err := vault.Open(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	p := &store.Project{Name: "Shop", Journeys: "x", Plan: "x"}
	if err := st.CreateProject(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	l.st, l.id = st, p.ID
	l.dialer = pull.Dialer{Shopify: srv.URL, Google: srv.URL, Sleep: func(_ context.Context, d time.Duration) error { l.slept = append(l.slept, d); return nil }}
	l.run = &pull.Runner{Store: st, Vault: v, Dial: l.dialer.Dial, Now: func() time.Time { return l.now }, Log: slog.New(slog.NewTextHandler(&l.log, nil))}
	secret, _ := json.Marshal(pull.ShopifySecret{ID: l.api.ClientID, Secret: l.api.ClientSecret})
	l.connect("orders", store.KindShopify, fakeapi.Shop, secret)
	key, err := pull.ReadGoogleKey(l.api.KeyFile)
	if err != nil {
		t.Fatal(err)
	}
	secret, _ = json.Marshal(key)
	l.connect("tracked-ga4", store.KindGA4, fakeapi.Property, secret)
	return l
}

func (l *lab) connect(slot, kind, account string, secret []byte) {
	l.Helper()
	d := &store.Connection{ProjectID: l.id, Slot: slot, Kind: kind, Account: account, Secret: l.run.Vault.Seal(secret, pull.Owner(l.id, slot))}
	if err := l.st.SaveDraft(l.Context(), d); err != nil {
		l.Fatal(err)
	}
	if err := l.st.ConfirmDraft(l.Context(), l.id, slot, d.ID); err != nil {
		l.Fatal(err)
	}
}

func (l *lab) conn(slot string) *store.Connection {
	l.Helper()
	c, err := l.st.Connection(l.Context(), l.id, slot, false)
	if err != nil {
		l.Fatal(err)
	}
	return c
}

// load runs one load of a source and returns what is noted about it.
func (l *lab) load(slot string) *store.Connection {
	l.Helper()
	if err := l.run.Load(l.Context(), l.conn(slot)); err != nil {
		l.Fatal(err)
	}
	c := l.conn(slot)
	if c.RunningAt != nil {
		l.Fatal("a finished load is marked as running")
	}
	return c
}

func (l *lab) ok(slot string) {
	l.Helper()
	if c := l.load(slot); c.State != store.SourceOK || c.DoneAt == nil || c.NextAt == nil || c.NextAt.Sub(l.now) != pull.Every {
		l.Fatalf("%s: %s %q, next %v", slot, c.State, c.Message, c.NextAt)
	}
}

func (l *lab) days(slot string) (out []string) {
	l.Helper()
	all, err := l.st.SourceDays(l.Context(), l.conn(slot).ID, true)
	if err != nil {
		l.Fatal(err)
	}
	for _, d := range all {
		out = append(out, d.Day)
	}
	return out
}

func (l *lab) compare() (recon.Destination, recon.Result) {
	l.Helper()
	o, err := pull.Orders(l.Context(), l.st, l.conn("orders"))
	if err != nil {
		l.Fatal(err)
	}
	p, err := pull.Purchases(l.Context(), l.st, l.conn("tracked-ga4"))
	if err != nil {
		l.Fatal(err)
	}
	res := recon.Reconcile(o, map[string]*recon.Purchases{"ga4": p}, []string{"ga4"}, recon.DefaultOptions())
	return res.Destinations[0], res
}

// lost counts the orders GA4 did not get, placed before the given time and on none of the days.
func (l *lab) lost(before time.Time, not ...string) (n int) {
	z, _ := time.LoadLocation(zoneName)
	for _, o := range l.api.Orders {
		if o.Purchases == 0 && o.Created.Before(before) && !slices.Contains(not, o.Created.In(z).Format(time.DateOnly)) {
			n++
		}
	}
	return n
}

func day(s string) time.Time {
	z, _ := time.LoadLocation(zoneName)
	t, err := time.ParseInLocation(time.DateOnly, s, z)
	if err != nil {
		panic(err)
	}
	return t
}

func TestLoadAndLoadAgain(t *testing.T) {
	l := newLab(t, 40, 12, 9)
	l.ok("orders")
	l.ok("tracked-ga4")
	// The days of the window that an app may read: 59 of them, without today.
	if d := l.days("orders"); len(d) != 59 || d[0] != "2026-10-22" || d[58] != "2026-12-19" {
		t.Fatalf("%d days from %s to %s", len(d), d[0], d[len(d)-1])
	}
	if d := l.days("tracked-ga4"); len(d) != 63 {
		t.Fatalf("%d days of GA4", len(d))
	}
	d, res := l.compare()
	recent := l.now.Add(-48 * time.Hour)
	if want := l.lost(recent); d.Missing != want || want < 40 || d.Orphans != 0 || d.NotCompared != 0 || d.Mismatched != 0 {
		t.Fatalf("missing %d of %d, want %d; unknown %d, not compared %d, wrong %d", d.Missing, d.Orders, want, d.Orphans, d.NotCompared, d.Mismatched)
	}
	pending := 0
	for _, o := range l.api.Orders {
		if o.Created.After(recent) && o.Created.Before(day("2026-12-20")) {
			pending++
		}
	}
	if d.Pending != pending || pending == 0 || d.Orders+d.Pending != res.InFile {
		t.Fatalf("pending %d, want %d; %d of %d compared", d.Pending, pending, d.Orders, res.InFile)
	}

	// Again: the same result, and only what may have changed is asked for: the last three days of GA4, the list of
	// changed orders and no day.
	l.api.Set(func(a *fakeapi.API) { a.ShopRequests, a.GA4Requests = nil, nil })
	l.ok("orders")
	l.ok("tracked-ga4")
	if s, g := len(l.api.ShopRequests), len(l.api.GA4Requests); s != 2 || g != 1+3 {
		t.Errorf("%d requests to Shopify, %d to GA4", s, g)
	}
	again, res2 := l.compare()
	if again.Missing != d.Missing || again.Orders != d.Orders || res2.InFile != res.InFile || again.Hits != d.Hits {
		t.Fatalf("loading twice changed %+v to %+v", d.Match, again.Match)
	}

	// Two days later: two more days, and the ones that were recent are judged now.
	l.now = l.now.AddDate(0, 0, 2)
	l.api.Set(func(a *fakeapi.API) { a.ShopRequests = nil })
	l.ok("orders")
	l.ok("tracked-ga4")
	if n := len(l.days("orders")); n != 61 || len(l.api.ShopRequests) != 4 { // what is there stays, also beyond the 60 days
		t.Fatalf("%d days, %d requests", n, len(l.api.ShopRequests))
	}
	if d, _ = l.compare(); d.Missing != l.lost(l.now.Add(-48*time.Hour)) || d.Pending != 0 {
		t.Fatalf("missing %d, pending %d", d.Missing, d.Pending)
	}
}

// The same data as files and through the interfaces gives the same numbers.
func TestSameAsFiles(t *testing.T) {
	l := newLab(t, 30, 15, 7)
	l.api.Set(func(a *fakeapi.API) {
		a.Orders[20].Status, a.Orders[30].Purchases, a.Orders[42].PurchaseValue = "REFUNDED", 2, 999
		a.Orders[50].Cancelled, a.Orders[60].Test = true, true
	})
	l.ok("orders")
	l.ok("tracked-ga4")
	api, res := l.compare()

	z, _ := time.LoadLocation(zoneName)
	var shop, ga bytes.Buffer
	sw, gw := csv.NewWriter(&shop), csv.NewWriter(&ga)
	sw.Write([]string{"Name", "Financial Status", "Currency", "Subtotal", "Total", "Created at", "Cancelled at", "Id", "Source", "Payment Method"})
	gw.Write([]string{"Transaction ID", "Date + hour + minute", "Ecommerce purchases", "Gross purchase revenue"})
	money := func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }
	for i, o := range l.api.Orders {
		if !o.Created.Before(day("2026-12-20")) {
			continue
		}
		cancelled, pay := "", "Shopify Payments"
		if o.Cancelled {
			cancelled = o.Updated.In(z).Format("2006-01-02 15:04:05 -0700")
		}
		if o.Test {
			pay = "Bogus Gateway"
		}
		sw.Write([]string{fmt.Sprint("#", 1000+i), strings.ToLower(o.Status), "USD", money(o.Goods), money(o.Total), o.Created.In(z).Format("2006-01-02 15:04:05 -0700"), cancelled, strconv.Itoa(o.ID), "web", pay})
		if o.Purchases > 0 {
			v := o.Goods
			if o.PurchaseValue > 0 {
				v = o.PurchaseValue
			}
			gw.Write([]string{strconv.Itoa(o.ID), o.Created.Add(20 * time.Second).In(z).Format("200601021504"), strconv.Itoa(o.Purchases), money(v * float64(o.Purchases))})
		}
	}
	sw.Flush()
	gw.Flush()
	orders, err := recon.ReadOrders(&shop, recon.Reading{Zone: z})
	if err != nil {
		t.Fatal(err)
	}
	hits, err := recon.ReadPurchases(&ga, "ga4", recon.Reading{Zone: z})
	if err != nil {
		t.Fatal(err)
	}
	hits.MadeAt, hits.Delay = l.now, recon.ReportDelay
	fres := recon.Reconcile(orders, map[string]*recon.Purchases{"ga4": hits}, []string{"ga4"}, recon.DefaultOptions())
	file := fres.Destinations[0]
	sum := func(d recon.Destination, r recon.Result) string {
		s := fmt.Sprintln(r.InFile, r.Excluded, r.Value, d.Orders, d.Missing, d.MissingValue, d.Duplicated, d.Mismatched, d.ValueGap, d.Pending, d.Orphans, d.NoID, d.NotCompared, d.Undecided)
		for _, g := range d.Groups {
			s += fmt.Sprintln(g.Key, g.Class, g.Count, g.Value)
		}
		return s
	}
	if a, b := sum(api, res), sum(file, fres); a != b || api.Duplicated != 1 || api.Mismatched != 1 {
		t.Fatalf("interfaces:\n%s\nfiles:\n%s", a, b)
	}
}

// A load that breaks off keeps every whole day, nothing of the broken one, and goes on from there.
func TestBreaksBetweenPages(t *testing.T) {
	l := newLab(t, 20, 300, 10) // two pages a day
	l.api.Set(func(a *fakeapi.API) {
		a.Shopify = func(n int, _ string, w http.ResponseWriter) bool {
			if n >= 9 { // the check and one order count, then the second page of the fourth day
				w.WriteHeader(502)
				return true
			}
			return false
		}
	})
	c := l.load("orders")
	if c.State != pull.Down || c.Fails != 1 || c.DoneAt != nil || c.NextAt.Sub(l.now) != 15*time.Minute || !strings.Contains(c.Message, "502") {
		t.Fatalf("%s %q fails %d next %v", c.State, c.Message, c.Fails, c.NextAt)
	}
	got := l.days("orders")
	if len(got) != 3 || got[0] != "2026-12-17" {
		t.Fatalf("days %v", got)
	}
	o, err := pull.Orders(t.Context(), l.st, l.conn("orders"))
	if err != nil || len(o.List) != 900 {
		t.Fatalf("%d orders, %v", len(o.List), err)
	}
	// It stays down: the pauses grow, and never beyond the usual one.
	for range 8 {
		c = l.load("orders")
	}
	if c.Fails != 9 || c.NextAt.Sub(l.now) != pull.Every {
		t.Fatalf("fails %d, next in %v", c.Fails, c.NextAt.Sub(l.now))
	}
	l.api.Set(func(a *fakeapi.API) { a.Shopify, a.ShopRequests = nil, nil })
	l.ok("orders")
	if o, err = pull.Orders(t.Context(), l.st, l.conn("orders")); err != nil || len(o.List) != 20*300 {
		t.Fatalf("%d orders, %v", len(o.List), err)
	}
	for _, r := range l.api.ShopRequests {
		if strings.Contains(r, "created_at:>='2026-12-19") && strings.Contains(r, "CREATED_AT") {
			t.Error("a day that was there was loaded again")
		}
	}
}

func TestLimits(t *testing.T) {
	l := newLab(t, 10, 300, 10)
	hits := 0
	l.api.Set(func(a *fakeapi.API) {
		a.Shopify = func(n int, _ string, w http.ResponseWriter) bool {
			if n%3 == 0 { // every third is too early
				hits++
				fakeapi.GraphQL(w, "THROTTLED", "Throttled", 376, 76, 100)
				return true
			}
			return false
		}
	})
	l.ok("orders")
	if hits < 5 || len(l.slept) != hits || l.slept[0] != 3*time.Second {
		t.Fatalf("%d times too early, waited %v", hits, l.slept)
	}
	if o, _ := pull.Orders(t.Context(), l.st, l.conn("orders")); len(o.List) != 3000 {
		t.Fatalf("%d orders", len(o.List))
	}
	// Without end it stops, and comes back later.
	l.now, l.slept = l.now.AddDate(0, 0, 1), nil
	l.api.Set(func(a *fakeapi.API) {
		a.Shopify = func(_ int, _ string, w http.ResponseWriter) bool {
			w.Header().Set("Retry-After", "4")
			w.WriteHeader(429)
			return true
		}
	})
	if c := l.load("orders"); c.State != pull.Busy || c.NextAt.Sub(l.now) != 15*time.Minute || len(l.slept) != 8 || l.slept[0] != 4*time.Second {
		t.Fatalf("%s, next %v, waited %v", c.State, c.NextAt, l.slept)
	}

	// The quota of GA4 comes back in an hour: no request is wasted before.
	l.api.Set(func(a *fakeapi.API) {
		a.GA4 = func(n int, _ string, w http.ResponseWriter) bool {
			if n > 5 {
				fakeapi.Google(w, 429, "RESOURCE_EXHAUSTED", "Exhausted property tokens per hour.")
				return true
			}
			return false
		}
	})
	if c := l.load("tracked-ga4"); c.State != pull.Busy || c.NextAt.Sub(l.now) != time.Hour || len(l.api.GA4Requests) != 6 || len(l.days("tracked-ga4")) != 4 {
		t.Fatalf("%s, next %v, %d requests, %d days", c.State, c.NextAt, len(l.api.GA4Requests), len(l.days("tracked-ga4")))
	}

	// Too much for one page: smaller ones.
	l = newLab(t, 3, 300, 10)
	l.api.Set(func(a *fakeapi.API) {
		a.Shopify = func(_ int, body string, w http.ResponseWriter) bool {
			if strings.Contains(body, `"first":250`) || strings.Contains(body, `"first":125`) {
				fakeapi.GraphQL(w, "MAX_COST_EXCEEDED", "Query cost is 1200, which exceeds the single query max cost limit (1000).", 1200, 2000, 100)
				return true
			}
			return false
		}
	})
	l.ok("orders")
	if o, _ := pull.Orders(t.Context(), l.st, l.conn("orders")); len(o.List) != 900 {
		t.Fatalf("%d orders in smaller pages", len(o.List))
	}
}

// Access is taken away: nothing is tried until somebody acts, what is there stays, and no order is called missing.
func TestAccessTakenAway(t *testing.T) {
	l := newLab(t, 30, 10, 0)
	l.ok("orders")
	l.ok("tracked-ga4")
	l.now = l.now.AddDate(0, 0, 10)
	l.api.Set(func(a *fakeapi.API) {
		for i := range 100 { // ten more days
			at := l.now.AddDate(0, 0, -10+i/10).Add(time.Duration(i%10) * 20 * time.Minute)
			a.Orders = append(a.Orders, fakeapi.Order{ID: 5900000000000 + i*37, Created: at, Updated: at, Goods: 30, Total: 35, Status: "PAID", Source: "web", Purchases: 1})
		}
		a.GA4 = func(_ int, _ string, w http.ResponseWriter) bool {
			fakeapi.Google(w, 403, "PERMISSION_DENIED", "User does not have sufficient permissions for this property.")
			return true
		}
	})
	l.ok("orders")
	c := l.load("tracked-ga4")
	if c.State != pull.NoAccess || c.NextAt != nil || !strings.Contains(c.Message, "Viewer") || c.DoneAt == nil {
		t.Fatalf("%s %q next %v done %v", c.State, c.Message, c.NextAt, c.DoneAt)
	}
	if due, _ := l.st.DueConnections(t.Context(), l.now.AddDate(1, 0, 0)); len(due) != 1 || due[0].Slot != "orders" {
		t.Fatalf("due: %d", len(due))
	}
	d, res := l.compare()
	if d.Missing != 0 || d.NotCompared != 104 { // and the four of the day it was loaded
		t.Fatalf("missing %d, not compared %d", d.Missing, d.NotCompared)
	}
	for _, f := range res.Findings {
		if f.Kind == "missing" || f.Severity != "warning" {
			t.Errorf("alarm while waiting: %+v", f)
		}
	}
	f, err := pull.State(t.Context(), l.st, c, l.now)
	if err != nil || f.Last != "2026-12-19" || len(f.Missing) != 10 || f.Late == "" {
		t.Fatalf("%+v %v", f, err)
	}
	// Given back, and asked for by hand.
	l.api.Set(func(a *fakeapi.API) { a.GA4 = nil })
	if err := l.st.AskConnectionAt(t.Context(), l.id, "tracked-ga4", l.now); err != nil {
		t.Fatal(err)
	}
	// Use the injected clock on either side of the millisecond boundary.
	for _, delta := range []time.Duration{-time.Millisecond, 0, time.Millisecond} {
		due, err := l.st.DueConnections(t.Context(), l.now.Add(delta))
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, item := range due {
			if item.Slot == "tracked-ga4" {
				found = true
			}
		}
		if found != (delta >= 0) {
			t.Fatalf("requested connection at %v: due=%v", delta, found)
		}
	}
	// As long as a file is compared instead, nothing is loaded.
	if _, err := l.run.RunDue(t.Context()); err != nil {
		t.Fatal(err)
	}
	if c := l.conn("tracked-ga4"); c.NextAt != nil || c.State != pull.NoAccess {
		t.Fatalf("loaded without use: %+v", c.NextAt)
	}
	if err := l.st.SaveReconConfig(t.Context(), &store.ReconConfig{ProjectID: l.id, WindowDays: 63, Sources: []store.ReconSource{{Role: "tracked", Name: "ga4", Live: true}}}); err != nil {
		t.Fatal(err)
	}
	if err := l.st.AskConnectionAt(t.Context(), l.id, "tracked-ga4", l.now); err != nil {
		t.Fatal(err)
	}
	if worked, err := l.run.RunDue(t.Context()); !worked || err != nil {
		t.Fatal(worked, err)
	}
	if d, _ = l.compare(); d.Missing != 0 || d.NotCompared != 0 || d.Pending != 19 {
		t.Fatalf("missing %d, not compared %d, pending %d", d.Missing, d.NotCompared, d.Pending)
	}

	// The app is removed from the shop: its token ends, and there is no new one.
	l.api.SignOut()
	l.api.Set(func(a *fakeapi.API) { a.ClientSecret = "changed" })
	if c := l.load("orders"); c.State != pull.Refused || c.NextAt != nil {
		t.Fatalf("%s %q", c.State, c.Message)
	}
	if n := len(l.days("orders")); n != 69 {
		t.Fatalf("%d days are left", n)
	}
}

// Ten days in the middle cannot be loaded, and on two others GA4 answers that there was nothing.
func TestTenDaysInTheMiddle(t *testing.T) {
	l := newLab(t, 40, 10, 0)
	first, last := "2026-11-25", "2026-12-04"
	in := func(d string) bool { return d >= first && d <= last }
	z, _ := time.LoadLocation(zoneName)
	l.api.Set(func(a *fakeapi.API) {
		for i := range a.Orders {
			if d := a.Orders[i].Created.In(z).Format(time.DateOnly); d == "2026-12-08" || d == "2026-12-09" {
				a.Orders[i].Purchases = 0
			}
		}
		a.GA4 = func(_ int, body string, w http.ResponseWriter) bool {
			_, d, _ := strings.Cut(body, `"startDate":"`)
			if !in(d[:10]) {
				return false
			}
			io.WriteString(w, `{"rowCount":3,"metadata":{"timeZone":"America/New_York","currencyCode":"USD","dataLossFromOtherRow":true}}`)
			return true
		}
	})
	l.ok("orders")
	c := l.load("tracked-ga4")
	if c.State != pull.Unusable || !strings.HasPrefix(c.Message, "10 of 63 days") || c.NextAt.Sub(l.now) != pull.Every || len(l.days("tracked-ga4")) != 53 {
		t.Fatalf("%s %q, %d days", c.State, c.Message, len(l.days("tracked-ga4")))
	}
	d, res := l.compare()
	if d.Missing != 20 || d.NotCompared != 100 || d.Orphans != 0 {
		t.Fatalf("missing %d, not compared %d, unknown %d", d.Missing, d.NotCompared, d.Orphans)
	}
	i := slices.IndexFunc(d.Groups, func(g recon.Group) bool { return g.Key == "period" })
	if i < 0 || d.Groups[i].Count != 100 || !strings.Contains(d.Groups[i].Items[0].Why, "(other)") {
		t.Fatalf("%+v", d.Groups)
	}
	if !slices.ContainsFunc(res.Findings, func(f recon.Finding) bool {
		return f.Kind == "not_compared" && strings.Contains(f.Text, "between "+first+" and "+last)
	}) {
		t.Errorf("%+v", res.Findings)
	}
	f, err := pull.State(t.Context(), l.st, c, l.now)
	if err != nil || len(f.Missing) != 10 || f.Missing[0] != first || f.Missing[9] != last || f.Late != "" {
		t.Fatalf("%+v %v", f, err)
	}
	for _, date := range f.Missing {
		if _, ok := f.Calendar[date]; ok {
			t.Fatalf("unloaded date %s in preview", date)
		}
	}
	if empty, ok := f.Calendar["2026-12-08"]; !ok || !empty.Final || empty.Count != 0 || empty.Incomplete || empty.Retry {
		t.Fatalf("expected settled empty day: %+v", empty)
	}
	if f.Calendar["2026-12-19"].Final {
		t.Fatal("GA4 day still changing")
	}
	// Later they do come, and only they and the last days are asked for.
	l.api.Set(func(a *fakeapi.API) { a.GA4, a.GA4Requests = nil, nil })
	l.ok("tracked-ga4")
	if d, _ = l.compare(); d.Missing != 20 || d.NotCompared != 0 || len(l.api.GA4Requests) != 1+10+3 {
		t.Fatalf("missing %d, not compared %d, %d requests", d.Missing, d.NotCompared, len(l.api.GA4Requests))
	}

	f, err = pull.State(t.Context(), l.st, l.conn("tracked-ga4"), l.now)
	if err != nil || len(f.Calendar) != 63 || !f.Calendar[first].Final || !f.Calendar[last].Final {
		t.Fatalf("calendar after backfill: %d days, %v", len(f.Calendar), err)
	}

	// The same hole in the orders: purchases of those days are not called unknown.
	if err := l.st.DropConnection(t.Context(), l.id, "orders", false); err != nil {
		t.Fatal(err)
	}
	secret, _ := json.Marshal(pull.ShopifySecret{ID: l.api.ClientID, Secret: l.api.ClientSecret})
	l.connect("orders", store.KindShopify, fakeapi.Shop, secret)
	l.api.Set(func(a *fakeapi.API) {
		a.Shopify = func(_ int, body string, w http.ResponseWriter) bool {
			_, d, _ := strings.Cut(body, `created_at:\u003e='`)
			if !strings.Contains(body, "CREATED_AT") || len(d) < 10 || !in(d[:10]) {
				return false
			}
			fakeapi.GraphQL(w, "SOMETHING_NEW", "No idea", 1, 2000, 100)
			return true
		}
	})
	if c = l.load("orders"); c.State != pull.Unusable {
		t.Fatal(c.State, c.Message)
	}
	if d, _ = l.compare(); d.Orphans != 0 || d.OutsideHits != 100 || d.Missing != 20 {
		t.Fatalf("unknown %d, from other days %d, missing %d", d.Orphans, d.OutsideHits, d.Missing)
	}
}

func TestChangedOrders(t *testing.T) {
	l := newLab(t, 30, 10, 0)
	l.ok("orders")
	l.ok("tracked-ga4")
	l.now = l.now.Add(6 * time.Hour)
	l.api.Set(func(a *fakeapi.API) {
		for _, i := range []int{42, 105} { // cancelled now, placed weeks ago
			a.Orders[i].Cancelled, a.Orders[i].Updated = true, l.now.Add(-time.Hour)
		}
		a.ShopRequests = nil
		a.Shopify = func(n int, _ string, w http.ResponseWriter) bool {
			if n == 3 || n > 3 { // the list of changes arrives, then it breaks off
				w.WriteHeader(500)
				return true
			}
			return false
		}
	})
	if c := l.load("orders"); c.State != pull.Down {
		t.Fatal(c.State)
	}
	if o, err := pull.Orders(t.Context(), l.st, l.conn("orders")); err != nil || len(o.List) != 300 || o.List[42].Cancelled {
		t.Fatalf("the earlier answer is gone: %d %v", len(o.List), err)
	}
	// The next load knows which days are still open, although Shopify no longer lists them.
	l.now = l.now.Add(24 * time.Hour)
	l.api.Set(func(a *fakeapi.API) { a.Shopify, a.ShopRequests = nil, nil })
	l.ok("orders")
	if n := len(l.api.ShopRequests); n != 2+2+1 { // the check, the changes, two changed days and yesterday
		t.Errorf("%d requests", n)
	}
	o, err := pull.Orders(t.Context(), l.st, l.conn("orders"))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, x := range o.List {
		if x.Cancelled {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("%d cancelled", n)
	}
	if d, res := l.compare(); d.Missing != 0 || res.Excluded != 2 {
		t.Fatalf("missing %d, excluded %d", d.Missing, res.Excluded)
	}
}

// A poor answer does not replace a good one, unless the source insists.
func TestGoodDataStays(t *testing.T) {
	for name, answer := range map[string]string{
		"empty":    `{"metadata":{"timeZone":"America/New_York","currencyCode":"USD"}}`,
		"withheld": `{"metadata":{"timeZone":"America/New_York","currencyCode":"USD","subjectToThresholding":true}}`,
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, 30, 10, 0)
			l.ok("orders")
			l.ok("tracked-ga4")
			l.now = l.now.Add(12 * time.Hour)
			l.api.Set(func(a *fakeapi.API) {
				a.GA4 = func(_ int, body string, w http.ResponseWriter) bool {
					if strings.Contains(body, "2026-12-18") {
						io.WriteString(w, answer)
						return true
					}
					return false
				}
			})
			c := l.load("tracked-ga4")
			if c.State != pull.Unusable || !strings.Contains(c.Message, "2026-12-18") && !strings.Contains(c.Message, "kept") {
				t.Fatalf("%s %q", c.State, c.Message)
			}
			if d, _ := l.compare(); d.Missing != 0 || d.Hits != 300 {
				t.Fatalf("missing %d, %d purchases", d.Missing, d.Hits)
			}
			l.now = l.now.AddDate(0, 0, 8)
			if c := l.load("tracked-ga4"); c.State != store.SourceOK {
				t.Fatalf("after a week: %s %q", c.State, c.Message)
			}
		})
	}
}

func TestSessionsAndZones(t *testing.T) {
	l := newLab(t, 20, 5, 0)
	l.api.Set(func(a *fakeapi.API) {
		a.GA4 = func(n int, _ string, w http.ResponseWriter) bool {
			if n == 7 { // the session ends in the middle
				fakeapi.Google(w, 401, "UNAUTHENTICATED", "expired")
				return true
			}
			return false
		}
	})
	l.ok("orders")
	l.ok("tracked-ga4")
	before, _ := l.compare()
	// The shop moves to another time zone: its days begin at another hour, so all are loaded anew.
	l.api.Set(func(a *fakeapi.API) { a.Zone = "Asia/Ho_Chi_Minh" })
	l.ok("orders")
	o, err := pull.Orders(t.Context(), l.st, l.conn("orders"))
	if err != nil || o.List[0].Created.Location().String() != "Asia/Ho_Chi_Minh" {
		t.Fatalf("%v %v", o.List[0].Created, err)
	}
	if d, _ := l.compare(); d.Missing != 0 || before.Missing != 0 || d.Orphans != 0 {
		t.Fatalf("missing %d, unknown %d", d.Missing, d.Orphans)
	}
}

func TestDisconnectedWhileLoading(t *testing.T) {
	l := newLab(t, 20, 5, 0)
	c := l.conn("orders")
	l.api.Shopify = func(n int, _ string, w http.ResponseWriter) bool {
		if n == 6 {
			if err := l.st.DropConnection(context.Background(), l.id, "orders", false); err != nil {
				t.Error(err)
			}
		}
		return false
	}
	if err := l.run.Load(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	if all, _ := l.st.SourceDays(t.Context(), c.ID, true); len(all) != 0 {
		t.Fatalf("%d days of a connection that is gone", len(all))
	}
	// The server stops while it loads: the next start goes on at once.
	c = l.conn("tracked-ga4")
	ctx, stop := context.WithCancel(t.Context())
	l.api.GA4 = func(n int, _ string, w http.ResponseWriter) bool {
		if n == 5 {
			stop()
		}
		return false
	}
	if err := l.run.Load(ctx, c); err == nil {
		t.Fatal("a stopped load ended well")
	}
	if due, _ := l.st.DueConnections(t.Context(), l.now); len(due) != 0 {
		t.Fatal("a running load is due")
	}
	if err := l.st.RecoverLoads(t.Context()); err != nil {
		t.Fatal(err)
	}
	l.api.GA4 = nil
	due, _ := l.st.DueConnections(t.Context(), time.Now())
	if len(due) != 1 || len(l.days("tracked-ga4")) == 0 {
		t.Fatalf("%d due", len(due))
	}
	l.ok("tracked-ga4")
}

// Keys and people are nowhere to be found: not in the database, not in the log, not in a message.
func TestNothingLeaks(t *testing.T) {
	l := newLab(t, 5, 5, 0)
	l.api.Set(func(a *fakeapi.API) {
		a.GA4 = func(n int, body string, w http.ResponseWriter) bool {
			if strings.Contains(body, `"startDate":"2026-12-18"`) { // a shop that sends the address of the buyer as the number
				io.WriteString(w, `{"dimensionHeaders":[{"name":"transactionId"},{"name":"dateHourMinute"}],"metricHeaders":[{"name":"ecommercePurchases"},{"name":"grossPurchaseRevenue"}],
				"rows":[{"dimensionValues":[{"value":"ann.buyer@mail.test"},{"value":"202612181000"}],"metricValues":[{"value":"1"},{"value":"5"}]}],"rowCount":1,"metadata":{"currencyCode":"USD","timeZone":"America/New_York"}}`)
				return true
			}
			return false
		}
	})
	l.ok("orders")
	l.ok("tracked-ga4")
	p, err := pull.Purchases(t.Context(), l.st, l.conn("tracked-ga4"))
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range p.List {
		if strings.Contains(h.RawTxnID, "ann") {
			t.Error("the address of a buyer is stored")
		}
	}
	for _, r := range append(l.api.ShopRequests, l.api.GA4Requests...) {
		for _, w := range []string{"customer", "email", "Address", "phone", "displayName"} {
			if strings.Contains(r, w) {
				t.Errorf("a request asks for %s", w)
			}
		}
	}
	l.api.Set(func(a *fakeapi.API) { a.ClientSecret = "new" })
	l.load("orders")
	l.st.Close()
	db, err := os.ReadFile(l.db)
	if err != nil {
		t.Fatal(err)
	}
	wal, _ := os.ReadFile(l.db + "-wal")
	for name, b := range map[string][]byte{"database": append(db, wal...), "log": l.log.Bytes()} {
		for _, w := range []string{"fake-" + "secret", "PRIVATE KEY", "ann.buyer", "shop-token-", "google-token-"} {
			if bytes.Contains(b, []byte(w)) {
				t.Errorf("the %s holds %q", name, w)
			}
		}
	}
}

func TestWhatPeopleType(t *testing.T) {
	for in, want := range map[string]string{
		"https://Example-Shop.myshopify.com/": "example-shop.myshopify.com", "example-shop": "example-shop.myshopify.com",
		"https://admin.shopify.com/store/example-shop/orders": "example-shop.myshopify.com",
		"example.com": "", "127.0.0.1:80": "", "evil.test/x.myshopify.com": "", "a@b.myshopify.com": "", "": "", "x.myshopify.com.evil.test": "",
	} {
		if got, err := pull.ShopAddress(in); got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for in, want := range map[string]string{"properties/123456789": "123456789", " 123456789 ": "123456789", "G-ABC1234567": "", "12/34567": "", "": ""} {
		if got, err := pull.PropertyNumber(in); got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, in := range []string{"", "{}", `{"type":"authorized_user","client_email":"a","private_key":"b"}`, `{"type":"service_account","client_email":"a","private_key":"b"}`} {
		if _, err := pull.ReadGoogleKey([]byte(in)); err == nil {
			t.Errorf("%q is taken for a key", in)
		}
	}
}

func TestAbout(t *testing.T) {
	l := newLab(t, 20, 5, 0)
	dial := func(slot string, secret any) (pull.About, error) {
		b, _ := json.Marshal(secret)
		kind, account := store.KindShopify, fakeapi.Shop
		if slot == "tracked-ga4" {
			kind, account = store.KindGA4, fakeapi.Property
		}
		src, err := l.dialer.Dial(kind, account, b)
		if err != nil {
			t.Fatal(err)
		}
		a, err := src.About(t.Context())
		if err == nil {
			err = src.Try(t.Context())
		}
		return a, err
	}
	key := pull.ShopifySecret{ID: l.api.ClientID, Secret: l.api.ClientSecret}
	l.api.Set(func(a *fakeapi.API) {
		a.Scopes = "read_orders,write_products,read_all_orders"
		a.Now = time.Now
		a.Orders = nil
		a.Fill(20, 5, 0)
	})
	a, err := dial("orders", key)
	if err != nil || a.Name != "Example Shop" || a.Zone != zoneName || a.Currency != "USD" || a.Reach != 0 || !slices.Equal(a.Extra, []string{"write_products"}) || a.Recent < 30 {
		t.Fatalf("%+v %v", a, err)
	}
	for _, c := range []struct {
		change func(a *fakeapi.API)
		want   string
	}{
		{func(a *fakeapi.API) { a.Scopes = "read_products" }, "read_orders"},
		{func(a *fakeapi.API) {
			a.Scopes = "read_orders"
			a.Shopify = func(_ int, body string, w http.ResponseWriter) bool {
				if strings.Contains(body, "CREATED_AT") {
					fakeapi.GraphQL(w, "ACCESS_DENIED", "This app is not approved to access the Order object.", 1, 2000, 100)
					return true
				}
				return false
			}
		}, "protected customer data"},
		{func(a *fakeapi.API) { a.Shopify = nil; a.ClientSecret = "x" }, "does not accept"},
		{func(a *fakeapi.API) { a.ClientID = "x" }, "no app with this client ID"},
	} {
		l.api.Set(c.change)
		if _, err := dial("orders", key); err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), key.Secret) {
			t.Errorf("%v, want %q", err, c.want)
		}
	}
	k, _ := pull.ReadGoogleKey(l.api.KeyFile)
	if a, err := dial("tracked-ga4", k); err != nil || a.Zone != zoneName || a.Recent < 30 {
		t.Fatalf("%+v %v", a, err)
	}
	other, _ := pull.ReadGoogleKey(fakeapi.New("UTC").KeyFile)
	if _, err := dial("tracked-ga4", other); err == nil || !strings.Contains(err.Error(), "does not accept this key") {
		t.Errorf("the key of somebody else: %v", err)
	}
	l.api.Set(func(a *fakeapi.API) { a.Property = "999999" })
	if _, err := dial("tracked-ga4", k); err == nil || !strings.Contains(err.Error(), "Viewer") {
		t.Errorf("another property: %v", err)
	}
}

// A property keeps two months unless somebody changed that. The days before are not missing: there is nothing to wait for.
// Found with the first real property.
func TestPropertyForgets(t *testing.T) {
	l := newLab(t, 40, 5, 9)
	c := l.conn("tracked-ga4")
	from := l.now.AddDate(0, 0, -63).Format(time.DateOnly)
	if err := l.st.NoteDay(t.Context(), c.ID, store.SourceDay{Day: from, Note: "The report was cut off."}); err != nil { // by an earlier version
		t.Fatal(err)
	}
	l.api.Set(func(a *fakeapi.API) { a.Retention = 60 })
	l.ok("tracked-ga4")
	if c = l.conn("tracked-ga4"); c.Reach != 60 || len(l.days("tracked-ga4")) != 60 {
		t.Fatalf("reaches %d days, %d are here", c.Reach, len(l.days("tracked-ga4")))
	}
	all, err := l.st.SourceDays(t.Context(), c.ID, false)
	if err != nil || len(all) != 60 {
		t.Fatalf("%d days noted, %v", len(all), err)
	}
	// Every load asks for one day more, in case somebody chose to keep longer.
	l.api.Set(func(a *fakeapi.API) { a.GA4Requests = nil })
	l.ok("tracked-ga4")
	if n := len(l.api.GA4Requests); n != 1+3+1 {
		t.Errorf("%d requests", n)
	}
	l.now = l.now.AddDate(0, 0, 1) // what was loaded stays, although it is not there any more
	l.ok("tracked-ga4")
	if n := len(l.days("tracked-ga4")); n != 61 {
		t.Errorf("%d days a day later", n)
	}
	l.api.Set(func(a *fakeapi.API) { a.Retention = 0 })
	l.ok("tracked-ga4")
	if c = l.conn("tracked-ga4"); c.Reach != 0 || len(l.days("tracked-ga4")) != 63 {
		t.Errorf("now it keeps all: reaches %d, %d days", c.Reach, len(l.days("tracked-ga4")))
	}
	// Two months are the least a property can keep. If it lacks later days, the answer is wrong and is told.
	l.api.Set(func(a *fakeapi.API) { a.Retention = 1 })
	l.now = l.now.AddDate(0, 0, 5)
	if c = l.load("tracked-ga4"); c.State != pull.Unusable || !strings.Contains(c.Message, "two months") {
		t.Errorf("%s: %s", c.State, c.Message)
	}
}
