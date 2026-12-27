// Package fakeapi answers like the interfaces of Shopify and Google Analytics, for tests and to try the pages without
// a shop. It follows their documentation, and only as far as TagProof uses them. It is not proof that the real ones
// behave this way.
package fakeapi

import (
	"cmp"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Order struct {
	ID                 int
	Created, Updated   time.Time
	Total, Goods       float64
	Status             string // PAID, ...
	Cancelled, Test    bool
	Source             string
	Purchases          int // how often GA4 got it
	PurchaseAt         time.Time
	PurchaseValue      float64
	WithoutTransaction bool
}

// API is both of them. Change its fields only through Set.
type API struct {
	mu sync.Mutex

	Orders   []Order
	Zone     string // of the shop
	GA4Zone  string
	Currency string
	Scopes   string
	Now      func() time.Time

	ClientID, ClientSecret string
	Property               string
	Retention              int    // days GA4 keeps; 0: all
	KeyFile                []byte // of the service account
	key                    *rsa.PublicKey

	// What goes wrong. Each gets the number of the request (from 1) and answers it by itself if it returns true.
	Shopify func(n int, body string, w http.ResponseWriter) bool
	GA4     func(n int, body string, w http.ResponseWriter) bool

	shopTokens, googleTokens map[string]bool
	ShopRequests             []string // the bodies of the GraphQL requests
	GA4Requests              []string

	oauth
}

const (
	Email    = "tagproof@example-project.iam.gserviceaccount.com"
	Property = "123456789"
	Shop     = "example-shop.myshopify.com"
)

func New(zone string) *API {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		panic(err)
	}
	file, _ := json.Marshal(map[string]string{"type": "service_account", "client_email": Email, "private_key_id": "key-1",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"token_uri":   "http://127.0.0.1:1/must-not-be-used"})
	return &API{Zone: zone, GA4Zone: zone, Currency: "USD", Scopes: "read_orders", Now: time.Now, ClientID: "fake-client", ClientSecret: "fake-" + "secret",
		Property: Property, KeyFile: file, key: &key.PublicKey, shopTokens: map[string]bool{}, googleTokens: map[string]bool{}, oauth: newOauth()}
}

func (a *API) Set(f func(a *API)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	f(a)
}

// SignOut ends all sessions, as when a token gets too old.
func (a *API) SignOut() { a.Set(func(a *API) { clear(a.shopTokens); clear(a.googleTokens) }) }

// Fill makes orders for the days before now: perDay each day, of which GA4 has all but every lost-th.
func (a *API) Fill(days, perDay, lost int) {
	zone, _ := time.LoadLocation(a.Zone)
	y, m, d := a.Now().In(zone).Date()
	n := 0
	for i := days; i >= 0; i-- {
		for k := range perDay {
			at := time.Date(y, m, d-i, 8, 0, 0, 0, zone).Add(time.Duration(k) * 12 * time.Hour / time.Duration(perDay))
			if at.After(a.Now()) {
				continue
			}
			n++
			o := Order{ID: 5800000000000 + n*37, Created: at, Updated: at, Goods: float64(20 + n%50), Status: "PAID", Source: "web", Purchases: 1}
			o.Total = o.Goods + 5
			if lost > 0 && n%lost == 0 {
				o.Purchases = 0
			}
			a.Orders = append(a.Orders, o)
		}
	}
}

func (a *API) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	var body string
	if r.URL.Path == "/token" || r.URL.Path == "/revoke" || strings.HasSuffix(r.URL.Path, "/oauth/access_token") {
		r.ParseForm()
	} else {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
	}
	switch p := r.URL.Path; {
	case r.Method == http.MethodGet && (p == "/o/oauth2/v2/auth" || p == "/admin/oauth/authorize"):
		a.page(w, r)
	case r.Method == http.MethodGet && p == "/v1beta/accountSummaries":
		a.properties(w, r)
	case r.Method != http.MethodPost:
		fail(w, 405, "POST only")
	case p == "/admin/oauth/access_token" && r.PostForm.Get("client_id") == AppID:
		a.appToken(w, r)
	case p == "/admin/oauth/access_token":
		a.shopToken(w, r)
	case strings.HasPrefix(p, "/admin/api/") && strings.HasSuffix(p, "/graphql.json"):
		if !a.shopTokens[r.Header.Get("X-Shopify-Access-Token")] {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"errors":"[API] Invalid API key or access token (unrecognized login or wrong password)"}`)
			return
		}
		a.ShopRequests = append(a.ShopRequests, body)
		if a.Shopify == nil || !a.Shopify(len(a.ShopRequests), body, w) {
			a.graphql(w, body)
		}
	case p == "/token" && r.PostForm.Get("client_id") != "":
		a.personToken(w, r)
	case p == "/token":
		a.googleToken(w, r)
	case p == "/revoke":
		a.revoke(w, r)
	case strings.HasPrefix(p, "/v1beta/properties/") && strings.HasSuffix(p, ":runReport"):
		if !a.googleTokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")] {
			Google(w, 401, "UNAUTHENTICATED", "Request had invalid authentication credentials.")
			return
		}
		if p == "/v1beta/properties/"+Other+":runReport" {
			json.NewEncoder(w).Encode(map[string]any{"metadata": map[string]string{"currencyCode": "EUR", "timeZone": "Europe/Berlin"}})
			return
		}
		if p != "/v1beta/properties/"+a.Property+":runReport" {
			Google(w, 403, "PERMISSION_DENIED", "User does not have sufficient permissions for this property.")
			return
		}
		a.GA4Requests = append(a.GA4Requests, body)
		if a.GA4 == nil || !a.GA4(len(a.GA4Requests), body, w) {
			a.report(w, body)
		}
	default:
		fail(w, 404, "Not Found")
	}
}

func fail(w http.ResponseWriter, code int, text string) {
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"errors": text})
}

// Google writes an error the way Google does.
func Google(w http.ResponseWriter, code int, status, text string) {
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": code, "message": text, "status": status}})
}

// GraphQL writes an error the way Shopify does: with status 200.
func GraphQL(w http.ResponseWriter, code, text string, wanted, left, rate float64) {
	json.NewEncoder(w).Encode(map[string]any{
		"errors": []any{map[string]any{"message": text, "extensions": map[string]string{"code": code}}},
		"extensions": map[string]any{"cost": map[string]any{"requestedQueryCost": wanted, "actualQueryCost": nil,
			"throttleStatus": map[string]float64{"maximumAvailable": 2000, "currentlyAvailable": left, "restoreRate": rate}}},
	})
}

func (a *API) shopToken(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.PostForm.Get("grant_type") != "client_credentials":
		fail(w, 400, "unsupported_grant_type")
	case r.PostForm.Get("client_id") != a.ClientID:
		fail(w, 400, "Oauth error application_cannot_be_found: Could not find Shopify API application with api_key")
	case r.PostForm.Get("client_secret") != a.ClientSecret:
		fail(w, 400, "Oauth error invalid_client: The client secret is invalid")
	default:
		t := "shop-token-" + rand.Text()
		a.shopTokens[t] = true
		json.NewEncoder(w).Encode(map[string]any{"access_token": t, "scope": a.Scopes, "expires_in": 86399})
	}
}

func (a *API) googleToken(w http.ResponseWriter, r *http.Request) {
	refuse := func(why string) {
		w.WriteHeader(400)
		json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant", "error_description": why})
	}
	parts := strings.Split(r.PostForm.Get("assertion"), ".")
	if len(parts) != 3 {
		refuse("no assertion")
		return
	}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(a.key, crypto.SHA256, sum[:], sig) != nil {
		refuse("Invalid JWT Signature.")
		return
	}
	var claims struct {
		Iss, Scope, Aud string
		Iat, Exp        int64
	}
	b, _ := base64.RawURLEncoding.DecodeString(parts[1])
	json.Unmarshal(b, &claims)
	if now := time.Now().Unix(); claims.Iss != Email || claims.Scope != "https://www.googleapis.com/auth/analytics.readonly" || claims.Aud != "https://oauth2.googleapis.com/token" ||
		claims.Exp <= now || claims.Exp > claims.Iat+3600 {
		refuse("Invalid JWT")
		return
	}
	t := "google-token-" + rand.Text()
	a.googleTokens[t] = true
	json.NewEncoder(w).Encode(map[string]any{"access_token": t, "expires_in": 3599, "token_type": "Bearer"})
}

var reTerm = regexp.MustCompile(`(created_at|updated_at):(>=|<)'([^']+)'`)

func (a *API) graphql(w http.ResponseWriter, body string) {
	var q struct {
		Query     string
		Variables struct {
			Search string
			Cursor *string
			First  int
		}
	}
	json.Unmarshal([]byte(body), &q)
	if !strings.Contains(a.Scopes, "read_orders") {
		GraphQL(w, "ACCESS_DENIED", "Access denied for orders field. Required access: `read_orders` access scope.", 1, 2000, 100)
		return
	}
	var list []Order
	terms := reTerm.FindAllStringSubmatch(q.Variables.Search, -1)
	for _, o := range a.Orders {
		in := strings.Contains(a.Scopes, "read_all_orders") || o.Created.After(a.Now().AddDate(0, 0, -60)) // older ones are left out without a word
		for _, t := range terms {
			at, err := time.Parse(time.RFC3339, t[3])
			if err != nil {
				GraphQL(w, "BAD_REQUEST", "Invalid search", 1, 2000, 100)
				return
			}
			v := o.Created
			if t[1] == "updated_at" {
				v = o.Updated
			}
			in = in && (t[2] == ">=" && !v.Before(at) || t[2] == "<" && v.Before(at))
		}
		if in {
			list = append(list, o)
		}
	}
	if strings.Contains(q.Query, "ordersCount") {
		json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
			"shop": map[string]string{"name": "Example Shop", "ianaTimezone": a.Zone, "currencyCode": a.Currency}, "ordersCount": map[string]int{"count": len(list)}}})
		return
	}
	byUpdate := strings.Contains(q.Query, "UPDATED_AT")
	slices.SortStableFunc(list, func(x, y Order) int {
		if byUpdate {
			return cmp.Or(x.Updated.Compare(y.Updated), cmp.Compare(x.ID, y.ID))
		}
		return cmp.Or(x.Created.Compare(y.Created), cmp.Compare(x.ID, y.ID))
	})
	from := 0
	if q.Variables.Cursor != nil {
		from, _ = strconv.Atoi(*q.Variables.Cursor)
	}
	if q.Variables.First < 1 || q.Variables.First > 250 {
		GraphQL(w, "BAD_REQUEST", "first must be between 1 and 250", 1, 2000, 100)
		return
	}
	to := min(len(list), from+q.Variables.First)
	nodes := []any{}
	money := func(v float64) any {
		return map[string]any{"shopMoney": map[string]string{"amount": strconv.FormatFloat(v, 'f', 2, 64), "currencyCode": a.Currency}}
	}
	for _, o := range list[min(from, to):to] {
		n := map[string]any{"createdAt": o.Created.UTC().Format(time.RFC3339)}
		if !byUpdate {
			var cancelled any
			if o.Cancelled {
				cancelled = o.Updated.UTC().Format(time.RFC3339)
			}
			n["legacyResourceId"], n["name"], n["confirmationNumber"] = strconv.Itoa(o.ID), fmt.Sprintf("#%d", 1000+(o.ID-5800000000000)/37), nil
			n["cancelledAt"], n["test"], n["sourceName"], n["displayFinancialStatus"], n["paymentGatewayNames"] = cancelled, o.Test, o.Source, o.Status, []string{"shopify_payments"}
			n["totalPriceSet"], n["subtotalPriceSet"], n["totalTaxSet"], n["totalShippingPriceSet"], n["totalRefundedSet"] = money(o.Total), money(o.Goods), money(0), money(o.Total-o.Goods), money(0)
		}
		nodes = append(nodes, n)
	}
	info := map[string]any{"hasNextPage": to < len(list), "endCursor": nil}
	if to > 0 {
		info["endCursor"] = strconv.Itoa(to)
	}
	json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"orders": map[string]any{"pageInfo": info, "nodes": nodes}}})
}

func (a *API) report(w http.ResponseWriter, body string) {
	var q struct {
		DateRanges    []struct{ StartDate, EndDate string }
		Dimensions    []struct{ Name string }
		Limit, Offset string
	}
	json.Unmarshal([]byte(body), &q)
	zone, _ := time.LoadLocation(a.GA4Zone)
	today := a.Now().In(zone)
	day := func(s string) string {
		switch s {
		case "yesterday":
			return today.AddDate(0, 0, -1).Format(time.DateOnly)
		case "7daysAgo":
			return today.AddDate(0, 0, -7).Format(time.DateOnly)
		}
		return s
	}
	from, to := day(q.DateRanges[0].StartDate), day(q.DateRanges[0].EndDate)
	type row struct {
		id, at string
		n      int
		value  float64
	}
	var rows []row
	total := 0
	for _, o := range a.Orders {
		at := o.PurchaseAt
		if at.IsZero() {
			at = o.Created.Add(20 * time.Second)
		}
		at = at.In(zone)
		if d := at.Format(time.DateOnly); o.Purchases == 0 || d < from || d > to {
			continue
		}
		id := strconv.Itoa(o.ID)
		if o.WithoutTransaction {
			id = "(not set)"
		}
		rows = append(rows, row{id, at.Format("200601021504"), o.Purchases, cmp.Or(o.PurchaseValue, o.Goods) * float64(o.Purchases)})
		total += o.Purchases
	}
	meta := map[string]any{"currencyCode": a.Currency, "timeZone": a.GA4Zone}
	if a.Retention > 0 && from < today.AddDate(0, 0, -a.Retention).Format(time.DateOnly) {
		meta["dataTruncationReasons"] = []any{map[string]any{"dataTruncationType": "DATA_TRUNCATION_TYPE_DATE_RANGE"}}
	}
	if len(q.Dimensions) == 0 {
		out := map[string]any{"metadata": meta, "rowCount": 0}
		if total > 0 {
			out["rows"], out["rowCount"] = []any{map[string]any{"metricValues": []any{map[string]string{"value": strconv.Itoa(total)}}}}, 1
		}
		json.NewEncoder(w).Encode(out)
		return
	}
	slices.SortFunc(rows, func(x, y row) int { return cmp.Or(strings.Compare(x.at, y.at), strings.Compare(x.id, y.id)) })
	limit, _ := strconv.Atoi(q.Limit)
	offset, _ := strconv.Atoi(q.Offset)
	end := min(len(rows), offset+cmp.Or(limit, 10000))
	out := map[string]any{"dimensionHeaders": []any{map[string]string{"name": "transactionId"}, map[string]string{"name": "dateHourMinute"}},
		"metricHeaders": []any{map[string]string{"name": "ecommercePurchases"}, map[string]string{"name": "grossPurchaseRevenue"}}, "metadata": meta, "kind": "analyticsData#runReport"}
	if len(rows) > 0 { // an empty report has neither rows nor their number
		var list []any
		for _, r := range rows[min(offset, end):end] {
			list = append(list, map[string]any{"dimensionValues": []any{map[string]string{"value": r.id}, map[string]string{"value": r.at}},
				"metricValues": []any{map[string]string{"value": strconv.Itoa(r.n)}, map[string]string{"value": strconv.FormatFloat(r.value, 'f', 2, 64)}}})
		}
		out["rows"], out["rowCount"] = list, len(rows)
	}
	json.NewEncoder(w).Encode(out)
}
