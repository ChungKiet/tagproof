package pull

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"slices"
	"time"

	"tagproof/server/internal/recon"
	"tagproof/server/internal/store"
	"tagproof/server/internal/vault"
)

// Span is a day of a source: from its first moment up to the first of the next day.
type Span struct{ From, To time.Time }

func (d Span) Name() string { return d.From.Format(time.DateOnly) }

// Day is one day as a source answered it, whole.
type Day struct {
	Pages      [][]byte
	Count      int
	Incomplete string // why rows may be missing although the source answered
}

// About is what a source says about itself, to see that it is the right one.
type About struct {
	Name, Zone, Currency string
	Reach                int      // days back it may read; 0: all
	Extra                []string // rights that are not needed
	Recent               int      // orders or purchases of the last 7 days
}

type Source interface {
	About(ctx context.Context) (About, error)
	// Try reads what a load reads, but only a little of it.
	Try(ctx context.Context) error
	Day(ctx context.Context, d Span) (Day, error)
	// Changed lists the days of orders from the time from on that were changed after since.
	Changed(ctx context.Context, since, from time.Time) ([]string, error)
}

// Dialer makes the sources. The addresses are for tests; empty ones are those of Shopify and Google.
type Dialer struct {
	Shopify, Google string
	Sleep           func(context.Context, time.Duration) error
	// GoogleApp and Installed are there if whoever runs the server registered an app.
	GoogleApp *GoogleApp
	Installed Installed
}

func (d Dialer) Dial(kind, account string, secret []byte) (Source, error) {
	switch kind {
	case store.KindShopify:
		c := &shopify{web: newWeb(d.Sleep), shop: account, base: cmp.Or(d.Shopify, "https://"+account), page: 250, installed: d.Installed}
		return c, json.Unmarshal(secret, &c.key)
	case store.KindGA4:
		c := &ga4{web: newWeb(d.Sleep), property: account, tokenURL: googleToken, base: googleData, rows: 100_000, app: d.GoogleApp}
		if d.Google != "" {
			c.tokenURL, c.base = d.Google+"/token", d.Google
		}
		return c, json.Unmarshal(secret, &c.key)
	}
	return nil, fmt.Errorf("no source %q", kind)
}

func sorted(set map[string]bool) []string { return slices.Sorted(maps.Keys(set)) }

// readDay checks that an answer is whole and can be read, before it is stored.
func readDay(read func([][]byte) (int, string, error), pages [][]byte) (Day, error) {
	d := Day{Pages: pages}
	for i := range pages {
		pages[i] = clean(pages[i])
	}
	var err error
	var old *recon.TooOld
	if d.Count, d.Incomplete, err = read(pages); errors.As(err, &old) {
		return Day{}, fault(Gone, "Google Analytics does not have all of that day any more (%s).", said(old.Reason))
	} else if err != nil {
		return Day{}, fault(Unusable, "The answer cannot be used: %s.", said(err.Error()))
	}
	return d, nil
}

func pack(pages [][]byte) ([]byte, error) {
	raw := make([]json.RawMessage, len(pages))
	for i, p := range pages {
		raw[i] = p
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	if _, err := z.Write(b); err != nil {
		return nil, err
	}
	err = z.Close()
	return out.Bytes(), err
}

func unpack(b []byte) (pages [][]byte, err error) {
	z, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if b, err = io.ReadAll(z); err != nil {
		return nil, err
	}
	var raw []json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	for _, p := range raw {
		pages = append(pages, p)
	}
	return pages, nil
}

const (
	// Every is how often a source is loaded. It has nothing to do with when the site is scanned.
	Every = 6 * time.Hour
	// Settles is how long GA4 may go on changing a day that is over: up to two days of processing, and hits that
	// arrive late, up to three. Until then the day is loaded again each time.
	Settles = 72 * time.Hour
	// Working is how long GA4 may take for a purchase. See recon.ReportDelay.
	Working = 48 * time.Hour
	// overlap covers clocks that differ, and orders saved while the list of changes was read.
	overlap = 10 * time.Minute
	// closing is how long after midnight a day is asked for.
	closing = 10 * time.Minute
	// longest is the most days that are loaded.
	longest = 400
	// giveUp ends a load after so many days in a row that cannot be used.
	giveUp = 20
	// insists is how long a source has to repeat a worse answer until it is believed.
	insists = 7 * 24 * time.Hour
	// kept is how many days GA4 keeps at least, whatever its administrator chose (two months). If it says of a later day
	// that it is not kept, something else is wrong.
	kept = 50
)

type Runner struct {
	Store *store.Store
	Vault *vault.Vault
	Dial  func(kind, account string, secret []byte) (Source, error)
	Log   *slog.Logger
	Now   func() time.Time
	Poll  time.Duration
	// Keep is how long results are kept: older days are not loaded. 0: no limit.
	Keep time.Duration
}

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// Slot names a source of a project: orders, daily, tracked-ga4.
func Slot(s store.ReconSource) string {
	if s.Role == "tracked" {
		return "tracked-" + s.Name
	}
	return s.Role
}

// Owner binds a sealed key to its place.
func Owner(projectID int64, slot string) string { return fmt.Sprintf("%d/%s", projectID, slot) }

// days lists the days that are over, newest first.
func days(zone *time.Location, now time.Time, n int) (out []Span) {
	y, m, d := now.Add(-closing).In(zone).Date()
	for i := range n {
		out = append(out, Span{time.Date(y, m, d-i-1, 0, 0, 0, 0, zone), time.Date(y, m, d-i, 0, 0, 0, 0, zone)})
	}
	return out
}

func (r *Runner) window(ctx context.Context, c *store.Connection) (int, error) {
	n := 63
	cfg, err := r.Store.GetReconConfig(ctx, c.ProjectID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return 0, err
	}
	if err == nil {
		n = cfg.WindowDays
	}
	if n <= 0 || n > longest {
		n = longest
	}
	if c.Reach > 0 {
		n = min(n, c.Reach)
	}
	if k := int(r.Keep / (24 * time.Hour)); k > 0 {
		n = min(n, k)
	}
	return n, nil
}

// Load gets the days of a connection that are missing or not final. Each day is stored as soon as it is whole, so a
// load that ends early goes on from there, and doing it twice changes nothing.
func (r *Runner) Load(ctx context.Context, c *store.Connection) error {
	start := r.now()
	if mine, err := r.Store.BeginLoad(ctx, c.ID, start); err != nil || !mine {
		return err
	}
	began := time.Now()
	got, err := r.load(ctx, c, start)
	took := time.Since(began).Round(time.Millisecond)
	if ctx.Err() != nil {
		return ctx.Err() // the server stops: the next start goes on
	}
	end := r.now()
	c.TriedAt = &end
	next := func(d time.Duration) { t := end.Add(d); c.NextAt = &t }
	f, isFault := kindOf(err)
	if err != nil && !isFault {
		if now, e := r.Store.Connection(ctx, c.ProjectID, c.Slot, false); errors.Is(e, store.ErrNotFound) || e == nil && now.ID != c.ID {
			return nil // it was disconnected while it loaded
		}
	}
	switch {
	case err == nil:
		c.State, c.Message, c.Fails, c.DoneAt = store.SourceOK, "", 0, &end
		next(Every)
	case !isFault:
		c.State, c.Message, c.Fails = Unusable, "What was loaded could not be stored.", c.Fails+1
		next(Every)
	default:
		c.State, c.Message, c.Fails = f.Kind, f.Text, c.Fails+1
		switch {
		case NeedsPerson(f.Kind):
			c.NextAt = nil
		case f.Kind == Busy:
			next(max(f.After, 15*time.Minute))
		case f.Kind == Down:
			next(min(15*time.Minute<<min(c.Fails-1, 5), Every))
		default:
			next(Every)
		}
	}
	if e := r.Store.EndLoad(ctx, c); e != nil {
		return errors.Join(err, e)
	}
	if isFault {
		r.Log.Warn("source not loaded", "project", c.ProjectID, "source", c.Slot, "why", f.Kind, "days", got, "took", took)
		return nil
	}
	if err == nil {
		r.Log.Info("source loaded", "project", c.ProjectID, "source", c.Slot, "days", got, "took", took)
	}
	return err
}

// load says how many days it asked for and stored.
func (r *Runner) load(ctx context.Context, c *store.Connection, start time.Time) (stored int, _ error) {
	secret, err := r.Vault.Open(c.Secret, Owner(c.ProjectID, c.Slot))
	if err != nil {
		return stored, &Fault{Kind: Refused, Text: "The stored key cannot be read, because the key file of this server is another one. Connect again."}
	}
	src, err := r.Dial(c.Kind, c.Account, secret)
	if err != nil {
		return stored, err
	}
	about, err := src.About(ctx)
	if err != nil {
		return stored, err
	}
	zone, err := time.LoadLocation(about.Zone)
	if err != nil {
		return stored, fault(Unusable, "The time zone %s is not known.", said(about.Zone))
	}
	c.Currency, c.Reach, c.Extra = about.Currency, about.Reach, joined(about.Extra)
	if c.Via != store.ViaGoogle { // who signed in has seen its real name; the report has none
		c.Name = about.Name
	}
	if err := r.Store.SetSourceZone(ctx, c, about.Zone); err != nil {
		return stored, err
	}
	n, err := r.window(ctx, c)
	if err != nil {
		return stored, err
	}
	want := days(zone, start, n)
	if c.ChangesAt != nil {
		since := c.ChangesAt.Add(-overlap)
		changed, err := src.Changed(ctx, since, want[len(want)-1].From)
		if err != nil {
			return stored, err
		}
		if err := r.Store.ChangedDays(ctx, c.ID, changed, start); err != nil {
			return stored, err
		}
	} else if err := r.Store.ChangedDays(ctx, c.ID, nil, start); err != nil { // all days are loaded after this moment
		return stored, err
	}
	known, err := r.Store.SourceDays(ctx, c.ID, false)
	if err != nil {
		return stored, err
	}
	has := map[string]store.SourceDay{}
	for _, d := range known {
		has[d.Day] = d
	}
	forgotten, err := r.Store.ForgottenIn(ctx, c.ProjectID)
	if err != nil {
		return stored, err
	}
	var bad *Fault
	failed, row := 0, 0
	for i, d := range want {
		was, ok := has[d.Name()]
		if ok && was.LoadedAt != nil && !was.Stale && final(c.Kind, d, *was.LoadedAt) {
			continue
		}
		at := r.now()
		got, err := src.Day(ctx, d)
		if err == nil && len(forgotten) > 0 {
			n, e := without(c.Kind, got.Pages, r.Vault, forgotten)
			if e != nil {
				return stored, e
			}
			got.Count = max(0, got.Count-n)
		}
		if err == nil {
			err = worse(was, got, at)
		}
		f, isFault := kindOf(err)
		if isFault && f.Kind == Gone {
			if i >= kept { // the older ones are gone as well. What was loaded of them while they were there stays
				c.Reach = i
				if err := r.Store.EndOfSource(ctx, c, d.Name()); err != nil {
					return stored, err
				}
				r.Log.Info("the source goes back no further", "project", c.ProjectID, "source", c.Slot, "day", d.Name(), "said", f.Text)
				break
			}
			f = fault(Unusable, "%s It should keep the last two months.", f.Text)
		}
		if err != nil && (!isFault || f.Kind != Unusable) {
			return stored, err // the same would happen to the next day
		}
		if isFault {
			if err := r.Store.NoteDay(ctx, c.ID, store.SourceDay{Day: d.Name(), From: d.From, To: d.To, Note: f.Text}); err != nil {
				return stored, err
			}
			bad = f
			failed++
			if row++; row >= giveUp {
				return stored, fault(Unusable, "%d days in a row could not be used. The last one, %s: %s", row, d.Name(), f.Text)
			}
			continue
		}
		row = 0
		pages, err := pack(got.Pages)
		if err != nil {
			return stored, err
		}
		if err := r.Store.SaveDay(ctx, c.ID, store.SourceDay{Day: d.Name(), From: d.From, To: d.To, LoadedAt: &at, Count: got.Count, Incomplete: got.Incomplete, Pages: pages}); err != nil {
			return stored, err
		}
		stored++
	}
	if failed > 0 {
		return stored, fault(Unusable, "%d of %d days could not be used. One of them: %s", failed, len(want), bad.Text)
	}
	return stored, nil
}

// final says whether a day that was loaded then stays as it is, unless the shop says that an order changed.
func final(kind string, d Span, loaded time.Time) bool {
	return kind != store.KindGA4 || !loaded.Before(d.To.Add(Settles))
}

// worse refuses an answer that says less than what is there. A source that cannot answer well at the moment must not
// wipe out what it said before. If it says so for a week, it is no passing trouble.
func worse(was store.SourceDay, got Day, now time.Time) error {
	switch {
	case was.LoadedAt == nil, was.Note != "" && now.Sub(*was.LoadedAt) > insists:
	case was.Count >= 5 && got.Count == 0:
		return fault(Unusable, "The answer is empty now, but had %d before. The earlier one is kept.", was.Count)
	case was.Incomplete == "" && got.Incomplete != "" && got.Count <= was.Count:
		return fault(Unusable, "Rows are missing now: %s. The earlier answer is kept.", got.Incomplete)
	}
	return nil
}

func joined(list []string) string {
	b, _ := json.Marshal(list)
	if len(list) == 0 {
		return ""
	}
	return string(b)
}

// RunDue loads one connection whose time has come.
func (r *Runner) RunDue(ctx context.Context) (worked bool, err error) {
	due, err := r.Store.DueConnections(ctx, r.now())
	if err != nil || len(due) == 0 {
		return false, err
	}
	c := &due[0]
	cfg, err := r.Store.GetReconConfig(ctx, c.ProjectID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return false, err
	}
	if err != nil || !slices.ContainsFunc(cfg.Sources, func(s store.ReconSource) bool { return s.Live && Slot(s) == c.Slot }) {
		return true, r.Store.RestConnection(ctx, c.ID) // a file is compared instead
	}
	return true, r.Load(ctx, c)
}

func (r *Runner) Loop(ctx context.Context) {
	poll := cmp.Or(r.Poll, 3*time.Second)
	for ctx.Err() == nil {
		worked, err := r.RunDue(ctx)
		if err != nil && ctx.Err() == nil {
			r.Log.Error("loading a source", "err", err)
		}
		if worked && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(poll):
		}
	}
}
