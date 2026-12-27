package pull

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"tagproof/server/internal/recon"
)

// GoogleKey is what is needed of the key file of a service account. Everything else in the file is ignored, also the
// addresses in it: a file from somebody else must not decide where a request goes.
type GoogleKey struct {
	Email string `json:"client_email,omitempty"`
	ID    string `json:"private_key_id,omitempty"`
	Key   string `json:"private_key,omitempty"`
	// Refresh is the key of a person who signed in instead, see GoogleApp.
	Refresh string `json:"refresh_token,omitempty"`
}

// ReadGoogleKey reads the JSON file that Google Cloud gives out for a service account.
func ReadGoogleKey(file []byte) (GoogleKey, error) {
	var k struct {
		GoogleKey
		Type string `json:"type"`
	}
	if err := json.Unmarshal(file, &k); err != nil {
		return GoogleKey{}, errors.New("this is not the JSON key file of a service account")
	}
	if k.Type != "service_account" || k.Email == "" || k.Key == "" {
		return GoogleKey{}, errors.New("this is not the key file of a service account. Create one in Google Cloud under IAM, Service accounts, Keys, and choose JSON")
	}
	if _, err := k.signer(); err != nil {
		return GoogleKey{}, err
	}
	k.Refresh = ""
	return k.GoogleKey, nil
}

func (k GoogleKey) signer() (*rsa.PrivateKey, error) {
	bad := errors.New("the private key in the file cannot be read. Create a new key")
	block, _ := pem.Decode([]byte(k.Key))
	if block == nil {
		return nil, bad
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, bad
	}
	r, ok := key.(*rsa.PrivateKey)
	if !ok {
		return nil, bad
	}
	return r, nil
}

const (
	googleToken = "https://oauth2.googleapis.com/token"
	googleData  = "https://analyticsdata.googleapis.com"
	googleScope = "https://www.googleapis.com/auth/analytics.readonly"
)

type ga4 struct {
	web
	property       string
	tokenURL, base string
	key            GoogleKey
	app            *GoogleApp // for the key of a person
	token          string
	rows           int // per page
}

var reProperty = regexp.MustCompile(`^[0-9]{5,15}$`)

// PropertyNumber reads the number of a property as people write it.
func PropertyNumber(s string) (string, error) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "properties/")
	if up := strings.ToUpper(s); strings.HasPrefix(up, "G-") || strings.HasPrefix(up, "GT-") {
		return "", errors.New("this is the measurement ID of a website. The property ID is a number: Google Analytics, Admin, Property details, at the top right")
	}
	if !reProperty.MatchString(s) {
		return "", errors.New("the property ID is a number: Google Analytics, Admin, Property details, at the top right")
	}
	return s, nil
}

func (c *ga4) signIn(ctx context.Context) error {
	if c.key.Refresh != "" {
		if c.app == nil {
			return fault(Refused, "This server has no Google app any more. Connect with a key file.")
		}
		got, err := c.app.token(ctx, c.web, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {c.key.Refresh}})
		c.token = got.Access
		return err
	}
	key, err := c.key.signer()
	if err != nil {
		return fault(Refused, "The stored key cannot be read. Connect again with a new key file.")
	}
	part := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	now := time.Now()
	text := part(map[string]string{"alg": "RS256", "typ": "JWT", "kid": c.key.ID}) + "." +
		part(map[string]any{"iss": c.key.Email, "scope": googleScope, "aud": googleToken, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()})
	sum := sha256.Sum256([]byte(text))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return err
	}
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {text + "." + base64.RawURLEncoding.EncodeToString(sig)}}
	a, err := c.post(ctx, "Google", c.tokenURL, "application/x-www-form-urlencoded", []byte(form.Encode()), nil)
	if err != nil {
		return err
	}
	var got struct {
		Token string `json:"access_token"`
	}
	if a.status == http.StatusOK && json.Unmarshal(a.body, &got) == nil && got.Token != "" {
		c.token = got.Token
		return nil
	}
	if a.status == http.StatusTooManyRequests {
		return &Fault{Kind: Busy, Text: "Google asks to wait before signing in again.", After: retryAfter(a.header, 15*time.Minute)}
	}
	return fault(Refused, "Google does not accept this key. It was deleted or switched off, or the clock of this server is wrong.")
}

func (c *ga4) report(ctx context.Context, body map[string]any) ([]byte, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	renewed := false
	for {
		if c.token == "" {
			if err := c.signIn(ctx); err != nil {
				return nil, err
			}
		}
		a, err := c.post(ctx, "Google Analytics", c.base+"/v1beta/properties/"+c.property+":runReport", "application/json", b, map[string]string{"Authorization": "Bearer " + c.token})
		if err != nil {
			return nil, err
		}
		if a.status == http.StatusOK {
			return a.body, nil
		}
		message, off := googleSays(a.body)
		switch {
		case a.status == http.StatusUnauthorized && !renewed:
			c.token, renewed = "", true // it lasts an hour
			continue
		case a.status == http.StatusUnauthorized:
			return nil, fault(Refused, "Google no longer accepts this key.")
		case off:
			return nil, fault(NoAccess, "The Google Analytics Data API is not switched on in the Google Cloud project of this key. Enable it there and wait a few minutes.")
		case a.status == http.StatusForbidden && c.key.Refresh != "":
			return nil, fault(NoAccess, "The Google account you signed in with may no longer read property %s. Ask for access as a Viewer, or sign in with another account.", c.property)
		case a.status == http.StatusForbidden:
			return nil, fault(NoAccess, "The service account may not read property %s. Add its address as a Viewer: Google Analytics, Admin, Property access management.", c.property)
		case a.status == http.StatusTooManyRequests:
			return nil, &Fault{Kind: Busy, Text: "The limit of Google Analytics for this property is used up.", After: max(retryAfter(a.header, time.Hour), 15*time.Minute)}
		case a.status == http.StatusNotFound:
			return nil, fault(NoAccess, "There is no property %s.", c.property)
		}
		return nil, fault(Unusable, "Google Analytics answered: %s", said(fmt.Sprintf("%s (HTTP %d)", message, a.status)))
	}
}

func names(list []string) (out []map[string]string) {
	for _, n := range list {
		out = append(out, map[string]string{"name": n})
	}
	return out
}

var onlyPurchases = map[string]any{"filter": map[string]any{"fieldName": "eventName", "stringFilter": map[string]any{"matchType": "EXACT", "value": "purchase"}}}

func (c *ga4) About(ctx context.Context) (About, error) {
	b, err := c.report(ctx, map[string]any{
		"dateRanges": []any{map[string]string{"startDate": "7daysAgo", "endDate": "yesterday"}}, "metrics": names(recon.GA4Metrics[:1]), "dimensionFilter": onlyPurchases,
	})
	if err != nil {
		return About{}, err
	}
	var got struct {
		Rows []struct {
			Metrics []struct {
				Value string `json:"value"`
			} `json:"metricValues"`
		} `json:"rows"`
		Metadata struct {
			Currency string `json:"currencyCode"`
			Zone     string `json:"timeZone"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		return About{}, fault(Unusable, "Google Analytics gave an answer that cannot be read.")
	}
	if _, err := time.LoadLocation(got.Metadata.Zone); err != nil || got.Metadata.Zone == "" {
		return About{}, fault(Unusable, "Google Analytics does not name the time zone of the property.")
	}
	about := About{Name: "Property " + c.property, Zone: got.Metadata.Zone, Currency: got.Metadata.Currency}
	if len(got.Rows) > 0 && len(got.Rows[0].Metrics) > 0 {
		about.Recent, _ = strconv.Atoi(got.Rows[0].Metrics[0].Value)
	}
	return about, nil
}

func (c *ga4) Try(context.Context) error { return nil } // About asked for a report already

func (c *ga4) Day(ctx context.Context, d Span) (Day, error) {
	day := d.From.Format(time.DateOnly)
	var pages [][]byte
	for at := 0; ; at += c.rows {
		b, err := c.report(ctx, map[string]any{
			"dateRanges": []any{map[string]string{"startDate": day, "endDate": day}}, "dimensions": names(recon.GA4Dimensions), "metrics": names(recon.GA4Metrics),
			"dimensionFilter": onlyPurchases, "limit": strconv.Itoa(c.rows), "offset": strconv.Itoa(at),
			// In a fixed order, or a row could be on two pages and another on none.
			"orderBys": []any{map[string]any{"dimension": map[string]string{"dimensionName": "dateHourMinute"}}, map[string]any{"dimension": map[string]string{"dimensionName": "transactionId"}}},
		})
		if err != nil {
			return Day{}, err
		}
		var got struct {
			RowCount int `json:"rowCount"`
		}
		if err := json.Unmarshal(b, &got); err != nil {
			return Day{}, fault(Unusable, "Google Analytics gave an answer that cannot be read.")
		}
		if pages = append(pages, b); at+c.rows >= got.RowCount {
			break
		}
		if len(pages) > 100 {
			return Day{}, fault(Unusable, "The report of Google Analytics has no end.")
		}
	}
	return readDay(func(p [][]byte) (int, string, error) {
		got, err := recon.FromGA4(p, day, day)
		if err != nil {
			return 0, "", err
		}
		if got.Covers.From.Location().String() != d.From.Location().String() {
			return 0, "", errors.New("ga4: the property has another time zone now")
		}
		return len(got.List), got.Incomplete, nil
	}, pages)
}

// Changed: GA4 does not say what it changed. Its last days are loaded again until it is done with them.
func (c *ga4) Changed(context.Context, time.Time, time.Time) ([]string, error) { return nil, nil }
