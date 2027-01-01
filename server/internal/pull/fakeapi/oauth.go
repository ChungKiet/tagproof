package fakeapi

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The pages on which a person agrees, and the keys that follow, as the documentation of Google and Shopify describes them.

const (
	AppID     = "fake-app"
	AppSecret = "fake-" + "app-" + "secret"
	Other     = "987654321" // a property without purchases

	analytics = "https://www.googleapis.com/auth/analytics.readonly"
)

type grant struct {
	back, scope string
	shop        string
	nonce       string
}

type oauth struct {
	codes   map[string]grant
	refresh map[string]string // a lasting key of Google to its scope
	renews  map[string]bool   // the long keys of the shop
	waiting string            // the long key that ends when the new one is used
	expiry  time.Duration

	NoProperties bool
	AdminOff     bool // the interface that lists the properties is not switched on
	AppScopes    string
	Exchanges    int
	Who          Who // who signs in to TagProof
}

// Who is a Google account.
type Who struct {
	Subject, Email string
	Unconfirmed    bool
	Change         func(map[string]any) // spoils what Google says about it
}

func newOauth() oauth {
	return oauth{codes: map[string]grant{}, refresh: map[string]string{}, renews: map[string]bool{}, AppScopes: "read_orders", expiry: time.Hour, Who: Who{Subject: "1001", Email: "ann@gmail.example"}}
}

// EndGoogle ends every sign-in with Google, as when a person takes the access back.
func (a *API) EndGoogle() { a.Set(func(a *API) { clear(a.refresh); clear(a.googleTokens) }) }

// GoogleKeys is how many sign-ins with Google still work.
func (a *API) GoogleKeys() (n int) { a.Set(func(a *API) { n = len(a.refresh) }); return n }

// Uninstall removes the app from the shop: all its keys end.
func (a *API) Uninstall() { a.Set(func(a *API) { clear(a.renews); clear(a.shopTokens) }) }

// Answer is what a person does on the page of the address: "allow", "deny", or "untick" the only box. It gives back where
// the browser goes then.
func (a *API) Answer(address, how string) (string, error) {
	u, err := url.Parse(address)
	if err != nil {
		return "", err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.answer(u.Path, u.Query(), how)
}

func (a *API) answer(path string, q url.Values, how string) (string, error) {
	if q.Get("client_id") != AppID || q.Get("state") == "" || q.Get("redirect_uri") == "" {
		return "", fmt.Errorf("not a request of the app: %v", q)
	}
	back, code := url.Values{"state": {q.Get("state")}}, "code-"+rand.Text()
	if path == "/admin/oauth/authorize" {
		if how != "allow" {
			return "", nil // Shopify keeps the person; nothing comes back
		}
		a.codes[code] = grant{back: q.Get("redirect_uri"), scope: q.Get("scope"), shop: Shop}
		back.Set("code", code)
		back.Set("shop", Shop)
		back.Set("host", "fake")
		return q.Get("redirect_uri") + "?" + Sign(back, time.Now()).Encode(), nil
	}
	if q.Get("scope") == "openid email" {
		if q.Get("response_type") != "code" || q.Get("nonce") == "" || q.Get("prompt") != "select_account" {
			return "", fmt.Errorf("not as documented: %v", q)
		}
		if how == "deny" {
			back.Set("error", "access_denied")
		} else {
			a.codes[code] = grant{back: q.Get("redirect_uri"), scope: "openid email", nonce: q.Get("nonce")}
			back.Set("code", code)
		}
		return q.Get("redirect_uri") + "?" + back.Encode(), nil
	}
	if q.Get("access_type") != "offline" || q.Get("prompt") != "consent" || q.Get("response_type") != "code" || q.Get("scope") != analytics {
		return "", fmt.Errorf("not as documented: %v", q)
	}
	switch how {
	case "deny":
		back.Set("error", "access_denied")
	default:
		scope := analytics
		if how == "untick" {
			scope = ""
		}
		a.codes[code] = grant{back: q.Get("redirect_uri"), scope: scope}
		back.Set("code", code)
		back.Set("scope", scope)
	}
	return q.Get("redirect_uri") + "?" + back.Encode(), nil
}

// Sign adds what Shopify adds to an address: the time, and a signature with the secret of the app.
func Sign(q url.Values, at time.Time) url.Values {
	q.Set("timestamp", strconv.FormatInt(at.Unix(), 10))
	q.Del("hmac")
	var parts []string
	for k := range q {
		parts = append(parts, k+"="+q.Get(k))
	}
	slices.Sort(parts)
	q.Set("hmac", hex.EncodeToString(sum([]byte(strings.Join(parts, "&")))))
	return q
}

func sum(b []byte) []byte {
	m := hmac.New(sha256.New, []byte(AppSecret))
	m.Write(b)
	return m.Sum(nil)
}

// Hook is a message of Shopify to the server at the address to.
func Hook(to, topic, id string, at time.Time, body map[string]any) *http.Request {
	b, _ := json.Marshal(body)
	r, _ := http.NewRequest(http.MethodPost, to+"/hooks/shopify", strings.NewReader(string(b)))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Shopify-Topic", topic)
	r.Header.Set("X-Shopify-Shop-Domain", Shop)
	r.Header.Set("X-Shopify-Webhook-Id", id)
	r.Header.Set("X-Shopify-Triggered-At", at.UTC().Format(time.RFC3339Nano))
	r.Header.Set("X-Shopify-Hmac-Sha256", base64.StdEncoding.EncodeToString(sum(b)))
	return r
}

// page shows the choices as links, to try the pages in a browser.
func (a *API) page(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, `<!doctype html><html lang="en"><title>Simulated consent</title><h1>Simulated consent</h1><p>This is not Google or Shopify.</p>`)
	for _, how := range []string{"allow", "untick", "deny"} {
		to, err := a.answer(r.URL.Path, r.URL.Query(), how)
		if err != nil {
			fmt.Fprintf(w, "<p>%s</p>", html.EscapeString(err.Error()))
			return
		}
		if to != "" {
			fmt.Fprintf(w, `<p><a id="%s" href="%s">%s</a></p>`, how, html.EscapeString(to), how)
		}
	}
}

func refuse(w http.ResponseWriter, code int, why string) {
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": why})
}

// personToken answers the requests for keys of people who signed in with Google.
func (a *API) personToken(w http.ResponseWriter, r *http.Request) {
	f := r.PostForm
	if f.Get("client_id") != AppID || f.Get("client_secret") != AppSecret {
		refuse(w, 401, "invalid_client")
		return
	}
	out := map[string]any{"expires_in": 3599, "token_type": "Bearer"}
	scope := ""
	if f.Get("grant_type") == "authorization_code" {
		g, ok := a.codes[f.Get("code")]
		delete(a.codes, f.Get("code"))
		if !ok || g.back != f.Get("redirect_uri") || g.shop != "" {
			refuse(w, 400, "invalid_grant")
			return
		}
		if g.nonce != "" {
			c := map[string]any{"iss": "https://accounts.google.com", "aud": AppID, "sub": a.Who.Subject, "email": a.Who.Email, "email_verified": !a.Who.Unconfirmed, "nonce": g.nonce, "exp": time.Now().Add(time.Hour).Unix()}
			if a.Who.Change != nil {
				a.Who.Change(c)
			}
			b, _ := json.Marshal(c)
			out["id_token"], out["access_token"], out["scope"] = "e30."+base64.RawURLEncoding.EncodeToString(b)+".c2ln", "sign-in-only", g.scope
			json.NewEncoder(w).Encode(out)
			return
		}
		scope = g.scope
		key := "google-refresh-" + rand.Text()
		a.refresh[key] = scope
		out["refresh_token"] = key
	} else {
		var ok bool
		if scope, ok = a.refresh[f.Get("refresh_token")]; !ok {
			refuse(w, 400, "invalid_grant")
			return
		}
	}
	t := "google-token-" + rand.Text()
	if scope != "" {
		a.googleTokens[t] = true
	}
	out["access_token"], out["scope"] = t, scope
	json.NewEncoder(w).Encode(out)
}

func (a *API) properties(w http.ResponseWriter, r *http.Request) {
	switch {
	case !a.googleTokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]:
		Google(w, 401, "UNAUTHENTICATED", "Request had invalid authentication credentials.")
	case a.AdminOff:
		w.WriteHeader(403)
		fmt.Fprint(w, `{"error":{"code":403,"message":"Google Analytics Admin API has not been used in project 1 before or it is disabled.","status":"PERMISSION_DENIED","details":[{"reason":"SERVICE_DISABLED"}]}}`)
	case a.NoProperties:
		fmt.Fprint(w, `{}`)
	case r.URL.Query().Get("pageToken") == "":
		fmt.Fprintf(w, `{"accountSummaries":[{"displayName":"Example company","propertySummaries":[{"property":"properties/%s","displayName":"Example <Shop>"}]}],"nextPageToken":"2"}`, a.Property)
	default:
		fmt.Fprintf(w, `{"accountSummaries":[{"displayName":"Another company","propertySummaries":[{"property":"properties/%s","displayName":"Old blog"}]}]}`, Other)
	}
}

func (a *API) revoke(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	if _, ok := a.refresh[r.PostForm.Get("token")]; !ok {
		refuse(w, 400, "invalid_token")
		return
	}
	clear(a.refresh) // all that this person allowed the app
	fmt.Fprint(w, `{}`)
}

// appToken answers the requests for keys of the app that is installed in the shop.
func (a *API) appToken(w http.ResponseWriter, r *http.Request) {
	f := r.PostForm
	if f.Get("client_secret") != AppSecret {
		refuse(w, 401, "invalid_client")
		return
	}
	a.Exchanges++
	if f.Get("grant_type") == "refresh_token" {
		old := f.Get("refresh_token")
		if !a.renews[old] {
			refuse(w, 401, "invalid_grant")
			return
		}
		if a.waiting != "" && a.waiting != old {
			delete(a.renews, a.waiting) // the one before ends now that the new one is used
		}
		a.waiting = old
	} else {
		g, ok := a.codes[f.Get("code")]
		delete(a.codes, f.Get("code"))
		if !ok || g.shop == "" || f.Get("expiring") != "1" {
			refuse(w, 400, "invalid_request")
			return
		}
		clear(a.renews)
		a.waiting = ""
	}
	t, long := "app-token-"+rand.Text(), "app-refresh-"+rand.Text()
	a.shopTokens[t], a.renews[long] = true, true
	json.NewEncoder(w).Encode(map[string]any{"access_token": t, "scope": a.AppScopes, "expires_in": int(a.expiry.Seconds()), "refresh_token": long, "refresh_token_expires_in": 7776000})
}

// Expire makes the keys of the app that are given out from now on last that long.
func (a *API) Expire(d time.Duration) { a.Set(func(a *API) { a.expiry = d }) }
