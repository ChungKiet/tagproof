package pull

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"time"
)

// Signing in to TagProof with Google. It is apart from the access to Google Analytics: it asks only who somebody is, and
// keeps no key.

// Person is who signed in. Google's name for the account stays the same when its address changes; an address can pass to
// somebody else.
type Person struct{ Subject, Email string }

// SignInURL is where a person chooses an account.
func (g *GoogleApp) SignInURL(back, state, nonce string) string {
	return g.at("https://accounts.google.com", "/o/oauth2/v2/auth") + "?" + url.Values{
		"client_id": {g.ID}, "redirect_uri": {back}, "response_type": {"code"}, "scope": {"openid email"},
		"prompt": {"select_account"}, "state": {state}, "nonce": {nonce},
	}.Encode()
}

// Origin is where SignInURL and AskURL lead to: a page with a form that goes there has to allow it.
func (g *GoogleApp) Origin() string {
	u, err := url.Parse(g.at("https://accounts.google.com", ""))
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// Who turns the code Google sent back into the person. The answer comes from Google itself over TLS, so its signature
// needs no look (OpenID Connect Core, 3.1.3.7); what it says is checked.
func (g *GoogleApp) Who(ctx context.Context, code, back, nonce string) (Person, error) {
	got, err := g.token(ctx, newWeb(g.Sleep), url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {back}})
	if f, ok := kindOf(err); ok && got.Error == "invalid_grant" {
		f.Text = "This sign-in was already used or took too long. Try again."
	}
	if err != nil {
		return Person{}, err
	}
	var c struct {
		Iss, Aud, Sub, Email, Nonce string
		Verified                    bool  `json:"email_verified"`
		Exp                         int64 `json:"exp"`
	}
	parts := strings.Split(got.ID, ".")
	if len(parts) != 3 {
		return Person{}, fault(Unusable, "Google did not say who signed in. Try again.")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || json.Unmarshal(raw, &c) != nil ||
		c.Iss != "https://accounts.google.com" && c.Iss != "accounts.google.com" || c.Aud != g.ID || c.Sub == "" ||
		nonce == "" || c.Nonce != nonce || time.Now().Add(-time.Minute).Unix() >= c.Exp {
		return Person{}, fault(Unusable, "Google's answer does not belong to this sign-in. Try again.")
	}
	if !c.Verified || c.Email == "" {
		return Person{}, fault(NoAccess, "Google has not confirmed the email address of that account. Confirm it at Google first, or use another account.")
	}
	return Person{Subject: c.Sub, Email: c.Email}, nil
}
