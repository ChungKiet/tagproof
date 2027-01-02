package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"tagproof/server/internal/pull"
	"tagproof/server/internal/reconsvc"
	"tagproof/server/internal/store"
)

// Connecting the shop and GA4, so that nobody has to export files: a key is checked, the person sees which shop it
// opens, and only then it is used. Keys go in and never come out again.

// connectable are the sources that can be loaded without a file.
var connectable = map[string]string{"orders": store.KindShopify, "tracked-ga4": store.KindGA4}

func connectURL(projectID int64, slot string) string {
	return fmt.Sprintf("/projects/%d/recon/connect/%s", projectID, slot)
}

// connRow is a connection as the pages and the API show it.
type connRow struct {
	calendar                                  map[string]pull.LoadedDay
	Slot, Kind, Name, Account, Zone, Currency string
	Via                                       string // store.ViaKey, ViaGoogle, ViaInstall
	State                                     string // working | loading | waiting | needs_you | unused
	Message                                   string
	From, To                                  string
	Days                                      int
	Count                                     int
	Missing                                   []string // days that are not there
	Extra                                     []string
	Reach                                     int
	DoneAt, NextAt                            *time.Time
}

func (c connRow) Who() string {
	return map[string]string{store.KindShopify: "Shopify", store.KindGA4: "GA4"}[c.Kind]
}
func (c connRow) What() string {
	return map[string]string{store.KindShopify: "order", store.KindGA4: "purchase"}[c.Kind]
}

// Gaps tells the missing days in few words.
func (c connRow) Gaps() string {
	var parts []string
	for i := 0; i < len(c.Missing); {
		k := i
		for k+1 < len(c.Missing) && nextDay(c.Missing[k]) == c.Missing[k+1] {
			k++
		}
		if k == i {
			parts = append(parts, c.Missing[i])
		} else {
			parts = append(parts, c.Missing[i]+" to "+c.Missing[k])
		}
		i = k + 1
	}
	if len(parts) > 3 {
		return fmt.Sprintf("%s and %d more times", strings.Join(parts[:2], ", "), len(parts)-2)
	}
	return strings.Join(parts, ", ")
}

func nextDay(d string) string {
	t, err := time.Parse(time.DateOnly, d)
	if err != nil {
		return ""
	}
	return t.AddDate(0, 0, 1).Format(time.DateOnly)
}

func extraOf(c *store.Connection) (out []string) {
	_ = json.Unmarshal([]byte(c.Extra), &out)
	return out
}

func (s *Server) connRow(ctx context.Context, cfg *store.ReconConfig, c *store.Connection) (connRow, error) {
	f, err := pull.State(ctx, s.Store, c, time.Now())
	if err != nil {
		return connRow{}, err
	}
	row := connRow{calendar: f.Calendar, Slot: c.Slot, Kind: c.Kind, Via: c.Via, Name: c.Name, Account: c.Account, Zone: c.Zone, Currency: c.Currency, Message: c.Message, From: f.First, To: f.Last,
		Days: f.Loaded, Count: f.Count, Missing: f.Missing, Extra: extraOf(c), Reach: c.Reach, DoneAt: c.DoneAt, NextAt: c.NextAt}
	used := false
	for _, x := range cfg.Sources {
		used = used || x.Live && reconsvc.Slot(x) == c.Slot
	}
	switch {
	case !used:
		row.State = "unused"
	case c.RunningAt != nil || c.Asked:
		row.State = "loading"
	case pull.NeedsPerson(c.State):
		row.State = "needs_you"
	case c.State != store.SourceOK || len(f.Missing) > 0:
		row.State = "waiting"
	default:
		row.State = "working"
	}
	return row, nil
}

func (s *Server) connRows(ctx context.Context, cfg *store.ReconConfig) ([]connRow, error) {
	list, err := s.Store.Connections(ctx, cfg.ProjectID)
	if err != nil {
		return nil, err
	}
	var out []connRow
	for i := range list {
		row, err := s.connRow(ctx, cfg, &list[i])
		if err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, nil
}

// connectFor reads which connection a page is about.
func (s *Server) connectFor(w http.ResponseWriter, r *http.Request) (p *store.Project, slot, kind string) {
	if r.Method != http.MethodGet && !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return nil, "", ""
	}
	slot = r.PathValue("slot")
	kind, ok := connectable[slot]
	if !ok || s.Vault == nil || s.Dial == nil {
		http.NotFound(w, r)
		return nil, "", ""
	}
	return s.projectFor(w, r), slot, kind
}

func (s *Server) uiConnect(w http.ResponseWriter, r *http.Request) {
	p, slot, kind := s.connectFor(w, r)
	if p == nil {
		return
	}
	s.renderConnect(w, r, p, slot, kind, 200, "", nil)
}

func (s *Server) renderConnect(w http.ResponseWriter, r *http.Request, p *store.Project, slot, kind string, status int, formErr string, form map[string]string) {
	ctx := r.Context()
	oops := func(err error) bool {
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.Log.Error("connection page", "err", err)
			http.Error(w, "internal error", 500)
			return true
		}
		return false
	}
	cfg, err := s.reconConfig(ctx, p.ID)
	if oops(err) {
		return
	}
	who := connRow{Kind: kind}.Who()
	d := s.page(r, "Connect "+who+" · "+p.Name, "projects")
	d["Project"], d["Tab"], d["Slot"], d["Kind"], d["Who"], d["Error"], d["Form"], d["Base"] = p, "recon", slot, kind, who, formErr, form, connectURL(p.ID, slot)
	draft, err := s.Store.Connection(ctx, p.ID, slot, true)
	if oops(err) {
		return
	}
	have, err := s.Store.Connection(ctx, p.ID, slot, false)
	if oops(err) {
		return
	}
	if have != nil {
		row, err := s.connRow(ctx, cfg, have)
		if oops(err) {
			return
		}
		d["Have"] = row
		if row.State == "loading" && draft == nil && formErr == "" {
			d["SoftRefresh"] = 5
		}
	}
	if draft != nil {
		d["Draft"] = connRow{Kind: kind, Via: draft.Via, Name: draft.Name, Account: draft.Account, Zone: draft.Zone, Currency: draft.Currency, Reach: draft.Reach, Count: draft.Recent, Extra: extraOf(draft)}
		d["DraftID"] = draft.ID
		d["Other"] = have != nil && (have.Account != draft.Account || have.Zone != draft.Zone)
	}
	for _, x := range cfg.Sources {
		if reconsvc.Slot(x) == slot && !x.Live {
			d["Replaces"] = x
		}
	}
	if kind == store.KindGA4 && s.GoogleApp != nil {
		d["Google"] = s.GoogleApp
		if draft == nil || r.URL.Query().Get("choose") != "" {
			if f, _, list := s.signIn4(r, p.ID); f != nil {
				d["Choices"] = accounts(list)
				delete(d, "Draft")
			}
		} else if f, _, _ := s.signIn4(r, p.ID); f != nil {
			d["CanChoose"] = true
		}
	}
	if kind == store.KindShopify {
		d["ShopApp"] = s.Shops != nil
		if have != nil && have.Via == store.ViaInstall {
			if d["DataRequests"], err = s.Store.DataRequests(ctx, have.Account); oops(err) {
				return
			}
		}
	}
	s.renderCode(w, status, "recon-connect", d)
}

// account is one of Google Analytics with its properties, for the list to choose from.
type account struct {
	Name       string
	Properties []pull.Property
}

func accounts(list []pull.Property) (out []account) {
	for _, p := range list {
		if len(out) == 0 || out[len(out)-1].Name != p.Account {
			out = append(out, account{Name: p.Account})
		}
		out[len(out)-1].Properties = append(out[len(out)-1].Properties, p)
	}
	return out
}

const maxKeyFile = 64 << 10

// uiConnectCheck tries a key and keeps it, sealed, until the person has seen what it opens.
func (s *Server) uiConnectCheck(w http.ResponseWriter, r *http.Request) {
	p, slot, kind := s.connectFor(w, r)
	if p == nil {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2*maxKeyFile)
	if err := r.ParseMultipartForm(maxKeyFile); err != nil && !errors.Is(err, http.ErrNotMultipart) {
		s.renderConnect(w, r, p, slot, kind, 400, "The file is too large for a key file.", nil)
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	form := map[string]string{"account": strings.TrimSpace(r.PostFormValue("account")), "client_id": strings.TrimSpace(r.PostFormValue("client_id"))}
	account, secret, err := readKey(r, kind, form)
	if err != nil {
		s.renderConnect(w, r, p, slot, kind, 422, sentence(err.Error())+".", form)
		return
	}
	if err := s.draft(r, p, slot, kind, store.ViaKey, account, secret, ""); err != nil {
		s.draftFailed(w, r, p, slot, kind, err, form)
		return
	}
	http.Redirect(w, r, connectURL(p.ID, slot), http.StatusSeeOther)
}

// readKey reads the form of a connection.
func readKey(r *http.Request, kind string, form map[string]string) (account string, secret []byte, err error) {
	if kind == store.KindShopify {
		if account, err = pull.ShopAddress(form["account"]); err != nil {
			return "", nil, err
		}
		key := pull.ShopifySecret{ID: form["client_id"], Secret: strings.TrimSpace(r.PostFormValue("client_secret"))}
		if key.ID == "" || key.Secret == "" {
			return "", nil, errors.New("the client ID and the client secret are both needed")
		}
		secret, err = json.Marshal(key)
		return account, secret, err
	}
	if account, err = pull.PropertyNumber(form["account"]); err != nil {
		return "", nil, err
	}
	f, _, err := r.FormFile("key")
	if err != nil {
		return "", nil, errors.New("choose the key file of the service account, it ends in .json")
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxKeyFile))
	if err != nil {
		return "", nil, errors.New("the key file could not be read")
	}
	key, err := pull.ReadGoogleKey(b)
	if err != nil {
		return "", nil, err
	}
	secret, err = json.Marshal(key)
	return account, secret, err
}

// useLive makes the connection the source of its slot. A file that was there goes.
func (s *Server) useLive(ctx context.Context, projectID int64, slot string, then func() error) error {
	s.sources.Lock()
	defer s.sources.Unlock()
	cfg, err := s.reconConfig(ctx, projectID)
	if err != nil {
		return err
	}
	src, err := slotOf(slot)
	if err != nil {
		return err
	}
	src = sourceIn(cfg, src)
	src.Live = true
	setSource(cfg, src)
	if err := s.saveRecon(ctx, cfg); err != nil {
		return err
	}
	return then()
}

func (s *Server) uiConnectConfirm(w http.ResponseWriter, r *http.Request) {
	p, slot, _ := s.connectFor(w, r)
	if p == nil {
		return
	}
	id, _ := strconv.ParseInt(r.PostFormValue("id"), 10, 64)
	d, err := s.Store.Connection(r.Context(), p.ID, slot, true)
	if err != nil || d.ID != id { // it waited too long, or another one was checked in another window
		http.Redirect(w, r, connectURL(p.ID, slot)+"?done=connect-again", http.StatusSeeOther)
		return
	}
	was := s.googleKeyOf(s.connection(r, p.ID, slot))
	err = s.useLive(r.Context(), p.ID, slot, func() error { return s.Store.ConfirmDraft(r.Context(), p.ID, slot, id) })
	if err == nil {
		s.forgetSignIns(r.Context(), p.ID)
		if d.Via != store.ViaGoogle { // a key file took the place of a sign-in
			s.revoke(r.Context(), was)
		}
	}
	s.connectDone(w, r, p, slot, "connected", err)
}

func (s *Server) connectDone(w http.ResponseWriter, r *http.Request, p *store.Project, slot, done string, err error) {
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.Log.Error("connection not changed", "project", p.ID, "source", slot, "err", err)
		http.Error(w, "internal error", 500)
		return
	}
	http.Redirect(w, r, connectURL(p.ID, slot)+"?done="+done, http.StatusSeeOther)
}

// connection is the one in use, nil if there is none.
func (s *Server) connection(r *http.Request, projectID int64, slot string) *store.Connection {
	c, err := s.Store.Connection(r.Context(), projectID, slot, false)
	if err != nil {
		return nil
	}
	return c
}

func (s *Server) uiConnectCancel(w http.ResponseWriter, r *http.Request) {
	p, slot, _ := s.connectFor(w, r)
	if p == nil {
		return
	}
	draft, _ := s.Store.Connection(r.Context(), p.ID, slot, true)
	key := s.googleKeyOf(draft)
	if _, waiting, _ := s.signIn4(r, p.ID); key.Refresh == "" {
		key = waiting
	}
	err := s.Store.DropConnection(r.Context(), p.ID, slot, true)
	s.forgetSignIns(r.Context(), p.ID)
	done := "connect-dropped"
	if key.Refresh != "" && !s.revoke(r.Context(), key) {
		done = "connect-dropped-google"
	}
	s.connectDone(w, r, p, slot, done, err)
}

// uiConnectLoad loads at once, also after a file was used instead for a while.
func (s *Server) uiConnectLoad(w http.ResponseWriter, r *http.Request) {
	p, slot, _ := s.connectFor(w, r)
	if p == nil {
		return
	}
	if _, err := s.Store.Connection(r.Context(), p.ID, slot, false); err != nil {
		http.NotFound(w, r)
		return
	}
	s.connectDone(w, r, p, slot, "loading", s.useLive(r.Context(), p.ID, slot, func() error { return s.Store.AskConnection(r.Context(), p.ID, slot) }))
}

// uiDisconnect forgets the key and all that was loaded with it.
func (s *Server) uiDisconnect(w http.ResponseWriter, r *http.Request) {
	p, slot, _ := s.connectFor(w, r)
	if p == nil {
		return
	}
	key := s.googleKeyOf(s.connection(r, p.ID, slot))
	s.sources.Lock()
	defer s.sources.Unlock()
	cfg, err := s.reconConfig(r.Context(), p.ID)
	if err == nil {
		for _, x := range cfg.Sources {
			if x.Live && reconsvc.Slot(x) == slot {
				removeSource(cfg, slot)
				err = s.saveRecon(r.Context(), cfg)
				break
			}
		}
	}
	if err == nil {
		err = s.Store.DropConnection(r.Context(), p.ID, slot, false)
	}
	if e := s.Store.DropConnection(r.Context(), p.ID, slot, true); err == nil && !errors.Is(e, store.ErrNotFound) {
		err = e
	}
	s.forgetSignIns(r.Context(), p.ID)
	done := "disconnected"
	if key.Refresh != "" && (err == nil || errors.Is(err, store.ErrNotFound)) {
		if done = "disconnected-revoked"; !s.revoke(r.Context(), key) {
			done = "disconnected-google"
		}
	}
	s.connectDone(w, r, p, slot, done, err)
}

// connView is a connection in the JSON API.
type connView struct {
	Source   string     `json:"source"`
	Kind     string     `json:"kind"`
	Account  string     `json:"account"`
	State    string     `json:"state"`
	Message  string     `json:"message,omitempty"`
	Days     [2]string  `json:"days,omitzero"`
	Missing  []string   `json:"days_missing,omitempty"`
	Count    int        `json:"count"`
	LoadedAt *time.Time `json:"loaded_at,omitempty"`
	NextAt   *time.Time `json:"next_load_at,omitempty"`
}

func (s *Server) connViews(ctx context.Context, cfg *store.ReconConfig) ([]connView, error) {
	rows, err := s.connRows(ctx, cfg)
	var out []connView
	for _, c := range rows {
		out = append(out, connView{c.Slot, c.Kind, c.Account, c.State, c.Message, [2]string{c.From, c.To}, c.Missing, c.Count, c.DoneAt, c.NextAt})
	}
	return out, err
}
