package recon

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

// Every order and every purchase that is not simply a match is in a group: what it is, why, and what to do.
// The class keeps apart what has an explanation, what the files leave open, and what somebody has to look at.
const (
	Explained = "explained"
	Unclear   = "unclear"
	Check     = "check"
)

type Group struct {
	Key   string `json:"key"`
	Class string `json:"class"`
	Of    string `json:"of"` // order | purchase | row
	Title string `json:"title"`
	Why   string `json:"why"`
	Do    string `json:"do,omitempty"`
	Count int    `json:"count"`
	Value Sums   `json:"value,omitempty"` // of the orders
	Items []Item `json:"items"`           // the first ones
}

// Item is one order or purchase. The id is masked; the line leads to it in the owner's own file.
type Item struct {
	ID       string `json:"id"`
	Line     int    `json:"line,omitempty"`      // in the orders file
	ToolLine int    `json:"tool_line,omitempty"` // in the file of the tool
	Day      string `json:"day,omitempty"`
	Order    string `json:"order,omitempty"` // amount
	Tool     string `json:"tool,omitempty"`  // amount
	Why      string `json:"why,omitempty"`
}

// The groups, in the order they are shown. {tool} is the name of the tool.
var groupText = []Group{
	{Key: "missing", Class: Check, Of: "order", Title: "Orders without a purchase in {tool}",
		Why: "The shop has these orders and their money; {tool} has no purchase with their id. It was not sent, the visitor did not agree to tracking, a blocker stopped it, or it carries another id. The files cannot tell which.",
		Do:  "Look a few up by their line in the orders file. Do they share a payment method, a browser or a day? A test purchase of that kind shows whether the tag fires."},
	{Key: "repeat", Class: Check, Of: "order", Title: "Orders received more than once",
		Why: "{tool} got the purchase again, often because the thank-you page was opened twice or two tags send it.",
		Do:  "Look for a second tag, and for a purchase that is sent again when the page is reloaded."},
	{Key: "value", Class: Check, Of: "order", Title: "Another amount than the order", Why: "The purchase does not carry {basis}, although most purchases do.",
		Do: "Compare what these orders have in common: a discount, a free gift, several items, another checkout."},
	{Key: "currency", Class: Check, Of: "order", Title: "Another currency than the order", Why: "The purchase names a currency the order was not placed in.",
		Do: "Send the currency of the order, not a fixed one."},
	{Key: "no_value", Class: Check, Of: "order", Title: "Purchases without an amount", Why: "The purchase arrived, but without a value.", Do: "Send value and currency with every purchase."},
	{Key: "unknown", Class: Check, Of: "purchase", Title: "Purchases whose id is no order", Why: "No order in the file has this id. Test purchases look like this, and so does a purchase that is sent with another number than the order's.",
		Do: "Look the line up in the file of {tool}. If it is a test, leave tests out of the live property."},
	{Key: "no_id", Class: Check, Of: "purchase", Title: "Purchases without an order id", Why: "Nothing says which order they belong to, and {tool} cannot recognise a repeat either.", Do: "Send the order id with every purchase (transaction_id)."},
	{Key: "undecided", Class: Unclear, Of: "order", Title: "Orders that cannot be decided", Why: "The files contradict themselves about these orders. They are in no share and no sum."},
	{Key: "period_open", Class: Unclear, Of: "order", Title: "Days without any purchase in the file", Why: "Either the export does not cover these days, or {tool} recorded nothing then. The file does not say which.",
		Do: "Export both files for the same days."},
	{Key: "amount", Class: Unclear, Of: "order", Title: "Amounts that cannot be compared", Why: "The purchase arrived. Whether its amount is right cannot be said."},
	{Key: "undecided_hits", Class: Unclear, Of: "purchase", Title: "Purchases that fit no single order", Why: "Their id is close to that of an order, but not the same. They are not joined on a guess.",
		Do: "Export both files again without opening them in a spreadsheet program, which removes leading zeros."},
	{Key: "excluded", Class: Explained, Of: "order", Title: "Cancelled, refunded and test orders", Why: "The shop no longer counts them, so they are not compared. In a shop that you are still testing, take \"test\" out of the statuses that are left out."},
	{Key: "offsite", Class: Explained, Of: "order", Title: "Orders not placed on the website", Why: "Orders from the point of sale, or made by staff, do not pass the tags of the website."},
	{Key: "pending", Class: Explained, Of: "order", Title: "Too recent to judge", Why: "{tool} may still have been working on them when the file was made. The whole period is left out, received or not.", Do: "Compare again with a file exported later."},
	{Key: "period", Class: Explained, Of: "order", Title: "Days the file does not cover", Why: "The file of {tool} begins later or ends earlier than the orders.", Do: "Export both files for the same days."},
	{Key: "refund", Class: Explained, Of: "order", Title: "Partly refunded orders", Why: "The amount in {tool} lies between the order before and after the refund. GA4 reports show revenue after refunds."},
	{Key: "excluded_hits", Class: Explained, Of: "purchase", Title: "Purchases of orders that are left out", Why: "They were sent before the order was cancelled or refunded, or belong to a test. That is no error."},
	{Key: "outside", Class: Explained, Of: "purchase", Title: "Purchases from other days", Why: "They are from days the orders file does not cover."},
}

// loadedText is what differs when the purchases were loaded from the tool and there is no file.
var loadedText = map[string]Group{
	"missing": {Why: "The shop has these orders and their money; {tool} has no purchase with their id. It was not sent, the visitor did not agree to tracking, a blocker stopped it, or it carries another id. The data cannot tell which.",
		Do: "Look a few up in the shop by their time. Do they share a payment method, a browser or a day? A test purchase of that kind shows whether the tag fires."},
	"unknown": {Why: "No order has this id. Test purchases look like this, and so does a purchase that is sent with another number than the order's.",
		Do: "Look them up in {tool} by their time. If it is a test, leave tests out of the live property."},
	"pending": {Why: "{tool} may still have been working on them when its data was loaded. The whole time is left out, received or not.", Do: "Wait: these days are loaded again by themselves."},
	"period":  {Title: "Days that were not loaded", Why: "The data of {tool} for these days is not here yet, so nothing can be said about these orders.", Do: "See the state of the connection on the reconciliation page."},
	"outside": {Why: "They are from days whose orders were not loaded."},
}

// groups collects items by key.
type groups struct {
	by     map[string]*Group
	max    int
	fill   *strings.Replacer
	partly string         // why the file lacks rows
	loaded bool           // there is no file: the purchases were loaded from the tool
	zone   *time.Location // of the orders: the day of a purchase is told in it
	texts  []Group
}

func newGroups(tool string, max int) *groups {
	return &groups{by: map[string]*Group{}, max: max, texts: groupText, fill: strings.NewReplacer("{tool}", tool)}
}

// incomplete moves the orders without a purchase to what is not clear: rows are missing from the file.
func (g *groups) incomplete(why string) {
	g.partly = why
}

func (g *groups) add(key string, it Item) *Group {
	x := g.by[key]
	if x == nil {
		i := slices.IndexFunc(g.texts, func(t Group) bool { return t.Key == key })
		t := g.texts[i]
		x = &t
		if n, ok := loadedText[key]; ok && g.loaded {
			x.Title, x.Why, x.Do = cmp.Or(n.Title, x.Title), cmp.Or(n.Why, x.Why), cmp.Or(n.Do, x.Do)
		}
		for _, s := range []*string{&x.Title, &x.Why, &x.Do} {
			*s = g.fill.Replace(*s)
		}
		if key == "missing" && g.partly != "" {
			x.Class = Unclear
			x.Why = "There is no purchase with their id, but not all purchases are there: " + g.partly + "."
			x.Do = "Compare with the BigQuery export, which holds every purchase."
		}
		x.Items = []Item{}
		g.by[key] = x
	}
	x.Count++
	if len(x.Items) < g.max {
		x.Items = append(x.Items, it)
	}
	return x
}

func (g *groups) order(key string, o *Order, id, tool, why string) {
	it := Item{ID: Mask(id), Line: o.Line, Day: o.Created.Format(time.DateOnly), Tool: tool, Why: why}
	if o.Line == 0 && o.Precision == Exact { // no file to look it up in: the time leads to it in the shop
		it.Day = o.Created.Format("2006-01-02 15:04")
	}
	if o.AmountNote == "" {
		it.Order = Amount{o.Currency, o.Revenue}.String()
	}
	x := g.add(key, it)
	if o.AmountNote == "" {
		x.Value.Add(o.Currency, o.Revenue)
	}
}

func (g *groups) hit(key string, h Hit, why string) {
	it := Item{ID: Mask(h.RawTxnID), ToolLine: h.Line, Why: why}
	if h.HasValue {
		it.Tool = Amount{h.Currency, h.Value}.String()
	}
	if !h.Time.IsZero() {
		at := h.Time
		if h.Precision == Exact && g.zone != nil {
			at = at.In(g.zone)
		}
		it.Day = at.Format(time.DateOnly)
		if h.Line == 0 && h.Precision == Exact {
			it.Day = at.Format("2006-01-02 15:04")
		}
	}
	g.add(key, it)
}

func (g *groups) count(key string) int {
	if x := g.by[key]; x != nil {
		return x.Count
	}
	return 0
}

func (g *groups) list() []Group {
	out := []Group{}
	for _, t := range g.texts {
		if x := g.by[t.Key]; x != nil {
			x.Value = x.Value.tidy()
			slices.SortStableFunc(x.Items, func(a, b Item) int { return cmp.Or(cmp.Compare(a.Line, b.Line), cmp.Compare(a.Day, b.Day)) })
			out = append(out, *x)
		}
	}
	return out
}

// Mask shows the end of an id, never all of it: reports are passed on, and an id leads to a customer.
func Mask(id string) string {
	id = strings.TrimLeft(strings.TrimSpace(id), "#")
	if id == "" {
		return "(no id)"
	}
	if strings.Contains(id, "@") {
		return "(an email address)"
	}
	r := []rune(id)
	return "•••" + string(r[len(r)-min(4, len(r)/2):])
}
