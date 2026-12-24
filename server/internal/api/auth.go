package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The web UI signs in with the same token as the API and keeps a signed session cookie.
// The cookie holds only an expiry and an HMAC keyed by the token, so changing the token
// signs everybody out, and there is no session state on the server.

const (
	sessionCookie = "tagproof_session"
	sessionShort  = 12 * time.Hour
	sessionLong   = 30 * 24 * time.Hour
	maxFailures   = 5
	lockout       = time.Minute
)

func (s *Server) sessionKey() []byte {
	k := sha256.Sum256([]byte("tagproof-ui-session\x00" + s.Token))
	return k[:]
}

func (s *Server) sign(exp int64) string {
	m := hmac.New(sha256.New, s.sessionKey())
	fmt.Fprintf(m, "v1|%d", exp)
	return hex.EncodeToString(m.Sum(nil))
}

func (s *Server) newSession(keep bool, now time.Time) (value string, exp time.Time) {
	exp = now.Add(sessionShort)
	if keep {
		exp = now.Add(sessionLong)
	}
	return fmt.Sprintf("%d.%s", exp.Unix(), s.sign(exp.Unix())), exp
}

func (s *Server) validSession(r *http.Request) bool {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	expS, mac, ok := strings.Cut(c.Value, ".")
	if !ok {
		return false
	}
	exp, err := strconv.ParseInt(expS, 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return false
	}
	return hmac.Equal([]byte(mac), []byte(s.sign(exp)))
}

// ui protects the web pages: a valid session cookie, or Basic auth for scripts.
// Browsers without a session are sent to the sign-in page.
func (s *Server) ui(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Token == "" || s.validSession(r) {
			h.ServeHTTP(w, r)
			return
		}
		if _, pass, ok := r.BasicAuth(); ok && s.tokenOK(pass) {
			h.ServeHTTP(w, r)
			return
		}
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			next := r.URL.RequestURI()
			target := "/login"
			if next == "/" && s.PublicAudit {
				target = "/audit"
			}
			if next != "/" {
				target += "?next=" + url.QueryEscape(next)
			}
			http.Redirect(w, r, target, http.StatusSeeOther)
			return
		}
		http.Error(w, "sign in first", http.StatusUnauthorized)
	})
}

// ---------- failed attempts, per client address ----------

type limiter struct {
	mu sync.Mutex
	m  map[string]*attempts
}

type attempts struct {
	n     int
	until time.Time
	last  time.Time
}

func clientIP(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

// blocked reports how long the address must wait, if at all.
func (l *limiter) blocked(ip string, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if a := l.m[ip]; a != nil && now.Before(a.until) {
		return a.until.Sub(now)
	}
	return 0
}

// fail records a wrong token and returns how many attempts are left before a pause.
func (l *limiter) fail(ip string, now time.Time) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m == nil {
		l.m = map[string]*attempts{}
	}
	for k, a := range l.m { // forget old entries
		if now.Sub(a.last) > time.Hour {
			delete(l.m, k)
		}
	}
	a := l.m[ip]
	if a == nil || now.Sub(a.last) > 10*time.Minute {
		a = &attempts{}
		l.m[ip] = a
	}
	a.n++
	a.last = now
	if a.n >= maxFailures {
		a.n, a.until = 0, now.Add(lockout)
		return 0
	}
	return maxFailures - a.n
}

func (l *limiter) reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.m, ip)
}

// ---------- pages ----------

func safeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, "/\\") || strings.HasPrefix(next, "/login") {
		return "/"
	}
	return next
}

func (s *Server) uiLogin(w http.ResponseWriter, r *http.Request) {
	if s.Token == "" || s.validSession(r) {
		http.Redirect(w, r, safeNext(r.URL.Query().Get("next")), http.StatusSeeOther)
		return
	}
	s.renderLogin(w, r, http.StatusOK, "")
}

func (s *Server) renderLogin(w http.ResponseWriter, r *http.Request, status int, msg string) {
	d := s.page(r, "Sign in", "")
	d["PublicAudit"] = s.PublicAudit
	d["Next"], d["Error"], d["Host"] = safeNext(r.FormValue("next")), msg, host(s.PublicURL)
	if sample := buildDeadband(sampleScans(), 20, 680); sample != nil {
		sample.Link = false
		d["Sample"] = sample
	}
	if r.URL.Query().Get("done") == "signedout" {
		d["Notice"] = "Signed out."
	}
	w.WriteHeader(status)
	s.render(w, "login", d)
}

func (s *Server) uiLoginPost(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if s.Token == "" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	_ = r.ParseForm()
	ip, now := clientIP(r), time.Now()
	if wait := s.attempts.blocked(ip, now); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		s.renderLogin(w, r, http.StatusTooManyRequests, fmt.Sprintf("too many wrong tokens · try again in %ds", int(wait.Seconds())+1))
		return
	}
	if !s.tokenOK(r.PostFormValue("token")) {
		left := s.attempts.fail(ip, now)
		msg := fmt.Sprintf("token not recognised · %d %s left before a 1 minute pause", left, map[bool]string{true: "attempt", false: "attempts"}[left == 1])
		if left == 0 {
			msg = "token not recognised · sign-in paused for 1 minute"
		}
		s.Log.Warn("ui sign-in failed", "ip", ip)
		s.renderLogin(w, r, http.StatusUnauthorized, msg)
		return
	}
	s.attempts.reset(ip)
	keep := r.PostFormValue("keep") != ""
	val, exp := s.newSession(keep, now)
	c := &http.Cookie{Name: sessionCookie, Value: val, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil || strings.HasPrefix(s.PublicURL, "https://")}
	if keep {
		c.Expires, c.MaxAge = exp, int(sessionLong.Seconds())
	}
	http.SetCookie(w, c)
	http.Redirect(w, r, safeNext(r.PostFormValue("next")), http.StatusSeeOther)
}

func (s *Server) uiLogout(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/login?done=signedout", http.StatusSeeOther)
}
