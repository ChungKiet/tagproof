package pull

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Two ways to connect without making a key by hand: a person signs in with Google, or installs the app of this server in
// the shop. Both need an app that whoever runs the server registered. See docs/connections.md.

// ---------- Google ----------

// What Google has decided about the app of this server. TagProof cannot ask, so whoever runs it says so.
const (
	GoogleTesting    = "testing"    // only people on the test list, and access ends after 7 days
	GoogleUnverified = "unverified" // published, with a warning in front
	GoogleVerified   = "verified"
)

type GoogleApp struct {
	ID, Secret string
	Status     string
	Base       string // for tests; empty: Google
	Sleep      func(context.Context, time.Duration) error
}

func (g *GoogleApp) at(real, path string) string {
	if g.Base != "" {
		return g.Base + path
	}
	return real + path
}

// AskURL is where a person agrees. Google asks every time (consent), because it gives a lasting key only then.
func (g *GoogleApp) AskURL(back, state string) string {
	return g.at("https://accounts.google.com", "/o/oauth2/v2/auth") + "?" + url.Values{
		"client_id": {g.ID}, "redirect_uri": {back}, "response_type": {"code"}, "scope": {googleScope},
		"access_type": {"offline"}, "prompt": {"consent"}, "state": {state},
	}.Encode()
}

type googleGrant struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Scope   string `json:"scope"`
	ID      string `json:"id_token"`
	Error   string `json:"error"`
}

func (g *GoogleApp) token(ctx context.Context, w web, form url.Values) (googleGrant, error) {
	form.Set("client_id", g.ID)
	form.Set("client_secret", g.Secret)
	var got googleGrant
	a, err := w.post(ctx, "Google", g.at("https://oauth2.googleapis.com", "/token"), formType, []byte(form.Encode()), nil)
	if err != nil {
		return got, err
	}
	_ = json.Unmarshal(a.body, &got)
	switch {
	case a.status == http.StatusOK && got.Access != "":
		return got, nil
	case a.status == http.StatusTooManyRequests:
		return got, &Fault{Kind: Busy, Text: "Google asks to wait before signing in again.", After: retryAfter(a.header, 15*time.Minute)}
	case got.Error == "invalid_grant":
		return got, g.ended()
	case got.Error == "invalid_client", got.Error == "unauthorized_client":
		return got, fault(Refused, "Google does not accept the app of this TagProof server. Whoever runs the server has to look at its Google client ID and secret.")
	}
	return got, fault(Unusable, "Google answered: %s", said(got.Error+" (HTTP "+strconv.Itoa(a.status)+")"))
}

func (g *GoogleApp) ended() *Fault {
	text := "Google no longer accepts this sign-in. The access was taken back, or it ended. Sign in with Google again."
	if g.Status == GoogleTesting {
		text += " While the app of this server is in Google's test phase, that happens every 7 days."
	}
	return fault(Refused, "%s", text)
}

// Exchange turns the code Google sent back into a lasting key.
func (g *GoogleApp) Exchange(ctx context.Context, code, back string) (GoogleKey, error) {
	got, err := g.token(ctx, newWeb(g.Sleep), url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {back}})
	if f, ok := kindOf(err); ok && got.Error == "invalid_grant" {
		f.Text = "This sign-in was already used or took too long. Start again."
	}
	if err != nil {
		return GoogleKey{}, err
	}
	// A person can leave the box of a permission empty and still go on.
	if !slices.Contains(strings.Fields(got.Scope), googleScope) {
		return GoogleKey{}, fault(NoAccess, "You signed in, but did not allow TagProof to see your Google Analytics data. Sign in again and tick that box: it is the only permission TagProof asks for.")
	}
	if got.Refresh == "" {
		return GoogleKey{}, fault(Unusable, "Google gave access for one hour only. Take TagProof out of the list at myaccount.google.com/connections and sign in again.")
	}
	return GoogleKey{Refresh: got.Refresh}, nil
}

// Property is one that a person can read, with the account it is in.
type Property struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Account string `json:"account"`
}

// Properties lists what the person who signed in may read, as Google orders it.
func (g *GoogleApp) Properties(ctx context.Context, key GoogleKey) ([]Property, error) {
	w := newWeb(g.Sleep)
	got, err := g.token(ctx, w, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {key.Refresh}})
	if err != nil {
		return nil, err
	}
	out, page := []Property{}, ""
	for range 50 {
		q := url.Values{"pageSize": {"200"}}
		if page != "" {
			q.Set("pageToken", page)
		}
		a, err := w.send(ctx, http.MethodGet, "Google Analytics", g.at("https://analyticsadmin.googleapis.com", "/v1beta/accountSummaries")+"?"+q.Encode(), "", nil, map[string]string{"Authorization": "Bearer " + got.Access})
		if err != nil {
			return nil, err
		}
		if a.status != http.StatusOK {
			switch message, off := googleSays(a.body); {
			case off:
				return nil, fault(NoAccess, "The Google Analytics Admin API is not switched on in the Google Cloud project of this server. Whoever runs the server has to enable it.")
			case a.status == http.StatusTooManyRequests:
				return nil, &Fault{Kind: Busy, Text: "Google Analytics asks to wait. Try again in a few minutes.", After: 15 * time.Minute}
			case a.status == http.StatusUnauthorized, a.status == http.StatusForbidden:
				return nil, fault(NoAccess, "This Google account may not list its Google Analytics properties.")
			default:
				return nil, fault(Unusable, "Google Analytics answered: %s", said(message+" (HTTP "+strconv.Itoa(a.status)+")"))
			}
		}
		var list struct {
			Accounts []struct {
				Name       string `json:"displayName"`
				Properties []struct {
					Property string `json:"property"`
					Name     string `json:"displayName"`
				} `json:"propertySummaries"`
			} `json:"accountSummaries"`
			Next string `json:"nextPageToken"`
		}
		if err := json.Unmarshal(a.body, &list); err != nil {
			return nil, fault(Unusable, "Google Analytics gave an answer that cannot be read.")
		}
		for _, acc := range list.Accounts {
			for _, p := range acc.Properties {
				if id, err := PropertyNumber(p.Property); err == nil {
					out = append(out, Property{id, said(p.Name), said(acc.Name)})
				}
			}
		}
		if page = list.Next; page == "" {
			break
		}
	}
	if len(out) == 0 {
		return nil, fault(NoAccess, "This Google account sees no Google Analytics property. Sign in with the account you use for Google Analytics, or ask for access as a Viewer: Google Analytics, Admin, Property access management.")
	}
	return out, nil
}

// Revoke ends the access at Google. It ends everything this person ever allowed the app of this server.
func (g *GoogleApp) Revoke(ctx context.Context, key GoogleKey) error {
	a, err := newWeb(g.Sleep).post(ctx, "Google", g.at("https://oauth2.googleapis.com", "/revoke"), formType, []byte(url.Values{"token": {key.Refresh}}.Encode()), nil)
	if err != nil {
		return err
	}
	if a.status != http.StatusOK && !strings.Contains(string(a.body), "invalid_token") { // that one opens nothing already
		return fault(Unusable, "Google did not take the access back (HTTP %d).", a.status)
	}
	return nil
}

// googleSays reads an error of Google, and whether it is that an interface is switched off.
func googleSays(body []byte) (message string, off bool) {
	var got struct {
		Error struct {
			Message string `json:"message"`
			Details []struct {
				Reason string `json:"reason"`
			} `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &got)
	for _, d := range got.Error.Details {
		off = off || d.Reason == "SERVICE_DISABLED"
	}
	return got.Error.Message, off
}

// ---------- Shopify ----------

type ShopifyApp struct {
	ID, Secret string
	Scopes     []string // what it asks for: read_orders, and read_all_orders if Shopify allowed it
	Base       string   // for tests; empty: the shop
	Sleep      func(context.Context, time.Duration) error
}

func (s *ShopifyApp) at(shop, path string) string { return cmp.Or(s.Base, "https://"+shop) + path }

// AskURL is where the owner of a shop agrees.
func (s *ShopifyApp) AskURL(shop, back, state string) string {
	return s.at(shop, "/admin/oauth/authorize") + "?" + url.Values{"client_id": {s.ID}, "scope": {strings.Join(s.Scopes, ",")}, "redirect_uri": {back}, "state": {state}}.Encode()
}

// Genuine says whether Shopify wrote the address somebody came with: only it and this server know the secret.
func (s *ShopifyApp) Genuine(q url.Values) bool {
	given, err := hex.DecodeString(q.Get("hmac"))
	if err != nil || len(given) == 0 {
		return false
	}
	var parts []string
	for k, v := range q {
		if k == "hmac" {
			continue
		}
		if len(v) != 1 { // the same name twice: which one was signed cannot be told
			return false
		}
		parts = append(parts, k+"="+v[0])
	}
	slices.Sort(parts)
	return hmac.Equal(given, s.sum([]byte(strings.Join(parts, "&"))))
}

// Signed says whether Shopify sent this body.
func (s *ShopifyApp) Signed(body []byte, header string) bool {
	given, err := base64.StdEncoding.DecodeString(header)
	return err == nil && len(given) > 0 && hmac.Equal(given, s.sum(body))
}

func (s *ShopifyApp) sum(b []byte) []byte {
	m := hmac.New(sha256.New, []byte(s.Secret))
	m.Write(b)
	return m.Sum(nil)
}

// AppGone is said of a shop whose key ended.
const AppGone = "The app has no access to the shop any more. It was removed there, or the access ended. Install it again."

// ShopKey is what opens a shop in which the app is installed. The short key is renewed with the long one, which changes
// each time as well.
type ShopKey struct {
	Access  string    `json:"access"`
	Refresh string    `json:"refresh,omitempty"`
	Until   time.Time `json:"until,omitzero"` // zero: for as long as the app is installed
	Scopes  []string  `json:"scopes"`
}

func (s *ShopifyApp) token(ctx context.Context, shop string, body map[string]string) (ShopKey, error) {
	body["client_id"], body["client_secret"] = s.ID, s.Secret
	form := url.Values{}
	for k, v := range body {
		form.Set(k, v)
	}
	at := time.Now()
	a, err := newWeb(s.Sleep).post(ctx, "Shopify", s.at(shop, "/admin/oauth/access_token"), formType, []byte(form.Encode()), nil)
	if err != nil {
		return ShopKey{}, err
	}
	var got struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Seconds int    `json:"expires_in"`
		Scope   string `json:"scope"`
	}
	switch err := json.Unmarshal(a.body, &got); {
	case a.status == http.StatusTooManyRequests:
		return ShopKey{}, &Fault{Kind: Busy, Text: "Shopify asks to wait before signing in again.", After: retryAfter(a.header, 15*time.Minute)}
	case strings.Contains(string(a.body), "application_cannot_be_found"), strings.Contains(string(a.body), "invalid_client"):
		return ShopKey{}, fault(Refused, "Shopify does not accept the app of this TagProof server. Whoever runs the server has to look at its Shopify client ID and secret.")
	case a.status != http.StatusOK || err != nil || got.Access == "":
		return ShopKey{}, &Fault{Kind: Refused, Text: AppGone, Ended: true}
	}
	key := ShopKey{Access: got.Access, Refresh: got.Refresh, Scopes: scopeList(got.Scope)}
	if got.Seconds > 0 {
		key.Until = at.Add(time.Duration(got.Seconds) * time.Second)
	}
	return key, nil
}

func scopeList(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
}

// Exchange turns the code a shop sent back into keys, which end and have to be renewed.
func (s *ShopifyApp) Exchange(ctx context.Context, shop, code string) (ShopKey, error) {
	key, err := s.token(ctx, shop, map[string]string{"code": code, "expiring": "1"})
	if f, ok := kindOf(err); ok && f.Ended {
		f.Text = "Shopify did not accept this installation. It was already used or took too long. Start again."
	}
	if err != nil {
		return ShopKey{}, err
	}
	if !slices.Contains(key.Scopes, "read_orders") && !slices.Contains(key.Scopes, "write_orders") {
		return ShopKey{}, fault(NoAccess, "The app was installed without the permission to read orders. Install it again and agree to that permission.")
	}
	return key, nil
}

// Renew gets new keys for the long one.
func (s *ShopifyApp) Renew(ctx context.Context, shop string, was ShopKey) (ShopKey, error) {
	key, err := s.token(ctx, shop, map[string]string{"grant_type": "refresh_token", "refresh_token": was.Refresh})
	if err != nil {
		return ShopKey{}, err
	}
	if len(key.Scopes) == 0 {
		key.Scopes = was.Scopes
	}
	return key, nil
}

const formType = "application/x-www-form-urlencoded"

var reAnyShop = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]*\.myshopify\.com$`)

// ShopFrom reads the address of a shop from a request of Shopify. Nothing but such an address is ever called.
func ShopFrom(s string) (string, bool) {
	s = strings.ToLower(s)
	return s, reAnyShop.MatchString(s) && len(s) <= 120
}
