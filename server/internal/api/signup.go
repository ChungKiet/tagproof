package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"tagproof/server/internal/alert"
	"tagproof/server/internal/store"
	"tagproof/server/internal/tidy"
)

// Making an account without an invitation (-signup). With a mail server the address is proved first, and the password is
// chosen behind the link: somebody who types the address of another person can neither take it nor leave a password of
// their own on it. Nothing is stored before the link is opened: it carries the address and the site, signed.

const (
	signupFor     = 24 * time.Hour
	signupPerHour = 5   // for one visitor
	mailsPerHour  = 100 // of this kind from the whole server, so that nobody can use it to send mail around
)

// signupAsk is what a link carries.
type signupAsk struct {
	Email string `json:"e"`
	Site  string `json:"s"`
	Until int64  `json:"u"`
}

func (s *Server) signupMAC(body string) []byte {
	k := sha256.Sum256([]byte("tagproof-signup\x00" + s.Token))
	m := hmac.New(sha256.New, k[:])
	m.Write([]byte(body))
	return m.Sum(nil)
}

func (s *Server) signupLink(in signupAsk) string {
	raw, _ := json.Marshal(in)
	body := base64.RawURLEncoding.EncodeToString(raw)
	return body + "." + base64.RawURLEncoding.EncodeToString(s.signupMAC(body))
}

func (s *Server) readSignupLink(token string, now time.Time) (in signupAsk, ok bool) {
	body, sig, _ := strings.Cut(token, ".")
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || s.Token == "" || !hmac.Equal(got, s.signupMAC(body)) {
		return in, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	return in, err == nil && json.Unmarshal(raw, &in) == nil && now.Unix() < in.Until
}

func (s *Server) signupPage(w http.ResponseWriter, r *http.Request, code int, more map[string]any) {
	d := s.page(r, "Create an account", "")
	d["Email"], d["Site"] = r.PostFormValue("email"), clip(r.FormValue("url"), 2000)
	d["AskPassword"], d["OnlyGoogle"] = !s.MailReady, s.onlyGoogle()
	for k, v := range more {
		d[k] = v
	}
	d["Films"] = films(d)
	s.renderCode(w, code, "signup", d)
}

// film is one of the three sheets beside the form. Each waits for one thing, and is full once it was given.
type film struct {
	Name, Label, Text string
	Given             bool
}

func films(d map[string]any) []film {
	is := func(k string) bool { v, _ := d[k].(bool); return v }
	text := func(k string) string { v, _ := d[k].(string); return v }
	email := film{"email", "Your email", "to send you the link", false}
	site := film{"site", "Your website", "to check it first", false}
	password := film{"password", "Your password", "after the mail", false}
	if is("OnlyGoogle") {
		email.Text, site.Text, password.Text = "comes from Google", "asked right after", "none needed"
	} else if is("AskPassword") {
		password.Text = fmt.Sprintf("0 of %d characters", passwordMin)
		if !is("Confirmed") {
			email.Text = "to sign in with"
		}
	}
	if is("Over") {
		email.Text, site.Text, password.Text = "type it again", "type it again", "or sign in"
		return []film{email, site, password}
	}
	if v := text("Email"); v != "" && text("EmailError") == "" {
		email.Text, email.Given = v, true
	}
	if v := text("Site"); v != "" && text("SiteError") == "" {
		site.Text, site.Given = host(v), true
	}
	if is("Ready") {
		email.Given, password.Given = true, true
	}
	return []film{email, site, password}
}

// uiSignupReady is what somebody sees right after the account was made, as long as the first check is not over.
func (s *Server) uiSignupReady(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	a, err := s.Store.GetAudit(r.Context(), id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if !a.Active() {
		http.Redirect(w, r, fmt.Sprintf("/audits/%d", a.ID), http.StatusSeeOther)
		return
	}
	more := map[string]any{"Ready": true, "Title": "Your account is ready", "Site": a.URL, "Audit": a, "Running": a.Status == store.AuditRunning}
	if a.Status == store.AuditQueued {
		more["Ahead"], _ = s.queueTime(r.Context(), a)
	}
	s.signupPage(w, r, 200, more)
}

// closed answers when nobody can make an account here.
func (s *Server) closed(w http.ResponseWriter, r *http.Request) bool {
	if !s.SignUp || s.Token == "" {
		http.NotFound(w, r)
		return true
	}
	return false
}

func (s *Server) uiSignup(w http.ResponseWriter, r *http.Request) {
	if s.closed(w, r) {
		return
	}
	if a := s.signedIn(r); a != nil && a.User != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.signupPage(w, r, 200, nil)
}

func (s *Server) uiSignupPost(w http.ResponseWriter, r *http.Request) {
	if s.closed(w, r) || !s.form(w, r) {
		return
	}
	if s.onlyGoogle() { // no mail could prove the address
		http.Error(w, "accounts are made with Google here", http.StatusForbidden)
		return
	}
	if r.PostFormValue("back") != "" { // from "look into your inbox", to correct the address
		s.signupPage(w, r, 200, nil)
		return
	}
	email, err := alert.ParseEmails(r.PostFormValue("email"))
	if err != nil || email == "" || strings.Contains(email, ",") {
		s.signupPage(w, r, 400, map[string]any{"EmailError": "Type one email address."})
		return
	}
	site, err := siteURL(r.PostFormValue("url"), false)
	if err != nil {
		s.signupPage(w, r, 400, map[string]any{"SiteError": err.Error()})
		return
	}
	if !s.MailReady {
		if err := checkPassword(r.PostFormValue("password"), email); err != nil {
			s.signupPage(w, r, 400, map[string]any{"Error": err.Error()})
			return
		}
	}
	now := time.Now()
	if !s.signups.allow(s.visitor(r), now, signupPerHour) {
		s.signupPage(w, r, http.StatusTooManyRequests, map[string]any{"EmailError": "That was tried too often from here. Try again in an hour."})
		return
	}
	if !s.MailReady {
		s.makeAccount(w, r, email, site, func(msg string) {
			s.signupPage(w, r, http.StatusConflict, map[string]any{"EmailError": msg, "Known": true})
		})
		return
	}
	// The answer is the same for every address, and does not wait for the mail: both would tell who has an account here.
	if s.signups.allow("mail "+strings.ToLower(email), now, 3) && s.signups.allow("all mail", now, mailsPerHour) {
		go s.sendSignup(context.WithoutCancel(r.Context()), email, site)
	} else {
		s.Log.Warn("link for a new account not sent: too many within an hour")
	}
	s.signupPage(w, r, 200, map[string]any{"Sent": true, "Title": "Look into your inbox", "Email": email, "Site": site})
}

func (s *Server) sendSignup(ctx context.Context, email, site string) {
	// The site stays out of it: anybody can type one, and send it to an address that is not theirs.
	l := &alert.Letter{Title: "Finish your TagProof account", Lines: []string{"Choose a password and you are in. We start checking your site right after that."},
		Button: "Choose a password", URL: s.PublicURL + "/signup/" + s.signupLink(signupAsk{email, site, time.Now().Add(signupFor).Unix()}), Note: "This link works for 24 hours.",
		Foot: "Somebody typed this address on " + host(s.PublicURL) + " to make an account. If it was not you, you can ignore this email. Nothing is stored."}
	switch _, err := s.Store.UserByEmail(ctx, email); {
	case err == nil:
		l = &alert.Letter{Title: "You already have a TagProof account", Lines: []string{"Sign in with this email address."}, Button: "Sign in", URL: s.PublicURL + "/login",
			More: []alert.Link{{Say: "Forgot your password?", URL: s.PublicURL + "/forgot"}},
			Foot: "Somebody typed this address on " + host(s.PublicURL) + " to make an account. If it was not you, you can ignore this email. Nothing has changed."}
	case !errors.Is(err, store.ErrNotFound):
		s.Log.Error("link for a new account not sent", "err", err)
		return
	}
	if err := s.mail(ctx, email, l); err != nil {
		s.Log.Error("link for a new account not sent", "err", err)
	}
}

// confirmPage is what the link in the mail opens.
func (s *Server) confirmPage(w http.ResponseWriter, r *http.Request, code int, msg string) {
	in, ok := s.readSignupLink(r.PathValue("token"), time.Now())
	if ok { // whoever has the link owns the address, and may know that it was used
		_, err := s.Store.UserByEmail(r.Context(), in.Email)
		ok = err != nil
	}
	if !ok {
		s.signupPage(w, r, http.StatusGone, map[string]any{"Over": true, "Title": "This link no longer works"})
		return
	}
	s.signupPage(w, r, code, map[string]any{"Confirmed": true, "Title": "Choose a password", "AskPassword": true, "Email": in.Email, "Site": in.Site, "Error": msg})
}

func (s *Server) uiSignupConfirm(w http.ResponseWriter, r *http.Request) {
	if !s.closed(w, r) {
		s.confirmPage(w, r, 200, "")
	}
}

func (s *Server) uiSignupConfirmPost(w http.ResponseWriter, r *http.Request) {
	if s.closed(w, r) || !s.form(w, r) {
		return
	}
	in, ok := s.readSignupLink(r.PathValue("token"), time.Now())
	if !ok {
		s.confirmPage(w, r, 200, "")
		return
	}
	if err := checkPassword(r.PostFormValue("password"), in.Email); err != nil {
		s.confirmPage(w, r, 400, err.Error())
		return
	}
	s.makeAccount(w, r, in.Email, in.Site, func(string) {
		s.signupPage(w, r, http.StatusGone, map[string]any{"Over": true, "Title": "This link no longer works"})
	})
}

// makeAccount makes the account of somebody who chose a password.
func (s *Server) makeAccount(w http.ResponseWriter, r *http.Request, email, site string, known func(msg string)) {
	u, ws, err := s.Store.SignUp(r.Context(), email, hashPassword(r.PostFormValue("password")), cleanName(host(site)))
	if errors.Is(err, store.ErrKnown) {
		known("There is an account for this address already.")
		return
	}
	if err != nil {
		s.broken(w, "create account", err)
		return
	}
	s.welcome(w, r, u, ws, site, "")
}

// welcome signs somebody in whose account was made just now, and starts the first check if their site is known.
func (s *Server) welcome(w http.ResponseWriter, r *http.Request, u *store.User, ws *store.Workspace, site, next string) {
	if err := s.signIn(w, r, u, false); err != nil {
		s.broken(w, "sign in", err)
		return
	}
	s.choose(w, r, ws.ID)
	in := store.In(r.Context(), ws.ID)
	if err := s.Store.Note(in, ws.ID, 0, 0, u.Called(), "made this workspace"); err != nil {
		s.Log.Error("note", "err", err)
	}
	if site == "" {
		if next = safeNext(next); next == "/" {
			next = "/start"
		}
		http.Redirect(w, r, next, http.StatusSeeOther)
		return
	}
	a, _, err := s.Store.EnqueueOwnAudit(in, site, "", false)
	if err != nil { // the account is there; the check can be started by hand
		s.Log.Error("first check of a new account", "err", err)
		http.Redirect(w, r, "/?done=joined", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/audits/%d/ready", a.ID), http.StatusSeeOther)
}

// ---------- what somebody nobody invited may not do ----------

var errHeld = errors.New("test orders and test enquiries reach the people of a shop. In a workspace made without an invitation, whoever runs this server has to start them")

// held says that whoever asks is in a workspace somebody made without an invitation.
func (s *Server) held(r *http.Request) bool {
	if a := accessOf(r); a == nil || a.operator() {
		return false
	}
	v, err := s.Store.Setting(r.Context(), store.SelfMade)
	if err != nil {
		s.Log.Error("setting", "err", err)
	}
	return v != "" || err != nil
}

func (s *Server) enqueueOrder(r *http.Request, project int64, trigger, ref, key string) (*store.Scan, bool, error) {
	if s.held(r) {
		return nil, false, errHeld
	}
	return s.Store.EnqueueOrder(r.Context(), project, trigger, ref, key)
}

func (s *Server) invitesPerHour(r *http.Request) int {
	if s.held(r) {
		return 5
	}
	return 30
}

// ---------- the end of an account ----------

func (s *Server) uiDeleteAccount(w http.ResponseWriter, r *http.Request) {
	u := s.me(w, r)
	if u == nil {
		return
	}
	key := "password " + strconv.FormatInt(u.ID, 10)
	if wait := s.attempts.blocked(key, time.Now()); wait > 0 {
		s.accountPage(w, r, http.StatusTooManyRequests, fmt.Sprintf("Too many wrong passwords. Try again in %d seconds.", int(wait.Seconds())+1))
		return
	}
	if u.Password == "" { // came with Google
		if !strings.EqualFold(strings.TrimSpace(r.PostFormValue("email")), u.Email) {
			s.accountPage(w, r, 400, "That was not your email address. Nothing was deleted.")
			return
		}
	} else if !passwordOK(r.PostFormValue("password"), u.Password) {
		s.attempts.fail(key, time.Now())
		s.accountPage(w, r, 400, "The password was not right. Nothing was deleted.")
		return
	}
	var needed *store.StillNeeded
	switch err := s.Store.Leave(context.WithoutCancel(r.Context()), u.ID); {
	case errors.As(err, &needed), errors.Is(err, store.ErrBusy):
		msg := err.Error()
		s.accountPage(w, r, http.StatusConflict, strings.ToUpper(msg[:1])+msg[1:]+".")
		return
	case err != nil:
		s.broken(w, "delete account", err)
		return
	}
	if _, err := tidy.Files(r.Context(), s.Store, s.DataDir); err != nil {
		s.Log.Warn("files of a deleted account are still there", "err", err) // the hourly round takes them
	}
	for _, name := range []string{sessionCookie, workspaceCookie} {
		http.SetCookie(w, &http.Cookie{Name: name, Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	}
	http.Redirect(w, r, "/login?done=deleted", http.StatusSeeOther)
}
