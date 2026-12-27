package api

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"tagproof/server/internal/pull"
	"tagproof/server/internal/store"
)

// The app of this server at Shopify. An installation begins on the page of a project or in the shop itself; then the shop
// comes first and the project is chosen afterwards. See docs/connections.md.

// hasShopApp answers 404 on a server without an app.
func (s *Server) hasShopApp(w http.ResponseWriter, r *http.Request) bool {
	if s.Shops == nil || s.Vault == nil || s.Dial == nil {
		http.NotFound(w, r)
		return false
	}
	return true
}

func (s *Server) toShop(w http.ResponseWriter, r *http.Request, f *store.Flow) {
	state, err := s.begin(w, r, f)
	if err != nil {
		s.broken(w, "install the Shopify app", err)
		return
	}
	http.Redirect(w, r, s.Shops.App.AskURL(f.Shop, s.PublicURL+shopBack, state), http.StatusSeeOther)
}

// uiShopifyInstall begins on the page of a project.
func (s *Server) uiShopifyInstall(w http.ResponseWriter, r *http.Request) {
	p, slot, kind := s.connectFor(w, r)
	if p == nil || !s.hasShopApp(w, r) {
		return
	}
	if kind != store.KindShopify {
		http.NotFound(w, r)
		return
	}
	shop, err := pull.ShopAddress(r.PostFormValue("shop"))
	if err != nil {
		s.renderConnect(w, r, p, slot, kind, 422, sentence(err.Error())+".", map[string]string{"shop": strings.TrimSpace(r.PostFormValue("shop"))})
		return
	}
	s.toShop(w, r, &store.Flow{Kind: store.KindShopify, Workspace: p.WorkspaceID, Project: p.ID, Shop: shop})
}

// privacyPage says what this server stores. Google and Shopify want it, and so does everybody who connects something.
func (s *Server) privacyPage(w http.ResponseWriter, r *http.Request) {
	d := s.page(r, "What TagProof stores", "")
	d["Host"], d["Contact"], d["KeepDays"] = host(s.PublicURL), s.Contact, s.KeepDays
	s.render(w, "privacy", d)
}

// signedAge is how old an address that Shopify signed may be.
const signedAge = 10 * time.Minute

func (s *Server) fromShopify(q url.Values) (shop string, ok bool) {
	at, err := strconv.ParseInt(q.Get("timestamp"), 10, 64)
	if err != nil || !s.Shops.App.Genuine(q) {
		return "", false
	}
	if age := time.Since(time.Unix(at, 0)); age > signedAge || age < -signedAge {
		return "", false
	}
	return pull.ShopFrom(q.Get("shop"))
}

func (s *Server) stopped(w http.ResponseWriter, r *http.Request, code int, head, text string) {
	d := s.page(r, head, "")
	d["Head"], d["Text"] = head, text
	s.renderCode(w, code, "stopped", d)
}

// shopOpen is the address of the app: Shopify sends people here after they click on it, installed or not.
func (s *Server) shopOpen(w http.ResponseWriter, r *http.Request) {
	if !s.hasShopApp(w, r) {
		return
	}
	shop, ok := s.fromShopify(r.URL.Query())
	if !ok {
		s.stopped(w, r, http.StatusBadRequest, "Open TagProof from your shop", "This address works only when Shopify opens it. In the admin of your shop choose Apps, then TagProof.")
		return
	}
	x, err := s.Store.GetShop(r.Context(), shop)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.broken(w, "open the Shopify app", err)
		return
	}
	// Installed means that the key still works. If the app was removed and installed again before anybody noticed, the
	// owner of the shop has to be asked again, at once.
	if err == nil && x.GoneAt == nil {
		_, _, err := s.Shops.Token(r.Context(), shop, x.Workspace, "")
		if err == nil {
			err = s.shopAnswers(r, shop, x.Workspace)
		}
		var f *pull.Fault
		if !errors.As(err, &f) || !pull.NeedsPerson(f.Kind) {
			s.offer(w, r, shop)
			return
		}
	}
	s.toShop(w, r, &store.Flow{Kind: store.KindShopify, Shop: shop})
}

func (s *Server) shopAnswers(r *http.Request, shop string, workspace int64) error {
	secret, _ := json.Marshal(pull.ShopifySecret{Workspace: workspace})
	if workspace == 0 {
		return nil // Token looked at its age, and nothing uses it yet
	}
	src, err := s.Dial(store.KindShopify, shop, secret)
	if err == nil {
		_, err = src.About(r.Context())
	}
	return err
}

// offer lets this browser say for which project the shop is.
func (s *Server) offer(w http.ResponseWriter, r *http.Request, shop string) {
	claim := rand.Text()
	if err := s.Store.OfferShop(r.Context(), shop, hashed(claim), time.Now().Add(claimTime)); err != nil {
		s.broken(w, "open the Shopify app", err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: claimCookie, Value: claim, Path: "/shopify", MaxAge: int(claimTime.Seconds()), HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.secure(r)})
	http.Redirect(w, r, "/shopify/link", http.StatusSeeOther)
}

const claimCookie = "tagproof_shop"

// shopBackPage is where the shop sends its owner to after they agreed.
func (s *Server) shopBackPage(w http.ResponseWriter, r *http.Request) {
	if !s.hasShopApp(w, r) {
		return
	}
	q := r.URL.Query()
	shop, ok := s.fromShopify(q)
	if !ok {
		s.staleSignIn(w, r)
		return
	}
	f, err := s.Store.TakeFlow(r.Context(), store.KindShopify, hashed(q.Get("state")), time.Now().Add(-flowTime))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.broken(w, "install the Shopify app", err)
		return
	}
	if err != nil || !same(f.Browser, browserOf(r)) || f.Shop != shop {
		s.staleSignIn(w, r)
		return
	}
	var p *store.Project
	if f.Workspace != 0 { // it began on a page of ours: the person must still be there, and still own it
		a := s.signedIn(r)
		if a == nil {
			s.staleSignIn(w, r)
			return
		}
		r = r.WithContext(withAccess(r.Context(), a))
		if r, p = s.inFlow(r, f); p == nil || f.User != userOf(r) {
			s.staleSignIn(w, r)
			return
		}
		// Before the code is used: new keys could end those of the workspace that has the shop.
		if x, err := s.Store.GetShop(r.Context(), shop); err == nil && x.GoneAt == nil && x.Workspace != 0 && x.Workspace != f.Workspace {
			s.renderConnect(w, r, p, "orders", store.KindShopify, 422, "This shop is connected in another workspace of this server. Disconnect it there first, or remove the app in the shop and install it again.", nil)
			return
		}
	}
	key, err := s.Shops.App.Exchange(r.Context(), shop, q.Get("code"))
	if err != nil {
		if p == nil {
			s.stopped(w, r, http.StatusUnprocessableEntity, "The app is not connected", faultText(err))
		} else {
			s.renderConnect(w, r, p, "orders", store.KindShopify, 422, faultText(err), nil)
		}
		return
	}
	if err := s.Shops.Save(r.Context(), shop, key, time.Now()); err != nil {
		s.broken(w, "install the Shopify app", err)
		return
	}
	if p == nil {
		s.offer(w, r, shop)
		return
	}
	s.linkShop(w, r, p, shop)
}

// linkShop gives a shop to a project. As with every connection, a person then sees what it opens and confirms.
func (s *Server) linkShop(w http.ResponseWriter, r *http.Request, p *store.Project, shop string) {
	const slot = "orders"
	err := s.Shops.Claim(r.Context(), shop, p.WorkspaceID)
	if errors.Is(err, store.ErrOtherWorkspace) {
		s.renderConnect(w, r, p, slot, store.KindShopify, 422, "This shop is connected in another workspace of this server. Disconnect it there first, or remove the app in the shop and install it again.", nil)
		return
	}
	if err != nil {
		s.broken(w, "connect the shop", err)
		return
	}
	secret, _ := json.Marshal(pull.ShopifySecret{Workspace: p.WorkspaceID})
	if err := s.draft(r, p, slot, store.KindShopify, store.ViaInstall, shop, secret, ""); err != nil {
		s.draftFailed(w, r, p, slot, store.KindShopify, err, nil)
		return
	}
	http.Redirect(w, r, connectURL(p.ID, slot), http.StatusSeeOther)
}

func (s *Server) claimed(r *http.Request) *store.Shop {
	c, err := r.Cookie(claimCookie)
	if err != nil {
		return nil
	}
	x, err := s.Store.ClaimedShop(r.Context(), hashed(c.Value), time.Now())
	if err != nil {
		return nil
	}
	return x
}

// uiShopLink asks for which project a shop is that installed the app from Shopify.
func (s *Server) uiShopLink(w http.ResponseWriter, r *http.Request) {
	if !s.hasShopApp(w, r) {
		return
	}
	s.renderShopLink(w, r, http.StatusOK, "")
}

func (s *Server) renderShopLink(w http.ResponseWriter, r *http.Request, code int, msg string) {
	d := s.page(r, "Connect your shop", "projects")
	linked := map[int64]bool{}
	d["Error"], d["Linked"] = msg, linked
	if x := s.claimed(r); x != nil {
		d["Shop"] = x.Shop
		d["Elsewhere"] = x.Workspace != 0 && x.Workspace != accessOf(r).Workspace.ID
		if x.Workspace == accessOf(r).Workspace.ID {
			list, err := s.Store.ShopConnections(r.Context(), x.Shop)
			if err != nil {
				s.broken(w, "connect the shop", err)
				return
			}
			for _, c := range list {
				linked[c.ProjectID] = true
			}
		}
	}
	list, err := s.Store.ListProjects(r.Context())
	if err != nil {
		s.broken(w, "connect the shop", err)
		return
	}
	d["Projects"] = list
	s.renderCode(w, code, "shop-link", d)
}

func (s *Server) uiShopLinkPost(w http.ResponseWriter, r *http.Request) {
	if !s.hasShopApp(w, r) {
		return
	}
	x := s.claimed(r)
	if x == nil {
		s.renderShopLink(w, r, http.StatusUnprocessableEntity, "")
		return
	}
	id, _ := strconv.ParseInt(r.PostFormValue("project"), 10, 64)
	p, err := s.Store.GetProject(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.renderShopLink(w, r, http.StatusUnprocessableEntity, "Choose one of your projects.")
		return
	}
	if err != nil {
		s.broken(w, "connect the shop", err)
		return
	}
	s.linkShop(w, r, p, x.Shop)
}

// maxHook is more than Shopify sends about one customer.
const maxHook = 1 << 20

// shopHook takes what Shopify sends. It only writes it down, because Shopify waits five seconds at most and sends
// everything again that is not answered; the work is done by pull.Shops.
func (s *Server) shopHook(w http.ResponseWriter, r *http.Request) {
	if s.Shops == nil {
		http.NotFound(w, r)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxHook))
	if err != nil {
		http.Error(w, "too large", http.StatusRequestEntityTooLarge)
		return
	}
	if !s.Shops.App.Signed(body, r.Header.Get("X-Shopify-Hmac-Sha256")) {
		http.Error(w, "not signed by Shopify", http.StatusUnauthorized)
		return
	}
	topic := strings.ToLower(r.Header.Get("X-Shopify-Topic"))
	if !slices.Contains([]string{pull.TopicRemoved, pull.TopicAsk, pull.TopicForget, pull.TopicShop}, topic) {
		w.WriteHeader(http.StatusOK) // nothing TagProof asked for
		return
	}
	var in struct {
		Domain    string        `json:"shop_domain"`
		Permanent string        `json:"myshopify_domain"`
		Asked     []json.Number `json:"orders_requested"`
		Redact    []json.Number `json:"orders_to_redact"`
		Request   struct {
			ID json.Number `json:"id"`
		} `json:"data_request"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		http.Error(w, "not readable", http.StatusBadRequest)
		return
	}
	// The signature covers the body and not the headers, so the shop in the body counts.
	shop, ok := pull.ShopFrom(r.Header.Get("X-Shopify-Shop-Domain"))
	for _, d := range []string{in.Domain, in.Permanent} {
		if d != "" {
			ok = ok && strings.EqualFold(d, shop)
		}
	}
	if !ok {
		http.Error(w, "no such shop", http.StatusBadRequest)
		return
	}
	e := &store.ShopEvent{ID: r.Header.Get("X-Shopify-Webhook-Id"), Topic: topic, Shop: shop, Request: in.Request.ID.String(), SentAt: time.Now()}
	if e.ID == "" || len(e.ID) > 200 {
		e.ID = hashed(topic + "\x00" + string(body))
	}
	if t, err := time.Parse(time.RFC3339, r.Header.Get("X-Shopify-Triggered-At")); err == nil && t.Before(e.SentAt) {
		e.SentAt = t
	}
	for _, n := range append(in.Asked, in.Redact...) {
		e.Orders = append(e.Orders, n.String())
	}
	if err := s.Store.AddShopEvent(r.Context(), e); err != nil {
		s.Log.Error("webhook of Shopify", "err", err)
		http.Error(w, "try again", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}
