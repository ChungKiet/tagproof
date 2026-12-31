package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"tagproof/server/internal/store"
)

// FreeAudit is opt-in. Only explicitly approved storefront hosts are eligible.
// The secret and the approved list are never sent to the page.
type FreeAudit struct {
	siteKey, secret, hostname string
	allowed                   map[string]bool
	client                    *http.Client
}

func NewFreeAudit(origin, siteKey, secret, hosts string) (*FreeAudit, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || strings.TrimSpace(siteKey) == "" || strings.TrimSpace(secret) == "" {
		return nil, errors.New("free audits require an HTTPS public origin and both Turnstile keys")
	}
	f := &FreeAudit{siteKey: siteKey, secret: secret, hostname: u.Hostname(), allowed: map[string]bool{},
		client: &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	for _, item := range strings.Split(hosts, ",") {
		h := strings.ToLower(strings.TrimSpace(item))
		raw, err := siteURL(h, false)
		if err != nil || raw != "https://"+h || net.ParseIP(h) != nil || strings.ContainsAny(h, ":/?#*\\") || strings.HasSuffix(h, ".") {
			return nil, errors.New("free audits require exact approved domain names in TAGPROOF_AUDIT_HOSTS")
		}
		f.allowed[h] = true
	}
	return f, nil
}

func (f *FreeAudit) permits(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.User == nil && u.RawQuery == "" && f.allowed[strings.ToLower(u.Host)]
}

func (f *FreeAudit) verify(ctx context.Context, token string) bool {
	if token == "" || len(token) > 2048 {
		return false
	}
	form := url.Values{"secret": {f.secret}, "response": {token}}
	req, err := http.NewRequestWithContext(ctx, "POST", "https://challenges.cloudflare.com/turnstile/v0/siteverify", strings.NewReader(form.Encode()))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := f.client.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	var answer struct {
		Success          bool
		Hostname, Action string
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 16385))
	return err == nil && len(b) <= 16384 && res.StatusCode == 200 && json.Unmarshal(b, &answer) == nil && answer.Success && answer.Action == "free_audit" && strings.EqualFold(answer.Hostname, f.hostname)
}

func (f *FreeAudit) digest(value string) string {
	mac := hmac.New(sha256.New, []byte(f.secret))
	mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}

// Status is anonymous, with no credentials, URLs or audit data.
func (s *Server) freeAuditStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	if !s.PublicAudit || s.FreeAudit == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, `{"freeAudit":true}`)
}

func (s *Server) startFreeAudit(w http.ResponseWriter, r *http.Request, in auditStart, u, product, once string) {
	f := s.FreeAudit
	reject := func(code int, msg string) {
		in.Err = errors.New(msg)
		s.renderPublicAudit(w, r, code, in)
	}
	if r.PostFormValue("authorized") != "yes" {
		reject(400, "Confirm that you have permission to check this website.")
		return
	}
	if !f.permits(u) || product != "" && (!f.permits(product) || host(product) != host(u)) {
		reject(403, "Use an approved HTTPS storefront without query parameters. Request approval in Upwork Messages.")
		return
	}
	visitor := f.digest("visitor:" + s.visitor(r))
	if once != "" {
		once = f.digest("form:" + visitor + ":" + once)
		if a, err := s.Store.PublicAuditOnce(r.Context(), u, product, once); err == nil && a.ShareToken != "" && !a.ShareEnded(time.Now()) {
			s.toOwnAudit(w, r, a)
			return
		}
	}
	if !f.verify(r.Context(), r.PostFormValue("cf-turnstile-response")) {
		reject(403, "Verification failed or expired. Please complete the check again.")
		return
	}
	a, err := s.Store.EnqueueFreeAudit(r.Context(), u, product, publicMaxWaiting, once, s.earlierPublic(r, u), visitor, time.Now())
	switch {
	case errors.Is(err, store.ErrFreeAuditLimit):
		reject(429, "This network has reached its limit of two free audits in 24 hours. Please try later.")
	case errors.Is(err, store.ErrQueueFull):
		reject(503, "The queue is full. Please try later.")
	case err != nil:
		s.Log.Error("free audit", "err", err)
		reject(503, "Free audits are temporarily unavailable.")
	default:
		s.toOwnAudit(w, r, a)
	}
}
