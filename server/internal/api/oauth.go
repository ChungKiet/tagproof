package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"tagproof/server/internal/pull"
	"tagproof/server/internal/store"
)

// Connecting without a key made by hand. A person is sent to Google or to the shop, agrees there and comes back. What
// comes back counts once, for ten minutes, in the browser it began in, and for the person who began it.

const (
	flowCookie = "tagproof_oauth"
	flowTime   = 10 * time.Minute
	choiceTime = 30 * time.Minute // to choose a property after the sign-in
	googleBack = "/oauth/google/back"
	shopBack   = "/shopify/back"
	claimTime  = time.Hour
)

// hashed is what is stored of something only a browser holds.
func hashed(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// begin remembers who goes to the other side, and gives back the state to send along.
func (s *Server) begin(w http.ResponseWriter, r *http.Request, f *store.Flow) (state string, err error) {
	state = rand.Text()
	browser := ""
	if c, err := r.Cookie(flowCookie); err == nil && len(c.Value) >= 26 { // two windows of one browser may be on their way
		browser = c.Value
	} else {
		browser = rand.Text()
	}
	f.Hash, f.Browser = hashed(state), hashed(browser)
	if a := accessOf(r); a != nil && a.User != nil {
		f.User = a.User.ID
	}
	if err := s.Store.SaveFlow(r.Context(), f); err != nil {
		return "", err
	}
	// Lax: the way back is a link from another site, and the cookie has to come along.
	http.SetCookie(w, &http.Cookie{Name: flowCookie, Value: browser, Path: "/", MaxAge: int(claimTime.Seconds()), HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.secure(r)})
	return state, nil
}

func browserOf(r *http.Request) string {
	if c, err := r.Cookie(flowCookie); err == nil {
		return hashed(c.Value)
	}
	return ""
}

func userOf(r *http.Request) int64 {
	if a := accessOf(r); a != nil && a.User != nil {
		return a.User.ID
	}
	return 0
}

// staleSignIn says that an answer belongs to nothing that began here.
func (s *Server) staleSignIn(w http.ResponseWriter, r *http.Request) {
	d := s.page(r, "Start again", "")
	d["Head"], d["Text"] = "This sign-in cannot go on", "It was already used, took longer than 10 minutes, or began in another browser. Nothing was connected. Open the project and start again."
	s.renderCode(w, http.StatusBadRequest, "stopped", d)
}

// ---------- Google ----------

func (s *Server) uiGoogleStart(w http.ResponseWriter, r *http.Request) {
	p, _, kind := s.connectFor(w, r)
	if p == nil {
		return
	}
	if s.GoogleApp == nil || kind != store.KindGA4 {
		http.NotFound(w, r)
		return
	}
	state, err := s.begin(w, r, &store.Flow{Kind: store.KindGA4, Workspace: p.WorkspaceID, Project: p.ID})
	if err != nil {
		s.broken(w, "sign in with Google", err)
		return
	}
	s.forgetSignIns(r.Context(), p.ID) // one that was left without a choice
	http.Redirect(w, r, s.GoogleApp.AskURL(s.PublicURL+googleBack, state), http.StatusSeeOther)
}

// uiGoogleBack is where Google sends a person to, whatever they answered.
func (s *Server) uiGoogleBack(w http.ResponseWriter, r *http.Request) {
	if s.GoogleApp == nil || s.Vault == nil {
		http.NotFound(w, r)
		return
	}
	q := r.URL.Query()
	// The page is for nobody's workspace: the sign-in knows its own, and the role is asked for there.
	ctx := context.WithoutCancel(r.Context())
	f, err := s.Store.TakeFlow(ctx, store.KindGA4, hashed(q.Get("state")), time.Now().Add(-flowTime))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.broken(w, "sign in with Google", err)
		return
	}
	if err != nil || !same(f.Browser, browserOf(r)) || f.User != userOf(r) {
		s.staleSignIn(w, r)
		return
	}
	r, p := s.inFlow(r, f)
	if p == nil {
		s.staleSignIn(w, r)
		return
	}
	const slot = "tracked-ga4"
	fail := func(text string) { s.renderConnect(w, r, p, slot, store.KindGA4, 422, text, nil) }
	if e := q.Get("error"); e != "" {
		text := "Google did not let you go on (" + clip(e, 60) + "). Try again, or use a key file."
		if e == "access_denied" {
			text = "You did not allow the access, so nothing was connected. You can sign in again at any time, or use a key file or a file import instead."
		}
		fail(text)
		return
	}
	call, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	key, err := s.GoogleApp.Exchange(call, q.Get("code"), s.PublicURL+googleBack)
	var list []pull.Property
	if err == nil {
		if list, err = s.GoogleApp.Properties(call, key); err != nil {
			s.revoke(r.Context(), key)
		}
	}
	if err != nil {
		fail(faultText(err))
		return
	}
	secret, _ := json.Marshal(key)
	choices, _ := json.Marshal(list)
	f.Hash = hashed(rand.Text())
	f.Secret, f.Choices = s.Vault.Seal(secret, "sign-in/"+f.Hash), string(choices)
	if err := s.Store.SaveFlow(r.Context(), f); err != nil {
		s.broken(w, "sign in with Google", err)
		return
	}
	http.Redirect(w, r, connectURL(p.ID, slot)+"?choose=1", http.StatusSeeOther)
}

// inFlow puts a request into the workspace its sign-in began in, if the caller still owns it. The project is nil if not.
func (s *Server) inFlow(r *http.Request, f *store.Flow) (*http.Request, *store.Project) {
	a := accessOf(r)
	role, err := s.roleIn(r.Context(), a, f.Workspace)
	if err != nil || !role.Can(owner) {
		return r, nil
	}
	ws, err := s.Store.GetWorkspace(r.Context(), f.Workspace)
	if err != nil {
		return r, nil
	}
	here := *a
	here.Role, here.Workspace = role, ws
	r = r.WithContext(context.WithValue(store.In(r.Context(), ws.ID), accessKey{}, &here))
	p, err := s.Store.GetProject(r.Context(), f.Project)
	if err != nil {
		return r, nil
	}
	return r, p
}

func faultText(err error) string {
	var f *pull.Fault
	if errors.As(err, &f) {
		return f.Text
	}
	return "It took too long to answer. Try again."
}

// uiGoogleChoose checks the property a person chose. It is one of their list, so a number typed into the form is not enough.
func (s *Server) uiGoogleChoose(w http.ResponseWriter, r *http.Request) {
	p, slot, kind := s.connectFor(w, r)
	if p == nil {
		return
	}
	f, key, list := s.signIn4(r, p.ID)
	if f == nil || kind != store.KindGA4 {
		s.renderConnect(w, r, p, slot, kind, 422, "Your sign-in with Google is no longer kept. Sign in again.", nil)
		return
	}
	i := slices.IndexFunc(list, func(x pull.Property) bool { return x.ID == r.PostFormValue("property") })
	if i < 0 {
		s.renderConnect(w, r, p, slot, kind, 422, "Choose one of the properties in the list.", nil)
		return
	}
	secret, _ := json.Marshal(key)
	if err := s.draft(r, p, slot, kind, store.ViaGoogle, list[i].ID, secret, list[i].Name); err != nil {
		s.draftFailed(w, r, p, slot, kind, err, nil)
		return
	}
	http.Redirect(w, r, connectURL(p.ID, slot), http.StatusSeeOther)
}

// signIn4 is the sign-in with Google of the caller that waits for a property.
func (s *Server) signIn4(r *http.Request, project int64) (*store.Flow, pull.GoogleKey, []pull.Property) {
	var key pull.GoogleKey
	var list []pull.Property
	f, err := s.Store.OpenChoice(r.Context(), project, userOf(r), time.Now().Add(-choiceTime))
	if err != nil || s.GoogleApp == nil {
		return nil, key, nil
	}
	b, err := s.Vault.Open(f.Secret, "sign-in/"+f.Hash)
	if err != nil || json.Unmarshal(b, &key) != nil || json.Unmarshal([]byte(f.Choices), &list) != nil {
		return nil, key, nil
	}
	return f, key, list
}

// forgetSignIns drops what waits for a choice. The access at Google ends too if nothing else of this server needs it.
func (s *Server) forgetSignIns(ctx context.Context, project int64) {
	if _, err := s.Store.DropChoices(ctx, project); err != nil {
		s.Log.Error("sign-ins not forgotten", "err", err)
	}
}

// revoke gives the access back at Google, unless another connection may stand on it: Google ends all that a person ever
// allowed this app, and who that person is TagProof does not know. It says whether it is over.
func (s *Server) revoke(ctx context.Context, key pull.GoogleKey) bool {
	if s.GoogleApp == nil || key.Refresh == "" {
		return false
	}
	if others, err := s.Store.OthersVia(ctx, store.ViaGoogle); err != nil || others {
		return false
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	if err := s.GoogleApp.Revoke(ctx, key); err != nil {
		s.Log.Warn("access not given back to Google", "err", err)
		return false
	}
	return true
}

// googleKeyOf reads the key of a connection that a person signed in for.
func (s *Server) googleKeyOf(c *store.Connection) (key pull.GoogleKey) {
	if c != nil && c.Via == store.ViaGoogle {
		if b, err := s.Vault.Open(c.Secret, pull.Owner(c.ProjectID, c.Slot)); err == nil {
			_ = json.Unmarshal(b, &key)
		}
	}
	return key
}

// ---------- what both and the keys made by hand share ----------

var errNotKept = errors.New("connection not kept")

// draft tries a key and keeps it, sealed, until the person has seen what it opens.
func (s *Server) draft(r *http.Request, p *store.Project, slot, kind, via, account string, secret []byte, name string) error {
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	src, err := s.Dial(kind, account, secret)
	if err != nil {
		return err
	}
	about, err := src.About(ctx)
	if err == nil {
		err = src.Try(ctx)
	}
	if err != nil {
		return err
	}
	extra := ""
	if len(about.Extra) > 0 {
		b, _ := json.Marshal(about.Extra)
		extra = string(b)
	}
	c := &store.Connection{ProjectID: p.ID, Slot: slot, Kind: kind, Via: via, Account: account, Secret: s.Vault.Seal(secret, pull.Owner(p.ID, slot)),
		Name: about.Name, Zone: about.Zone, Currency: about.Currency, Reach: about.Reach, Extra: extra, Recent: about.Recent}
	if name != "" {
		c.Name = name
	}
	if err := s.Store.SaveDraft(r.Context(), c); err != nil {
		return errors.Join(errNotKept, err)
	}
	return nil
}

func (s *Server) draftFailed(w http.ResponseWriter, r *http.Request, p *store.Project, slot, kind string, err error, form map[string]string) {
	if errors.Is(err, errNotKept) {
		s.broken(w, "connection not kept", err)
		return
	}
	s.renderConnect(w, r, p, slot, kind, 422, faultText(err), form)
}
