package api

import (
	"fmt"
	"html/template"
	"regexp"
	"slices"
	"strings"
	"time"

	"tagproof/server/internal/scanner"
	"tagproof/server/internal/store"
)

// What is checked, as a sheet to sign: a row for each tool and a square for each step at which it has to be told. It is
// drawn from the same words as the full list below it, and holds nothing the list does not say.

type proofCell struct {
	Patch    patch
	Event    string // the name the tool gives it
	With     string // what has to be sent along
	Plain    string // for who does not know these names
	Word     string // when there is no event in the square
	New      string // New or Changed, since the version that was approved
	Quiet    bool   // the picture says it: the word is only read out
	Turn, At int    // its turn when the ink runs in
}

type proofRow struct {
	Tool  sheetTool
	Cells []proofCell
}

type proof struct {
	Cols []sheetCol
	Rows []proofRow
	Down bool // too many steps to stand beside each other
}

// Steps are the same squares the other way round, for a narrow screen.
func (m *proof) Steps() (out []struct {
	Col   sheetCol
	Cells []proofCell
}) {
	for j, c := range m.Cols {
		x := struct {
			Col   sheetCol
			Cells []proofCell
		}{Col: c}
		for _, r := range m.Rows {
			x.Cells = append(x.Cells, r.Cells[j])
		}
		out = append(out, x)
	}
	return out
}

var (
	reRule     = regexp.MustCompile(`^([a-zA-Z_][\w.]*)(?::.*)?$`)
	plainSteps = map[string]string{"Any page": "the page was opened", "Product page": "the product was viewed", "Add to cart": "it went in the cart", "Checkout": "the checkout was started", "Purchase": "an order was placed"}
)

// strict says whether anything is checked about the cookie answer, refuses whether a visit refuses them.
func strict(b *scanner.Baseline) bool {
	return len(b.Cookies) > 0 && !strings.HasPrefix(b.Cookies[0], "Tracking may start at once")
}

func refuses(b *scanner.Baseline) bool {
	return !slices.ContainsFunc(b.Cookies, func(s string) bool { return strings.HasPrefix(s, "No visit refuses cookies") })
}

// withOf names what has to be sent along with an event.
func withOf(must []string) string {
	var out []string
	for _, m := range must {
		name := ""
		if g := reRule.FindStringSubmatch(m); g != nil {
			name = g[1]
		} else if strings.HasPrefix(m, "the products") && !strings.Contains(m, "if they are sent") || strings.Contains(m, " products or more") {
			name = "products"
		} else if m == "an event id" {
			name = "event id"
		}
		if name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return strings.Join(out, ", ")
}

// needs says whether a missing event would be reported.
func needs(r scanner.Requirement) bool { return !r.Optional && len(r.On) > 0 }

func proofOf(b, was *scanner.Baseline) *proof {
	type key struct{ vendor, step string }
	cells := map[key]scanner.Requirement{}
	var vendors, extra []string
	for _, r := range b.Requirements {
		vendor, step, _ := stepOf(r.ID)
		if vendor == "" {
			vendor = r.Tool
		}
		if _, taken := cells[key{vendor, step}]; taken { // a second one of the same step keeps its own name
			step = r.Label
			for n := 2; ; n++ {
				if _, taken := cells[key{vendor, step}]; !taken {
					break
				}
				step = fmt.Sprintf("%s, %d", r.Label, n)
			}
		}
		if plainSteps[step] == "" && !slices.Contains(extra, step) {
			extra = append(extra, step)
		}
		if !slices.Contains(vendors, vendor) {
			vendors = append(vendors, vendor)
		}
		cells[key{vendor, step}] = r
	}
	slices.SortStableFunc(vendors, func(a, b string) int { return vendorRank(a) - vendorRank(b) })
	m := &proof{}
	quiet := 0
	if strict(b) {
		m.Cols, quiet = append(m.Cols, sheetCol{"Before the cookie answer", "must stay empty", ""}, sheetCol{"After a refusal", "must stay empty", ""}), 2
	}
	stops := []string{}
	for _, st := range steps[:len(steps)-1] {
		stops = append(stops, st.Name)
	}
	stops = append(append(stops, extra...), steps[len(steps)-1].Name)
	for i, st := range stops {
		c := sheetCol{Name: st}
		if i == 0 && quiet > 0 {
			c.Class = "cut"
		}
		if i == len(stops)-1 {
			c.Class = "out"
		}
		m.Cols = append(m.Cols, c)
	}
	m.Down = len(m.Cols) > maxAcross
	for i, v := range vendors {
		ink := inkMark{Key: inkOf(v, i), At: i}
		row := proofRow{Tool: sheetTool{ink.Key, vendorLabel(v)}}
		for j := range quiet {
			c := proofCell{Patch: patch{Class: "clear"}, Word: "nothing may be sent", Quiet: true}
			if strings.Contains(b.Cookies[0], "only Google may send") && (v == "ga4" || v == "gads") {
				c.Word = "only a signal that storage is denied"
			}
			if j == 1 && !refuses(b) {
				c = proofCell{Patch: patch{Class: "off"}, Word: "no visit refuses cookies"}
			}
			row.Cells = append(row.Cells, c)
		}
		for j, st := range stops {
			r, ok := cells[key{v, st}]
			if !ok {
				row.Cells = append(row.Cells, proofCell{Patch: patch{Class: "na"}, Word: "not on the list"})
				continue
			}
			c := proofCell{Turn: i, At: quiet + j, New: newSince(was, r)}
			if !needs(r) {
				c.Patch, c.Word = patch{Class: "off"}, "On the list, but no visit gets here"
				if st == "Purchase" {
					c.Word = "On the list, but no visit buys anything"
				}
			} else {
				c.Patch, c.Event, c.With = patch{Class: "want", Inks: []inkMark{ink}}, r.Event, withOf(r.Must)
				c.Plain = vendorLabel(v) + " is told that " + plainSteps[st]
				if plainSteps[st] == "" {
					c.Plain = vendorLabel(v) + " is told about “" + strings.ReplaceAll(r.Event, "_", " ") + "”"
				}
				if slices.ContainsFunc(r.Gaps, func(g string) bool { return strings.HasPrefix(g, "Only checked when a person") }) {
					c.Word = "only with a test order"
				}
			}
			row.Cells = append(row.Cells, c)
		}
		m.Rows = append(m.Rows, row)
	}
	return m
}

// newSince says what became of a requirement since the version that was approved.
func newSince(was *scanner.Baseline, r scanner.Requirement) string {
	if was == nil {
		return ""
	}
	for _, o := range was.Requirements {
		if o.ID == r.ID {
			if a, b := requirementFacts(o), requirementFacts(r); o.Name() != r.Name() || len(missingFrom(a, b))+len(missingFrom(b, a)) > 0 {
				return "Changed"
			}
			return ""
		}
	}
	return "New"
}

// checkedSteps are the steps of a visit at which something has to be told, and the tools that have to be told.
func checkedSteps(m *proof) (n int, tools []string, each bool) {
	each = true
	for j := range m.Cols {
		told := 0
		for _, r := range m.Rows {
			if r.Cells[j].Patch.Class == "want" {
				told++
				if !slices.Contains(tools, r.Tool.Name) {
					tools = append(tools, r.Tool.Name)
				}
			}
		}
		if told > 0 {
			n++
			each = each && told == len(m.Rows)
		}
	}
	return n, tools, each
}

func allOf(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// numberWord writes small numbers as words, as a sentence begins.
func numberWord(n int) string {
	if w := []string{"", "One", "Two", "Three", "Four", "Five", "Six", "Seven", "Eight", "Nine"}; n > 0 && n < len(w) {
		return w[n]
	}
	return fmt.Sprint(n)
}

// sayOfBaseline is the first line: whether somebody has said that the list is right.
func sayOfBaseline(p *store.Project, b *scanner.Baseline, m *proof, since time.Time, approved *store.PlanVersion, changes int, staff bool) shopSay {
	switch {
	case b == nil:
		return shopSay{"The list cannot be shown", "Scans cannot be compared with it until this is repaired."}
	case !staff:
		n, tools, each := checkedSteps(m)
		say := fmt.Sprintf("%d %s checked", n, plural(n, "step is", "steps are"))
		more := allOf(tools) + " " + plural(len(tools), "has", "have") + " to be told"
		if each && n > 1 {
			more += " at each one"
		}
		switch {
		case n == 0:
			more = "No step is required yet"
			if strict(b) {
				more += ", but nothing may be sent before the visitor agrees to cookies"
			}
		case strict(b):
			more += ", and nothing may be sent before the visitor agrees to cookies"
		}
		return shopSay{say, more + "."}
	case p.ApprovedAt != nil:
		return shopSay{fmt.Sprintf("Version %d is approved", p.Version), "Every scan is compared with this list. When anything in it changes, it becomes a new version that needs a new approval."}
	}
	use := "since " + moment(p.Timezone, &since)
	if approved == nil {
		return shopSay{"Nobody has approved this list", fmt.Sprintf("Every scan is compared with it. Read the sheet, then sign it. Version %d, in use %s.", p.Version, use)}
	}
	what := fmt.Sprintf("%s %s changed since version %d.", numberWord(changes), plural(changes, "thing", "things"), approved.Version)
	if changes == 0 {
		what = fmt.Sprintf("Only details changed since version %d, such as a selector, a wait or a comment.", approved.Version)
	}
	return shopSay{fmt.Sprintf("Version %d needs your approval", p.Version), what + " Scans use the new list already, " + use + "."}
}

// checkedOn says where and when every event is checked. alike: the same for all of them.
func checkedOn(b *scanner.Baseline, staff bool) (say string, alike bool) {
	var on, when []string
	same := true
	first := true
	for _, r := range b.Requirements {
		if !needs(r) {
			continue
		}
		if first {
			on, when, first = r.On, r.When, false
		}
		same = same && slices.Equal(on, r.On) && slices.Equal(when, r.When)
	}
	switch {
	case first:
		return "No visit gets to any of these events.", true
	case same && len(when) > 0:
		return allOf(on) + ", " + allOf(when) + ".", true
	case same:
		return allOf(on) + ".", true
	case staff:
		return allOf(b.Devices) + ". Not every event on each of them: see the exact rules below.", false
	}
	return allOf(b.Devices) + ".", false
}

// ---------- the visits ----------

type walkStep struct{ Name, Expects, Plain string }

type walk struct {
	Name, How string
	Steps     []walkStep
}

var (
	reAccepts = regexp.MustCompile(`(?i)^(accept|agree to|allow)\b.*\bcookies`)
	reRefuses = regexp.MustCompile(`(?i)^(refuse|reject|decline)\b.*\bcookies`)
	plainNoun = map[string]string{"Any page": "the page", "Product page": "the product", "Add to cart": "the cart", "Checkout": "the checkout", "Purchase": "the order"}
)

func walks(b *scanner.Baseline) (out []walk) {
	name := func(id string) string {
		for _, r := range b.Requirements {
			if r.ID == id {
				return r.Name()
			}
		}
		return id
	}
	for _, v := range b.Visits {
		w := walk{Name: v.Name, How: allOf(v.Devices)}
		refused := false
		for _, s := range v.Steps {
			x := walkStep{Name: s.Name}
			var yes, no, tools, nouns []string
			for _, e := range s.Expects {
				if id, not := strings.CutPrefix(e, "no "); not {
					no = append(no, name(id))
					continue
				}
				yes = append(yes, name(e))
				vendor, step, _ := stepOf(e)
				if t := vendorLabel(vendor); t != "" && !slices.Contains(tools, t) {
					tools = append(tools, t)
				}
				if n := plainNoun[step]; n == "" {
					nouns = append(nouns, "“"+step+"”")
				} else if !slices.Contains(nouns, n) {
					nouns = append(nouns, n)
				}
			}
			if len(yes) > 0 {
				x.Expects = strings.Join(yes, ", ")
				x.Plain = capital(allOf(tools)) + " " + plural(len(tools), "is", "are") + " told about " + allOf(nouns)
			}
			if len(no) > 0 {
				x.Expects = strings.TrimPrefix(x.Expects+"; not "+strings.Join(no, ", "), "; ")
				if x.Expects = capital(x.Expects); x.Plain == "" {
					x.Plain = "One signal may not be sent"
				}
			}
			if refused && len(s.Expects) == 0 && strict(b) {
				x.Expects, x.Plain = "Nothing may be sent", "Nothing may be sent"
			}
			if reAccepts.MatchString(s.Name) && !strings.Contains(w.How, "cookies") {
				w.How += ", accepts cookies"
			}
			if reRefuses.MatchString(s.Name) && !strings.Contains(w.How, "cookies") {
				refused = true
				w.How += ", refuses cookies"
			}
			w.Steps = append(w.Steps, x)
		}
		if v.Order {
			w.How += ", places one order when a person asks for it"
		}
		out = append(out, w)
	}
	return out
}

// ---------- the versions ----------

type versionRow struct {
	N             int
	Href          string
	Approved, Use string
}

func versionRows(p *store.Project, vs []store.PlanVersion) (out []versionRow) {
	approved := func(at *time.Time, by string) string {
		if at == nil {
			return "not approved"
		}
		if by != "" {
			by = " by " + by
		}
		return "approved" + by + ", " + longDay(p.Timezone, *at)
	}
	begin := func(i int) *time.Time { // the one before it was replaced by it
		if i < len(vs) {
			return &vs[i].ReplacedAt
		}
		return &p.CreatedAt
	}
	out = append(out, versionRow{N: p.Version, Approved: approved(p.ApprovedAt, p.ApprovedBy), Use: "in use since " + moment(p.Timezone, begin(0))})
	for i, v := range vs {
		then := map[string]string{"restore": "an earlier version came back", "upgrade": "new checks were added"}[v.Reason]
		if then == "" {
			then = "the settings were changed"
		}
		out = append(out, versionRow{N: v.Version, Href: fmt.Sprintf("/projects/%d/versions/%d", p.ID, v.ID), Approved: approved(v.ApprovedAt, v.ApprovedBy),
			Use: fmt.Sprintf("in use from %s until %s, then %s", moment(p.Timezone, begin(i+1)), moment(p.Timezone, &v.ReplacedAt), then)})
	}
	return out
}

func longDay(zone string, t time.Time) string { return inZone(zone, t).Format("2 January 2006") }

// breakable lets the name of an event continue on the next line where a word in it ends: begin_checkout, AddToCart.
func breakable(s string) template.HTML {
	var b strings.Builder
	prev := ' '
	for _, c := range s {
		if c >= 'A' && c <= 'Z' && prev >= 'a' && prev <= 'z' {
			b.WriteString("<wbr>")
		}
		b.WriteString(template.HTMLEscapeString(string(c)))
		if c == '_' {
			b.WriteString("<wbr>")
		}
		prev = c
	}
	return template.HTML(b.String())
}
