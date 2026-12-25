// Package watch notices that something changed on a site, so that a scan starts right after it.
//
// It reads two things every shop shows in public: which version of each Google Tag Manager container is live,
// and which Shopify theme. Edits inside the same theme, and changes in other tools, are not visible there.
package watch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"tagproof/server/internal/reconsvc"
	"tagproof/server/internal/store"
)

const (
	every      = 15 * time.Minute // between two checks
	confirm    = 5 * time.Minute  // until a new value is looked at again
	afterError = time.Hour
	afterEmpty = 6 * time.Hour // nothing to watch on the page: it may get a container later

	maxBody       = 5 << 20
	maxContainers = 10
	themeKey      = "theme"
)

var (
	reContainer = regexp.MustCompile(`\bGTM-[A-Z0-9]{4,12}\b`)
	reTheme     = regexp.MustCompile(`Shopify\.theme\s*=\s*(\{[^{}]*\})`)
	reVersion   = regexp.MustCompile(`"resource":\s*\{\s*"version":\s*"([^"]{1,40})"`)
	reBaseURL   = regexp.MustCompile(`(?m)^base_url:[ \t]*["']?([^\s"'#]+)`)
)

// Site is the page that is watched: the project's address, else the one in its journeys.
func Site(p *store.Project) string {
	if p.BaseURL != "" {
		return p.BaseURL
	}
	if m := reBaseURL.FindStringSubmatch(p.Journeys); m != nil {
		return m[1]
	}
	return ""
}

// Watcher checks the projects that asked for it.
type Watcher struct {
	Store        *store.Store
	Log          *slog.Logger
	AllowPrivate bool // let sites on localhost and private networks be watched
	Now          func() time.Time

	client *http.Client
	gtm    string // address of gtm.js, replaced in tests
}

func (w *Watcher) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

func (w *Watcher) Loop(ctx context.Context) {
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		if err := w.RunOnce(ctx); err != nil && ctx.Err() == nil {
			w.Log.Error("watching for changes", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// RunOnce checks every project whose turn it is.
func (w *Watcher) RunOnce(ctx context.Context) error {
	due, err := w.Store.DueWatches(ctx, w.now())
	if err != nil {
		return err
	}
	for i := range due {
		if err := w.check(ctx, &due[i]); err != nil {
			return err
		}
	}
	return nil
}

func (w *Watcher) check(ctx context.Context, p *store.Project) error {
	st, err := w.Store.GetWatch(ctx, p.ID)
	if errors.Is(err, store.ErrNotFound) {
		st = &store.Watch{}
	} else if err != nil {
		return err
	}
	site := Site(p)
	if st.Site != site { // another site: what was live on the old one says nothing
		st = &store.Watch{Site: site}
	}
	seen, lookErr := w.look(ctx, site)
	if ctx.Err() != nil {
		return ctx.Err() // the server is stopping
	}
	now := w.now()
	st.CheckedAt = &now
	st.Message = ""
	switch {
	case lookErr != nil:
		st.Message = lookErr.Error()
		st.NextAt = now.Add(afterError)
		return w.Store.SaveWatch(ctx, p.ID, st)
	case len(seen) == 0 && len(st.Live) == 0:
		st.Message = "This page has no Google Tag Manager container and no Shopify theme, so there is nothing to watch."
		st.NextAt = now.Add(afterEmpty)
		return w.Store.SaveWatch(ctx, p.ID, st)
	}
	changes := step(st, seen)
	if len(changes) > 0 {
		ref := store.ClipRef(strings.Join(changes, ", "))
		sc, _, err := w.Store.Enqueue(ctx, p.ID, "deploy", ref)
		if err != nil {
			return err
		}
		st.LastChange, st.ChangedAt, st.ScanID = ref, &now, sc.ID
		w.Log.Info("change on a site", "project", p.Name, "change", ref, "scan", sc.ID)
	}
	st.NextAt = now.Add(every)
	if len(st.Pending) > 0 {
		st.NextAt = now.Add(confirm)
	}
	// Saved after the scan is queued: a stop in between repeats the change instead of losing it.
	return w.Store.SaveWatch(ctx, p.ID, st)
}

// step compares what is live now with what was known, and returns the changes that are certain. Google's servers
// switch to a new version one after another and answer with the old one in between, so a value counts once it was
// seen in two checks in a row. The first check only remembers.
func step(st *store.Watch, seen map[string]store.LiveItem) (changes []string) {
	if len(st.Live) == 0 {
		st.Live, st.Pending = seen, nil
		return nil
	}
	pending := map[string]store.LiveItem{}
	keys := slices.Sorted(maps.Keys(st.Live))
	for k := range seen {
		if _, known := st.Live[k]; !known {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	for _, k := range keys {
		was, now := st.Live[k], seen[k] // the zero item means: not on the page
		if now.ID == was.ID {
			if now.ID != "" {
				st.Live[k] = now // a theme may have been renamed
			}
			continue
		}
		if before, waiting := st.Pending[k]; !waiting || before.ID != now.ID {
			pending[k] = now
			continue
		}
		changes = append(changes, describe(k, was, now))
		if now.ID == "" {
			delete(st.Live, k)
		} else {
			st.Live[k] = now
		}
	}
	st.Pending = pending
	return changes
}

func describe(key string, was, now store.LiveItem) string {
	name := func(i store.LiveItem) string {
		if key == themeKey {
			return fmt.Sprintf("%q", i.Name)
		}
		return i.Name
	}
	what := key + " version "
	if key == themeKey {
		what = "Shopify theme "
	}
	switch {
	case now.ID == "" && key == themeKey:
		return "Shopify theme no longer on the page"
	case now.ID == "":
		return key + " no longer on the page"
	case was.ID == "":
		return what + name(now) + " (new)"
	}
	return what + name(now) + " (was " + name(was) + ")"
}

// look reads what is live on the site.
func (w *Watcher) look(ctx context.Context, site string) (map[string]store.LiveItem, error) {
	if site == "" {
		return nil, errors.New("The project has no site address: add it in the settings.")
	}
	body, code, err := w.get(ctx, site)
	if err != nil {
		return nil, w.explain("The site did not answer", err)
	}
	if code != http.StatusOK {
		return nil, fmt.Errorf("The site refused the check (HTTP %d). Scans are not affected.", code)
	}
	out := map[string]store.LiveItem{}
	if m := reTheme.FindSubmatch(body); m != nil {
		var t struct {
			ID   json.Number `json:"id"`
			Name string      `json:"name"`
		}
		if json.Unmarshal(m[1], &t) == nil && t.ID != "" {
			name := []rune(strings.Join(strings.Fields(t.Name), " "))
			out[themeKey] = store.LiveItem{ID: t.ID.String(), Name: string(name[:min(len(name), 60)])}
		}
	}
	var ids []string
	for _, m := range reContainer.FindAllString(string(body), -1) {
		if !slices.Contains(ids, m) && len(ids) < maxContainers {
			ids = append(ids, m)
		}
	}
	base := w.gtm
	if base == "" {
		base = "https://www.googletagmanager.com/gtm.js"
	}
	for _, id := range ids {
		js, code, err := w.get(ctx, base+"?id="+url.QueryEscape(id))
		if err != nil {
			return nil, w.explain("Google Tag Manager did not answer", err)
		}
		if code == http.StatusNotFound {
			continue // never published, or only a text that looks like an id
		}
		m := reVersion.FindSubmatch(js)
		if code != http.StatusOK || m == nil {
			return nil, fmt.Errorf("The version of %s could not be read (HTTP %d).", id, code)
		}
		out[id] = store.LiveItem{ID: string(m[1]), Name: string(m[1])}
	}
	return out, nil
}

func (w *Watcher) get(ctx context.Context, raw string) ([]byte, int, error) {
	if u, err := url.Parse(raw); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, 0, errors.New("the address is not http(s)")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; TagProof)")
	req.Header.Set("Accept", "text/html,*/*")
	req.Header.Set("Cache-Control", "no-cache")
	if w.client == nil {
		w.client = reconsvc.SafeClient(w.AllowPrivate, 30*time.Second)
	}
	resp, err := w.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	return body, resp.StatusCode, err
}

func (w *Watcher) explain(what string, err error) error {
	if reconsvc.IsInternal(err) {
		return errors.New("The site is on this machine or a private network. Start the server with -audit-allow-private to watch it.")
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err // without the address
	}
	return fmt.Errorf("%s: %w", what, err)
}
