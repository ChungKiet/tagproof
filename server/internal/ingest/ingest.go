// Package ingest receives a site backend's server-side tracking calls (Meta Conversions API,
// GA4 Measurement Protocol, TikTok Events API) at /ingest/<project token>/..., and hands them to
// the scan of that project. The backend under test (staging) points its vendor base URL here.
//
// Requests are only kept while a scan of the project is running: outside scans they are counted
// (so the settings page can show that the backend is connected) and dropped. Decoding and rules stay
// in the CLI, which drains the requests after each journey through a local relay.
package ingest

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	maxBody    = 256 << 10 // per request
	maxPending = 2000      // per running scan
	recentKept = 8
)

// Request is one call as received, in the shape the CLI's --server-relay reads.
type Request struct {
	Method string `json:"method"`
	URL    string `json:"url"` // path and query after /ingest/<token>
	Body   string `json:"body,omitempty"`
	At     int64  `json:"at"` // epoch ms
}

// Seen is a call summarised for the settings page (no query, no body: they can hold secrets).
type Seen struct {
	Method, Path, API string
	At                time.Time
}

// Stats says whether a project's backend is reaching the service.
type Stats struct {
	Total   int
	Last    *time.Time
	Recent  []Seen // newest first
	Dropped int    // requests over the per-scan limit
}

type project struct {
	active  int // running scans (normally 0 or 1)
	pending []Request
	stats   Stats
}

// Hub is shared by the HTTP handler and the workers.
type Hub struct {
	mu   sync.Mutex
	byID map[int64]*project
	now  func() time.Time
}

func NewHub() *Hub { return &Hub{byID: map[int64]*project{}, now: time.Now} }

func (h *Hub) get(id int64) *project {
	p := h.byID[id]
	if p == nil {
		p = &project{}
		h.byID[id] = p
	}
	return p
}

var (
	reGraph  = regexp.MustCompile(`^/v\d+(\.\d+)?/\d+/events/?$`)
	reMP     = regexp.MustCompile(`^(/debug)?/mp/collect/?$`)
	reTikTok = regexp.MustCompile(`^/open_api/v1\.\d/(pixel|event)/(track|batch)/?$`)
)

// API names the vendor API a path belongs to, or "" for unknown paths.
func API(path string) string {
	switch {
	case reGraph.MatchString(path):
		return "Meta Conversions API"
	case reMP.MatchString(path):
		return "GA4 Measurement Protocol"
	case reTikTok.MatchString(path):
		return "TikTok Events API"
	}
	return ""
}

// Record stores one call for project id.
func (h *Hub) Record(id int64, r Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.get(id)
	at := time.UnixMilli(r.At)
	path, _, _ := strings.Cut(r.URL, "?")
	p.stats.Total++
	p.stats.Last = &at
	p.stats.Recent = append([]Seen{{Method: r.Method, Path: path, API: API(path), At: at}}, p.stats.Recent...)
	if len(p.stats.Recent) > recentKept {
		p.stats.Recent = p.stats.Recent[:recentKept]
	}
	if p.active == 0 {
		return
	}
	if len(p.pending) >= maxPending {
		p.stats.Dropped++
		return
	}
	p.pending = append(p.pending, r)
}

// Begin starts keeping calls for a scan of project id; the returned func stops it.
func (h *Hub) Begin(id int64) (end func()) {
	h.mu.Lock()
	p := h.get(id)
	p.active++
	p.pending = nil
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		p.active--
		if p.active == 0 {
			p.pending = nil
		}
	}
}

// Drain returns and forgets what was received since the last drain.
func (h *Hub) Drain(id int64) []Request {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.get(id)
	out := p.pending
	p.pending = nil
	if out == nil {
		out = []Request{}
	}
	return out
}

func (h *Hub) Stats(id int64) Stats {
	h.mu.Lock()
	defer h.mu.Unlock()
	st := h.get(id).stats
	st.Recent = append([]Seen(nil), st.Recent...)
	return st
}

// Forget drops everything about a project (deleted, or ingest turned off).
func (h *Hub) Forget(id int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.byID, id)
}

// ReadRequest reads a call; rest is the path and query after the token.
func (h *Hub) ReadRequest(r *http.Request, rest string) (Request, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		return Request{}, err
	}
	if len(body) > maxBody {
		return Request{}, errTooLarge
	}
	u := "/" + strings.TrimPrefix(rest, "/")
	if r.URL.RawQuery != "" {
		u += "?" + r.URL.RawQuery
	}
	return Request{Method: r.Method, URL: u, Body: string(body), At: h.now().UnixMilli()}, nil
}

type ingestError string

func (e ingestError) Error() string { return string(e) }

const errTooLarge = ingestError("request body too large")

// Reply answers like the vendor, so the backend takes its normal success path.
func Reply(w http.ResponseWriter, path string, body string) {
	w.Header().Set("Content-Type", "application/json")
	switch API(path) {
	case "Meta Conversions API":
		var b struct {
			Data []json.RawMessage `json:"data"`
		}
		if json.Unmarshal([]byte(body), &b) != nil {
			// form post: data=<json array>
			b.Data = nil
		}
		json.NewEncoder(w).Encode(map[string]any{"events_received": max(len(b.Data), 1), "messages": []string{}, "fbtrace_id": "tagproof-ingest"})
	case "GA4 Measurement Protocol":
		if strings.HasPrefix(path, "/debug") {
			io.WriteString(w, `{"validationMessages":[]}`)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case "TikTok Events API":
		io.WriteString(w, `{"code":0,"message":"OK","request_id":"tagproof-ingest"}`)
	default:
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, `{"error":"unknown endpoint: use the Graph API, Measurement Protocol or TikTok Events API path"}`)
	}
}

// Relay serves the pending calls of one project on a local address for the CLI (`--server-relay`).
// It listens on loopback only, on a random port, under a random path.
type Relay struct {
	URL string
	srv *http.Server
}

func (h *Hub) StartRelay(id int64, ingestURL, secret string) (*Relay, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /"+secret+"/drain", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"ingest": ingestURL, "requests": h.Drain(id)})
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go srv.Serve(ln)
	return &Relay{URL: "http://" + ln.Addr().String() + "/" + secret, srv: srv}, nil
}

func (r *Relay) Close() error { return r.srv.Close() }
