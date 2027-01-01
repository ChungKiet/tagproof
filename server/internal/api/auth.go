package api

import (
	"context"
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

	"tagproof/server/internal/store"
)

// There are two ways in. People have an account: their cookie names a session in the database, so that it can be ended from
// here (account.go). Whoever runs the server can use its token, the same one as for the API: that cookie holds only an expiry
// and an HMAC keyed by the token, so changing the token ends all of them.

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

// ui protects the web pages: only somebody who is signed in gets through, or a script with Basic auth.
// Browsers without a session are sent to the sign-in page.
func (s *Server) ui(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a := s.signedIn(r); a != nil {
			h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), accessKey{}, a)))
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
	a := s.signedIn(r)
	// Without a token everybody on this machine is let in, and somebody may still want to sign in as themselves.
	if a != nil && (a.User != nil || s.Token != "" && s.validSession(r) || s.Token == "" && !s.hasUsers(r)) {
		http.Redirect(w, r, safeNext(r.URL.Query().Get("next")), http.StatusSeeOther)
		return
	}
	s.renderLogin(w, r, http.StatusOK, "")
}

func (s *Server) hasUsers(r *http.Request) bool {
	yes, err := s.Store.HasUsers(r.Context())
	if err != nil {
		s.Log.Error("users", "err", err)
	}
	return yes
}

func (s *Server) renderLogin(w http.ResponseWriter, r *http.Request, status int, msg string) {
	s.renderLoginWith(w, r, status, msg, nil)
}

func (s *Server) renderLoginWith(w http.ResponseWriter, r *http.Request, status int, msg string, more map[string]any) {
	d := s.page(r, "Sign in", "")
	d["PublicAudit"] = s.PublicAudit
	d["Next"], d["Error"], d["Host"] = safeNext(r.FormValue("next")), msg, host(s.PublicURL)
	d["People"], d["ByToken"], d["Email"] = s.SignUp || s.hasUsers(r), r.PostFormValue("token") != "", r.PostFormValue("email")
	switch r.URL.Query().Get("done") {
	case "signedout":
		d["Notice"] = "Signed out."
	case "deleted":
		d["Notice"] = "Your account is deleted, with everything that was only yours."
	}
	var known googleKnown
	if more == nil && r.Method == http.MethodPost && s.googleOn() && s.readSigned(r, googleLink, &known) && time.Now().Unix() < known.Until {
		d["Linking"] = known.Email // the password was wrong, and it is still about that
	}
	for k, v := range more {
		d[k] = v
	}
	s.renderCode(w, status, "login", d)
}

func (s *Server) uiLoginPost(w http.ResponseWriter, r *http.Request) {
	if !s.form(w, r) {
		return
	}
	email := strings.ToLower(strings.TrimSpace(r.PostFormValue("email")))
	if s.Token == "" && email == "" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	// Counted per visitor, and for people per address too: guessing the password of one from many places is slow as well.
	what, by, now := "token", []string{s.visitor(r)}, time.Now()
	if email != "" {
		what, by = "address or password", append(by, "mail "+email)
	}
	for _, key := range by {
		if wait := s.attempts.blocked(key, now); wait > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
			s.renderLogin(w, r, http.StatusTooManyRequests, fmt.Sprintf("too many wrong tries, try again in %ds", int(wait.Seconds())+1))
			return
		}
	}
	keep := r.PostFormValue("keep") != ""
	var u *store.User
	ok := false
	if email != "" {
		var err error
		if u, err = s.userByPassword(r.Context(), email, r.PostFormValue("password")); err != nil {
			s.broken(w, "sign in", err)
			return
		}
		ok = u != nil
	} else {
		ok = s.tokenOK(r.PostFormValue("token"))
	}
	if !ok {
		left := maxFailures
		for _, key := range by {
			left = min(left, s.attempts.fail(key, now))
		}
		msg := fmt.Sprintf("%s not recognised, %d %s left before a 1 minute pause", what, left, map[bool]string{true: "attempt", false: "attempts"}[left == 1])
		if left == 0 {
			msg = what + " not recognised, sign-in paused for 1 minute"
		}
		s.Log.Warn("ui sign-in failed", "ip", by[0], "account", email != "")
		s.renderLogin(w, r, http.StatusUnauthorized, msg)
		return
	}
	for _, key := range by {
		s.attempts.reset(key)
	}
	if u != nil {
		if err := s.signIn(w, r, u, keep); err != nil {
			s.broken(w, "sign in", err)
			return
		}
		s.linkGoogle(w, r, u)
	} else {
		val, exp := s.newSession(keep, now)
		s.sessionCookie(w, r, val, exp, keep)
	}
	http.Redirect(w, r, safeNext(r.PostFormValue("next")), http.StatusSeeOther)
}

func (s *Server) uiLogout(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if token, ok := userSession(r); ok {
		if err := s.Store.EndSession(r.Context(), token); err != nil {
			s.broken(w, "sign out", err)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/login?done=signedout", http.StatusSeeOther)
}
