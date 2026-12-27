package pull

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"tagproof/server/internal/recon"
)

// ShopifyVersion is supported until October 2027. See docs/connections.md before changing it.
const ShopifyVersion = "2026-10"

// ShopifySecret is what the app of a shop is known by.
type ShopifySecret struct {
	ID     string `json:"client_id,omitempty"`
	Secret string `json:"client_secret,omitempty"`
	// Workspace says that the app of this server is installed, for this workspace. Its key is kept with the shop, because
	// it changes every hour and all projects of the shop share it. See Shops.
	Workspace int64 `json:"workspace,omitempty"`
}

type shopify struct {
	web
	shop, base string
	key        ShopifySecret
	installed  Installed
	token      string
	refused    string // the token that Shopify did not accept any more
	scopes     []string
	page       int // orders per page
}

var reShop = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,99}\.myshopify\.com$`)

// ShopAddress reads the address of a shop as people write it.
func ShopAddress(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimPrefix(strings.TrimPrefix(s, "https://"), "http://")
	if name, ok := strings.CutPrefix(s, "admin.shopify.com/store/"); ok {
		name, _, _ = strings.Cut(name, "/")
		s = name
	}
	s, _, _ = strings.Cut(s, "/")
	if s != "" && !strings.Contains(s, ".") {
		s += ".myshopify.com"
	}
	if !reShop.MatchString(s) {
		return "", errors.New("give the address that ends in .myshopify.com. It is in the shop's admin under Settings, Domains")
	}
	return s, nil
}

// signIn gets a token that is good for a day.
func (c *shopify) signIn(ctx context.Context) error {
	if c.key.Workspace != 0 {
		if c.installed == nil {
			return fault(Refused, "This server has no Shopify app any more. Connect with an app of your own.")
		}
		var err error
		c.token, c.scopes, err = c.installed(ctx, c.shop, c.key.Workspace, c.refused)
		return err
	}
	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {c.key.ID}, "client_secret": {c.key.Secret}}
	a, err := c.post(ctx, "Shopify", c.base+"/admin/oauth/access_token", "application/x-www-form-urlencoded", []byte(form.Encode()), nil)
	if err != nil {
		return err
	}
	var got struct {
		Token string `json:"access_token"`
		Scope string `json:"scope"`
	}
	if a.status == http.StatusOK && json.Unmarshal(a.body, &got) == nil && got.Token != "" {
		c.token, c.scopes = got.Token, scopeList(got.Scope)
		return nil
	}
	text := string(a.body)
	switch {
	case strings.Contains(text, "shop_not_permitted"):
		return fault(Refused, "The app and the shop do not belong to the same Shopify organization. Create the app in the organization that owns the shop.")
	case strings.Contains(text, "app_not_installed"):
		return fault(Refused, "The app is not installed in this shop. Install it from the Dev Dashboard.")
	case strings.Contains(text, "application_cannot_be_found"):
		return fault(Refused, "Shopify knows no app with this client ID.")
	case a.status == http.StatusTooManyRequests:
		return &Fault{Kind: Busy, Text: "Shopify asks to wait before signing in again.", After: retryAfter(a.header, 15*time.Minute)}
	case a.status == http.StatusNotFound:
		return fault(NoAccess, "There is no shop at %s.", c.shop)
	}
	return fault(Refused, "Shopify does not accept the client ID and secret (HTTP %d).", a.status)
}

type graphError struct {
	Message    string `json:"message"`
	Extensions struct {
		Code string `json:"code"`
	} `json:"extensions"`
}

var errTooMuch = errors.New("too much for one request")

// Installed gives the key of a shop in which the app of this server is installed. refused is one that no longer works.
type Installed func(ctx context.Context, shop string, workspace int64, refused string) (token string, scopes []string, err error)

// ask sends a query, waits when it is too early, and returns only answers without errors.
func (c *shopify) ask(ctx context.Context, query string, vars map[string]any) ([]byte, error) {
	body, err := json.Marshal(map[string]any{"query": query, "variables": vars})
	if err != nil {
		return nil, err
	}
	renewed := false
	for waits := 0; ; {
		if c.token == "" {
			if err := c.signIn(ctx); err != nil {
				return nil, err
			}
		}
		a, err := c.post(ctx, "Shopify", c.base+"/admin/api/"+ShopifyVersion+"/graphql.json", "application/json", body, map[string]string{"X-Shopify-Access-Token": c.token})
		if err != nil {
			return nil, err
		}
		wait := time.Duration(0)
		switch a.status {
		case http.StatusOK:
		case http.StatusUnauthorized:
			if renewed {
				return nil, fault(Refused, "Shopify no longer accepts the app. Was it removed from the shop, or its secret changed?")
			}
			c.refused, c.token, renewed = c.token, "", true // it lasts a day at most
			continue
		case http.StatusPaymentRequired:
			return nil, fault(NoAccess, "Shopify has frozen this shop until its bill is paid.")
		case http.StatusLocked:
			return nil, fault(NoAccess, "Shopify has locked this shop.")
		case http.StatusNotFound:
			return nil, fault(NoAccess, "There is no shop at %s.", c.shop)
		case http.StatusTooManyRequests, 430:
			wait = retryAfter(a.header, 2*time.Second)
		default:
			return nil, fault(NoAccess, "Shopify refused the request (HTTP %d).", a.status)
		}
		if wait == 0 {
			var got struct {
				Errors     json.RawMessage `json:"errors"`
				Extensions struct {
					Cost struct {
						Wanted float64 `json:"requestedQueryCost"`
						Status struct {
							Left float64 `json:"currentlyAvailable"`
							Rate float64 `json:"restoreRate"`
						} `json:"throttleStatus"`
					} `json:"cost"`
				} `json:"extensions"`
			}
			if err := json.Unmarshal(a.body, &got); err != nil {
				return nil, fault(Unusable, "Shopify gave an answer that cannot be read.")
			}
			if len(got.Errors) == 0 || string(got.Errors) == "null" || string(got.Errors) == "[]" {
				return a.body, nil
			}
			var errs []graphError
			if json.Unmarshal(got.Errors, &errs) != nil || len(errs) == 0 {
				return nil, fault(Unusable, "Shopify answered: %s", said(string(got.Errors)))
			}
			has := func(code string) bool {
				return slices.ContainsFunc(errs, func(e graphError) bool { return e.Extensions.Code == code })
			}
			switch {
			case has("ACCESS_DENIED"):
				return nil, fault(NoAccess, "This app may not read orders. It needs the scope read_orders, and access to protected customer data for orders (no names, addresses or emails). Release a new version of the app and approve it in the shop.")
			case has("THROTTLED"):
				cost := got.Extensions.Cost
				wait = 2 * time.Second
				if cost.Status.Rate > 0 && cost.Wanted > cost.Status.Left {
					wait = time.Duration(math.Ceil((cost.Wanted-cost.Status.Left)/cost.Status.Rate)) * time.Second
				}
			case has("MAX_COST_EXCEEDED"), has("INTERNAL_SERVER_ERROR"):
				return nil, errTooMuch
			default:
				return nil, fault(Unusable, "Shopify answered: %s", said(errs[0].Message))
			}
		}
		if waits++; waits > throttled || wait > time.Minute {
			return nil, &Fault{Kind: Busy, Text: "Shopify's limit for this app is used up.", After: max(wait, 15*time.Minute)}
		}
		if err := c.sleep(ctx, wait); err != nil {
			return nil, err
		}
	}
}

// pages asks for all pages of a query about orders. A page that is too much for Shopify is asked for in smaller ones.
func (c *shopify) pages(ctx context.Context, query, search string) (out [][]byte, err error) {
	cursor := any(nil)
	for {
		b, err := c.ask(ctx, query, map[string]any{"search": search, "cursor": cursor, "first": c.page})
		if errors.Is(err, errTooMuch) {
			if c.page <= 10 {
				return nil, fault(Unusable, "Shopify fails on these orders, also in small portions.")
			}
			c.page = max(10, c.page/2)
			continue
		}
		if err != nil {
			return nil, err
		}
		var got struct {
			Data struct {
				Orders *struct {
					PageInfo struct {
						More   bool   `json:"hasNextPage"`
						Cursor string `json:"endCursor"`
					} `json:"pageInfo"`
				} `json:"orders"`
			} `json:"data"`
		}
		if err := json.Unmarshal(b, &got); err != nil || got.Data.Orders == nil {
			return nil, fault(Unusable, "Shopify gave an answer without orders.")
		}
		out = append(out, b)
		p := got.Data.Orders.PageInfo
		if !p.More {
			return out, nil
		}
		if p.Cursor == "" || cursor == p.Cursor || len(out) >= 4000 {
			return nil, fault(Unusable, "The pages of Shopify lead nowhere.")
		}
		cursor = p.Cursor
	}
}

func between(field string, from, to time.Time) string {
	return fmt.Sprintf("%s:>='%s' %s:<'%s'", field, from.UTC().Format(time.RFC3339), field, to.UTC().Format(time.RFC3339))
}

// reachWithout is how far back an app may read without the scope read_all_orders: Shopify leaves older orders out
// without a word. One day less, because the first one is cut off.
const reachWithout = 59

func (c *shopify) About(ctx context.Context) (About, error) {
	if c.token == "" {
		if err := c.signIn(ctx); err != nil {
			return About{}, err
		}
	}
	about := About{Reach: reachWithout}
	reads := false
	for _, s := range c.scopes {
		switch s {
		case "read_orders":
			reads = true
		case "read_all_orders":
			about.Reach = 0
		default:
			reads = reads || s == "write_orders"
			about.Extra = append(about.Extra, s)
		}
	}
	if !reads {
		return About{}, fault(NoAccess, "The app has no permission to read orders. Add the scope read_orders, release a new version and approve it in the shop.")
	}
	b, err := c.ask(ctx, `query($search: String) { shop { name ianaTimezone currencyCode } ordersCount(query: $search, limit: 10000) { count } }`,
		map[string]any{"search": "created_at:>='" + time.Now().AddDate(0, 0, -7).UTC().Format(time.RFC3339) + "'"})
	if errors.Is(err, errTooMuch) {
		err = fault(Down, "Shopify answers with an error of its own.")
	}
	if err != nil {
		return About{}, err
	}
	var got struct {
		Data struct {
			Shop struct {
				Name     string `json:"name"`
				Zone     string `json:"ianaTimezone"`
				Currency string `json:"currencyCode"`
			} `json:"shop"`
			Count struct {
				N int `json:"count"`
			} `json:"ordersCount"`
		} `json:"data"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		return About{}, fault(Unusable, "Shopify gave an answer that cannot be read.")
	}
	shop := got.Data.Shop
	if _, err := time.LoadLocation(shop.Zone); err != nil || shop.Zone == "" {
		return About{}, fault(Unusable, "Shopify does not name the time zone of the shop.")
	}
	about.Name, about.Zone, about.Currency, about.Recent = shop.Name, shop.Zone, shop.Currency, got.Data.Count.N
	return about, nil
}

// Try reads one order with every field that is needed, because permission to some of them can be missing.
func (c *shopify) Try(ctx context.Context) error {
	_, err := c.ask(ctx, recon.ShopifyOrdersQuery, map[string]any{"search": "", "cursor": nil, "first": 1})
	if errors.Is(err, errTooMuch) {
		err = fault(Down, "Shopify answers with an error of its own.")
	}
	return err
}

func (c *shopify) Day(ctx context.Context, d Span) (Day, error) {
	pages, err := c.pages(ctx, recon.ShopifyOrdersQuery, between("created_at", d.From, d.To))
	if err != nil {
		return Day{}, err
	}
	return readDay(func(p [][]byte) (int, string, error) {
		o, err := recon.FromShopify(p, d.From.Location())
		if err != nil {
			return 0, "", err
		}
		for _, x := range o.List {
			if x.Created.Before(d.From) || !x.Created.Before(d.To) {
				return 0, "", errors.New("shopify: orders of another day are in the answer")
			}
		}
		return len(o.List), "", nil
	}, pages)
}

const changedQuery = `query($search: String, $cursor: String, $first: Int!) {
  orders(first: $first, after: $cursor, query: $search, sortKey: UPDATED_AT) {
    pageInfo { hasNextPage endCursor }
    nodes { createdAt }
  }
}`

// Changed lists the days of orders that were changed since then: paid, cancelled, refunded.
func (c *shopify) Changed(ctx context.Context, since, from time.Time) ([]string, error) {
	pages, err := c.pages(ctx, changedQuery, fmt.Sprintf("updated_at:>='%s' created_at:>='%s'", since.UTC().Format(time.RFC3339), from.UTC().Format(time.RFC3339)))
	if err != nil {
		return nil, err
	}
	days := map[string]bool{}
	for _, b := range pages {
		var got struct {
			Data struct {
				Orders struct {
					Nodes []struct {
						Created time.Time `json:"createdAt"`
					} `json:"nodes"`
				} `json:"orders"`
			} `json:"data"`
		}
		if err := json.Unmarshal(b, &got); err != nil {
			return nil, fault(Unusable, "Shopify gave an answer that cannot be read.")
		}
		for _, n := range got.Data.Orders.Nodes {
			days[n.Created.In(from.Location()).Format(time.DateOnly)] = true
		}
	}
	return sorted(days), nil
}
