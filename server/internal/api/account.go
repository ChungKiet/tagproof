package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"tagproof/server/internal/alert"
	"tagproof/server/internal/store"
)

// Signing in as a person, and everything a person does with their own account.

const (
	userPrefix = "u." // starts the cookie of somebody with an account; the cookie of the server token starts with a date
	inviteFor  = 7 * 24 * time.Hour
	resetFor   = time.Hour
	maxName    = 80
)

// userSession reads the session of a user from the cookie.
func userSession(r *http.Request) (token string, ok bool) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return "", false
	}
	return strings.CutPrefix(c.Value, userPrefix)
}

func (s *Server) sessionCookie(w http.ResponseWriter, r *http.Request, value string, exp time.Time, keep bool) {
	c := &http.Cookie{Name: sessionCookie, Value: value, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.secure(r)}
	if keep {
		c.Expires, c.MaxAge = exp, int(sessionLong.Seconds())
	}
	http.SetCookie(w, c)
}

// signIn starts a session for a user. The one there was in this browser ends.
func (s *Server) signIn(w http.ResponseWriter, r *http.Request, u *store.User, keep bool) error {
	if old, ok := userSession(r); ok {
		if err := s.Store.EndSession(r.Context(), old); err != nil {
			return err
		}
	}
	exp := time.Now().Add(sessionShort)
	if keep {
		exp = time.Now().Add(sessionLong)
	}
	token, err := s.Store.NewSession(r.Context(), u.ID, exp)
	if err != nil {
		return err
	}
	s.sessionCookie(w, r, userPrefix+token, exp, keep)
	return nil
}

// userByPassword is nil when the address or the password is wrong; it takes the same time for both.
func (s *Server) userByPassword(ctx context.Context, email, password string) (*store.User, error) {
	u, err := s.Store.UserByEmail(ctx, strings.TrimSpace(email))
	if errors.Is(err, store.ErrNotFound) {
		passwordOK(password, nobody())
		return nil, nil
	}
	if err == nil && u.Password == "" { // came with Google; it takes as long as for others
		passwordOK(password, nobody())
		return nil, nil
	}
	if err != nil || !passwordOK(password, u.Password) {
		return nil, err
	}
	return u, nil
}

func (s *Server) broken(w http.ResponseWriter, what string, err error) {
	s.Log.Error(what, "err", err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}

// mail sends a message about an account. It is no alert: nobody can take themselves off it.
func (s *Server) mail(ctx context.Context, to string, l *alert.Letter) error {
	return s.Notifier.Send(ctx, alert.MailTarget(to), &alert.Event{Kind: "account", Status: "account", Text: l.Text(), Foot: l.Foot, Letter: l})
}

// form reads a posted form of a public page. false: it was answered already.
func (s *Server) form(w http.ResponseWriter, r *http.Request) bool {
	if !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "the form could not be read", http.StatusBadRequest)
		return false
	}
	return true
}

// ---------- a forgotten password ----------

func (s *Server) uiForgot(w http.ResponseWriter, r *http.Request) {
	s.render(w, "forgot", s.page(r, "Forgotten password", ""))
}

// uiForgotPost answers the same for every address, so that nobody can find out who has an account here.
func (s *Server) uiForgotPost(w http.ResponseWriter, r *http.Request) {
	if !s.form(w, r) {
		return
	}
	d := s.page(r, "Forgotten password", "")
	email, err := alert.ParseEmails(r.PostFormValue("email"))
	switch {
	case !s.MailReady:
	case err != nil || email == "" || strings.Contains(email, ","):
		d["Error"], d["Email"] = "Type one email address.", r.PostFormValue("email")
		s.renderCode(w, 400, "forgot", d)
		return
	case !s.resets.allow(s.visitor(r), time.Now(), 5):
		d["Error"], d["Email"] = "That was asked for too often. Try again in an hour.", email
		s.renderCode(w, http.StatusTooManyRequests, "forgot", d)
		return
	default:
		go s.sendReset(context.WithoutCancel(r.Context()), email) // not waited for: it would tell whether there is an account
	}
	d["Sent"] = true
	s.render(w, "forgot", d)
}

func (s *Server) sendReset(ctx context.Context, email string) {
	u, err := s.Store.UserByEmail(ctx, email)
	if errors.Is(err, store.ErrNotFound) {
		return
	}
	var token string
	if err == nil {
		token, err = s.Store.NewReset(ctx, u.ID, time.Now().Add(resetFor))
	}
	if err == nil {
		err = s.mail(ctx, u.Email, &alert.Letter{Title: "Set a new TagProof password", Lines: []string{"Your current password keeps working until you choose a new one."},
			Button: "Choose a new password", URL: s.PublicURL + "/reset/" + token, Note: "This link works for one hour.",
			Foot: "Somebody asked for a new password for this address on " + host(s.PublicURL) + ". If it was not you, you can ignore this email."})
	}
	if err != nil {
		s.Log.Error("link for a new password not sent", "err", err)
	}
}

func (s *Server) resetPage(w http.ResponseWriter, r *http.Request, msg string) {
	d := s.page(r, "New password", "")
	u, err := s.Store.ResetUser(r.Context(), r.PathValue("token"))
	if errors.Is(err, store.ErrNotFound) {
		s.renderCode(w, http.StatusGone, "forgot", d)
		return
	}
	if err != nil {
		s.broken(w, "reset", err)
		return
	}
	d["Account"], d["Error"] = u, msg
	s.renderCode(w, map[bool]int{true: 200, false: 400}[msg == ""], "newpassword", d)
}

func (s *Server) uiReset(w http.ResponseWriter, r *http.Request) { s.resetPage(w, r, "") }

func (s *Server) uiResetPost(w http.ResponseWriter, r *http.Request) {
	if !s.form(w, r) {
		return
	}
	u, err := s.Store.ResetUser(r.Context(), r.PathValue("token"))
	if err != nil {
		s.resetPage(w, r, "")
		return
	}
	password := r.PostFormValue("password")
	if err := checkPassword(password, u.Email); err != nil {
		s.resetPage(w, r, err.Error())
		return
	}
	if u, err = s.Store.UseReset(r.Context(), r.PathValue("token"), hashPassword(password)); err != nil {
		s.resetPage(w, r, "")
		return
	}
	if err := s.signIn(w, r, u, false); err != nil {
		s.broken(w, "sign in", err)
		return
	}
	http.Redirect(w, r, "/?done=password", http.StatusSeeOther)
}

// ---------- an invitation ----------

func (s *Server) invitedPage(w http.ResponseWriter, r *http.Request, msg string) {
	ctx, token := r.Context(), r.PathValue("token")
	d := s.page(r, "Invitation", "")
	in, err := s.Store.InviteOf(ctx, token)
	if errors.Is(err, store.ErrNotFound) {
		s.renderCode(w, http.StatusGone, "invited", d)
		return
	}
	if err != nil {
		s.broken(w, "invitation", err)
		return
	}
	d["Invite"], d["Error"], d["Name"], d["Next"] = in, msg, r.PostFormValue("name"), "/invite/"+token
	if a := s.signedIn(r); a != nil && a.User != nil {
		d["Me"], d["Mine"] = a.User, strings.EqualFold(a.User.Email, in.Email)
	}
	switch _, err := s.Store.UserByEmail(ctx, in.Email); {
	case err == nil:
		d["Known"] = true
	case !errors.Is(err, store.ErrNotFound):
		s.broken(w, "invitation", err)
		return
	}
	s.renderCode(w, map[bool]int{true: 200, false: 400}[msg == ""], "invited", d)
}

func (s *Server) uiInvited(w http.ResponseWriter, r *http.Request) { s.invitedPage(w, r, "") }

func (s *Server) uiAccept(w http.ResponseWriter, r *http.Request) {
	if !s.form(w, r) {
		return
	}
	ctx, token := r.Context(), r.PathValue("token")
	in, err := s.Store.InviteOf(ctx, token)
	if err != nil {
		s.invitedPage(w, r, "")
		return
	}
	var me *store.User
	if a := s.signedIn(r); a != nil && a.User != nil && strings.EqualFold(a.User.Email, in.Email) {
		me = a.User
	}
	name, hash := cleanName(r.PostFormValue("name")), ""
	if me == nil {
		if _, err := s.Store.UserByEmail(ctx, in.Email); err == nil {
			s.invitedPage(w, r, "") // says that its owner has to sign in
			return
		}
		password := r.PostFormValue("password")
		if err := checkPassword(password, in.Email); err != nil {
			s.invitedPage(w, r, err.Error())
			return
		}
		hash = hashPassword(password)
	}
	u, in, err := s.Store.AcceptInvite(ctx, token, me, name, hash)
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrKnown) {
		s.invitedPage(w, r, "")
		return
	}
	if err == nil && me == nil {
		err = s.signIn(w, r, u, false)
	}
	if err == nil {
		err = s.Store.Note(ctx, in.WorkspaceID, 0, 0, u.Called(), "joined as "+string(in.Role))
	}
	if err != nil {
		s.broken(w, "accept invitation", err)
		return
	}
	s.choose(w, r, in.WorkspaceID)
	http.Redirect(w, r, "/?done=joined", http.StatusSeeOther)
}

func cleanName(raw string) string {
	name := strings.Join(strings.Fields(strings.ToValidUTF8(raw, "")), " ")
	if utf8.RuneCountInString(name) > maxName {
		name = strings.TrimSpace(string([]rune(name)[:maxName]))
	}
	return name
}

// ---------- the own account ----------

func (s *Server) accountPage(w http.ResponseWriter, r *http.Request, code int, msg string) {
	d := s.page(r, "Your account", "account")
	a := accessOf(r)
	d["Places"], d["Error"] = s.workspaces(r, a), msg
	s.renderCode(w, code, "account", d)
}

func (s *Server) uiAccount(w http.ResponseWriter, r *http.Request) { s.accountPage(w, r, 200, "") }

// me is the user who posted a form, or nil after an answer for somebody who has no account.
func (s *Server) me(w http.ResponseWriter, r *http.Request) *store.User {
	if !s.form(w, r) {
		return nil
	}
	if u := accessOf(r).User; u != nil {
		return u
	}
	s.accountPage(w, r, 400, "You are signed in with the token of the server, which is no account.")
	return nil
}

func (s *Server) uiSaveAccount(w http.ResponseWriter, r *http.Request) {
	u := s.me(w, r)
	if u == nil {
		return
	}
	if err := s.Store.RenameUser(r.Context(), u.ID, cleanName(r.PostFormValue("name"))); err != nil {
		s.broken(w, "rename user", err)
		return
	}
	http.Redirect(w, r, "/account?done=account", http.StatusSeeOther)
}

func (s *Server) uiSavePassword(w http.ResponseWriter, r *http.Request) {
	u := s.me(w, r)
	if u == nil {
		return
	}
	key := "password " + strconv.FormatInt(u.ID, 10)
	if wait := s.attempts.blocked(key, time.Now()); wait > 0 {
		s.accountPage(w, r, http.StatusTooManyRequests, fmt.Sprintf("Too many wrong passwords. Try again in %d seconds.", int(wait.Seconds())+1))
		return
	}
	if !passwordOK(r.PostFormValue("old"), u.Password) {
		s.attempts.fail(key, time.Now())
		s.accountPage(w, r, 400, "The password you have now was not right. Nothing was changed.")
		return
	}
	password := r.PostFormValue("password")
	if err := checkPassword(password, u.Email); err != nil {
		s.accountPage(w, r, 400, err.Error())
		return
	}
	if err := s.Store.SetPassword(r.Context(), u.ID, hashPassword(password)); err != nil {
		s.broken(w, "password", err)
		return
	}
	if err := s.signIn(w, r, u, false); err != nil {
		s.broken(w, "sign in", err)
		return
	}
	http.Redirect(w, r, "/account?done=password", http.StatusSeeOther)
}

func (s *Server) uiEndSessions(w http.ResponseWriter, r *http.Request) {
	u := s.me(w, r)
	if u == nil {
		return
	}
	mine, _ := userSession(r)
	if _, err := s.Store.EndSessions(r.Context(), u.ID, mine); err != nil {
		s.broken(w, "sessions", err)
		return
	}
	http.Redirect(w, r, "/account?done=sessions", http.StatusSeeOther)
}

// uiSwitch goes to another workspace. The gate has looked at where the reader is now, not at where they want to go.
func (s *Server) uiSwitch(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if err == nil {
		var role store.Role
		if role, err = s.roleIn(r.Context(), accessOf(r), id); err == nil && role != "" {
			_, err = s.Store.GetWorkspace(r.Context(), id)
		} else if err == nil {
			err = store.ErrNotFound
		}
	}
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	s.choose(w, r, id)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
