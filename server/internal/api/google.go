package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"tagproof/server/internal/alert"
	"tagproof/server/internal/store"
)

// Signing in to TagProof with a Google account. Google proves the address, so nobody waits for a mail. Until somebody comes
// back nothing is stored here: what they were about to do travels in a signed cookie, which also ties the answer to the
// browser it began in.

const (
	googleInBack    = "/login/google/back"
	googleInCookie  = "tagproof_google"
	googleLink      = "tagproof_google_link"
	googleInPerHour = 20 // new accounts from one network
)

// googleAsk is a sign-in that is on its way.
type googleAsk struct {
	State string `json:"n"`
	Site  string `json:"s,omitempty"`
	Next  string `json:"to,omitempty"`
	Until int64  `json:"u"`
}

// googleKnown is a Google account whose address has an account with a password here. That account may have been made by
// somebody else with this address, or the address may have changed hands: the password decides, once.
type googleKnown struct {
	Subject string `json:"g"`
	Email   string `json:"e"`
	Until   int64  `json:"u"`
}

func (s *Server) googleMAC(name, body string) []byte {
	k := sha256.Sum256([]byte("tagproof-google-sign-in\x00" + name + "\x00" + s.Token))
	m := hmac.New(sha256.New, k[:])
	m.Write([]byte(body))
	return m.Sum(nil)
}

func (s *Server) setSigned(w http.ResponseWriter, r *http.Request, name string, v any) {
	raw, _ := json.Marshal(v)
	body := base64.RawURLEncoding.EncodeToString(raw)
	// Lax: the way back from Google is a link from another site, and the cookie has to come along.
	http.SetCookie(w, &http.Cookie{Name: name, Value: body + "." + base64.RawURLEncoding.EncodeToString(s.googleMAC(name, body)), Path: "/login",
		MaxAge: int(flowTime.Seconds()), HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.secure(r)})
}

func (s *Server) readSigned(r *http.Request, name string, v any) bool {
	c, err := r.Cookie(name)
	if err != nil || s.Token == "" {
		return false
	}
	body, sig, _ := strings.Cut(c.Value, ".")
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(got, s.googleMAC(name, body)) {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	return err == nil && json.Unmarshal(raw, v) == nil
}

func (s *Server) dropSigned(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{Name: name, Path: "/login", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

func (s *Server) googleOn() bool { return s.GoogleIn != nil && s.Token != "" }

// onlyGoogle says that new accounts are made with Google alone: no mail could prove an address.
func (s *Server) onlyGoogle() bool { return s.googleOn() && !s.MailReady }

func (s *Server) uiGoogleIn(w http.ResponseWriter, r *http.Request) {
	if !s.googleOn() {
		http.NotFound(w, r)
		return
	}
	if !s.form(w, r) {
		return
	}
	in := googleAsk{State: rand.Text(), Next: clip(safeNext(r.PostFormValue("next")), 500), Until: time.Now().Add(flowTime).Unix()}
	if site, err := siteURL(r.PostFormValue("url"), false); err == nil && len(site) <= 2000 { // a wrong one is asked for again later
		in.Site = site
	}
	s.setSigned(w, r, googleInCookie, in)
	http.Redirect(w, r, s.GoogleIn.SignInURL(s.PublicURL+googleInBack, in.State, hashed(in.State)), http.StatusSeeOther)
}

// googleSays shows the sign-in page with what came of the way to Google.
func (s *Server) googleSays(w http.ResponseWriter, r *http.Request, code int, text string) {
	s.renderLoginWith(w, r, code, "", map[string]any{"GoogleError": text})
}

func (s *Server) uiGoogleInBack(w http.ResponseWriter, r *http.Request) {
	if !s.googleOn() {
		http.NotFound(w, r)
		return
	}
	var in googleAsk
	q := r.URL.Query()
	ok := s.readSigned(r, googleInCookie, &in)
	s.dropSigned(w, googleInCookie) // counts once
	if !ok || in.State == "" || time.Now().Unix() >= in.Until || !same(in.State, q.Get("state")) {
		s.googleSays(w, r, 400, "That sign-in was used already, took longer than 10 minutes, or began in another browser. Try again.")
		return
	}
	if e := q.Get("error"); e != "" {
		text := "Google did not let you go on (" + clip(e, 60) + "). Try again."
		if e == "access_denied" {
			text = "You did not go on at Google. Nothing was stored."
		}
		s.googleSays(w, r, 400, text)
		return
	}
	call, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	who, err := s.GoogleIn.Who(call, q.Get("code"), s.PublicURL+googleInBack, hashed(in.State))
	if err != nil {
		s.Log.Warn("sign-in with Google", "err", err)
		s.googleSays(w, r, 502, faultText(err))
		return
	}
	u, err := s.Store.UserByGoogle(r.Context(), who.Subject)
	if err == nil {
		if err := s.signIn(w, r, u, false); err != nil {
			s.broken(w, "sign in", err)
			return
		}
		http.Redirect(w, r, safeNext(in.Next), http.StatusSeeOther)
		return
	}
	if !errors.Is(err, store.ErrNotFound) {
		s.broken(w, "sign in with Google", err)
		return
	}
	email, err := alert.ParseEmails(who.Email)
	if err != nil || email == "" || strings.Contains(email, ",") {
		s.googleSays(w, r, 400, "The email address of that Google account cannot be used here. Use another account.")
		return
	}
	switch _, err := s.Store.UserByEmail(r.Context(), email); {
	case err == nil:
		s.askLink(w, r, who.Subject, email, in.Next)
		return
	case !errors.Is(err, store.ErrNotFound):
		s.broken(w, "sign in with Google", err)
		return
	}
	if !s.SignUp {
		s.googleSays(w, r, 403, "There is no account for "+email+" here. Ask the person who runs this server for an invitation.")
		return
	}
	if !s.signups.allow("google "+s.visitor(r), time.Now(), googleInPerHour) {
		s.googleSays(w, r, http.StatusTooManyRequests, "Too many new accounts from your network. Try again in an hour.")
		return
	}
	name := host(in.Site)
	if in.Site == "" {
		name, _, _ = strings.Cut(email, "@")
	}
	u, ws, err := s.Store.SignUpGoogle(r.Context(), email, who.Subject, cleanName(name))
	if errors.Is(err, store.ErrKnown) { // made in the meantime
		s.askLink(w, r, who.Subject, email, in.Next)
		return
	}
	if err != nil {
		s.broken(w, "create account", err)
		return
	}
	s.welcome(w, r, u, ws, in.Site, in.Next)
}

func (s *Server) askLink(w http.ResponseWriter, r *http.Request, subject, email, next string) {
	k := googleKnown{Subject: subject, Email: email, Until: time.Now().Add(flowTime).Unix()}
	s.setSigned(w, r, googleLink, k)
	s.renderLoginWith(w, r, 200, "", map[string]any{"Linking": k.Email, "Email": k.Email, "Next": safeNext(next)})
}

// linkGoogle joins the Google account this browser came with to the account whose password was just right.
func (s *Server) linkGoogle(w http.ResponseWriter, r *http.Request, u *store.User) {
	var k googleKnown
	if !s.readSigned(r, googleLink, &k) {
		return
	}
	s.dropSigned(w, googleLink)
	if k.Subject == "" || time.Now().Unix() >= k.Until || !strings.EqualFold(k.Email, u.Email) {
		return
	}
	if err := s.Store.LinkGoogle(r.Context(), u.ID, k.Subject); err != nil {
		s.Log.Error("Google account not linked", "err", err) // they are signed in all the same
	}
}
