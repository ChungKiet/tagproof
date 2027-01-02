package api

import (
	"cmp"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"tagproof/server/internal/diff"
	"tagproof/server/internal/store"
)

// Problems as the two pages show them: a cause is everything of one kind in one shop, because one repair can end all of
// it, and a place is one problem of it, which somebody looks after.

// place is one problem on a card: a square above, a box to tick below.
type place struct {
	problemRow
	Short  string // where, in few words: "Phone, step 4"
	Patch  patch
	To     int64
	Who    string
	Hidden bool // not in the list the reader asked for
	I      int  // its turn when the squares are printed
}

// wording are the places about which the scan said the same.
type wording struct {
	Message string
	Places  []*place
	Notes   []noteLine
}

// Hidden says whether the filter leaves nothing of it.
func (w wording) Hidden() bool {
	return !slices.ContainsFunc(w.Places, func(p *place) bool { return !p.Hidden })
}

// Seen says what the line above the list cannot say for all: how this one came and went.
func (w wording) Seen() string {
	x := w.Places[0]
	if x.State != store.IncidentOpen || x.Times < 2 && x.Note == "" {
		return ""
	}
	out := ""
	if x.Times > 1 {
		out = fmt.Sprintf("Seen in %d %s. ", x.Problem().Seen, plural(x.Problem().Seen, "scan", "scans"))
		if x.Clean > 0 {
			out += fmt.Sprintf("Not seen in the last %d of %d clean scans it takes, because it came back before. ", x.Clean, x.Needed)
		}
	}
	if x.Note != "" {
		out += capital(x.Note) + "."
	}
	return strings.TrimSpace(out)
}

// Problem is the problem itself, where a field of the place has the same name.
func (p *place) Problem() store.Incident { return p.Incident }

type noteLine struct {
	store.Remark
	Drop string // where its delete button goes; empty: not for this reader
}

// cause is a card.
type cause struct {
	problemGroup
	Project *store.Project
	ID      string // of the card
	Kind    string // open, unchecked or gone
	Plain   [2]string
	Tools   string
	Where   string
	Pair    *fixPair
	Turn    string // what the square has to become
	Places  []*place
	Words   []wording
	By      string // who looks after it
	Open    bool   // the card that is open when the page arrives
	Hidden  bool
	Error   bool
	Repeat  bool
	Members []store.Member
	Give    int64 // whom the list of names starts with
	Me      int64
	Life    life
}

// N is how many places the reader sees.
func (c *cause) N() (n int) {
	for _, p := range c.Places {
		if !p.Hidden {
			n++
		}
	}
	return n
}

// Title is the name of the cause for this reader.
func (c *cause) Title(staff bool) string {
	if staff {
		return c.Label
	}
	return c.Plain[0]
}

// Patch is the square that stands for all of it.
func (c *cause) Patch() patch { return causePatch(c.Rows) }

// Oldest and Latest are the ends of its history.
func (c *cause) Oldest() *store.Incident { return c.Since() }
func (c *cause) Latest() *store.Incident {
	last := &c.Rows[0].Incident
	for i := range c.Rows {
		if c.Rows[i].LastScan > last.LastScan {
			last = &c.Rows[i].Incident
		}
	}
	return last
}

// SeenIn is in how many scans the place that was seen most often was seen.
func (c *cause) SeenIn() (n int) {
	for _, x := range c.Rows {
		n = max(n, x.Seen)
	}
	return n
}

// Long says that the places do not fit under the form: then they are folded.
func (c *cause) Long() bool { return len(c.Words) > 3 }

// toolsOf are the tools a problem is about. Cookies name their tools in brackets: "_ttp (TikTok Pixel)".
func toolsOf(x store.Incident) []string {
	out := vendorsOf(x.Finding)
	if x.Rule != "consent_violation" || !slices.Equal(out, []string{"other"}) {
		return out
	}
	var named []string
	for _, v := range vendorOrder {
		if strings.Contains(x.Message, "("+vendorLabel(v)) {
			named = append(named, v)
		}
	}
	if len(named) > 0 {
		return named
	}
	return out
}

// Classes of squares for a problem: what its tool was told, as the guide of the pages explains it.
func squareOf(rule string) string {
	switch rule {
	case "consent_violation", "server_consent_violation", "unexpected_event", "unplanned_event":
		return "early"
	case "missing_event", "never_observed", "server_event_missing", "gtm_tag_not_sent":
		return "none"
	case "duplicate_event", "duplicate_transaction", "server_double_count":
		return "twice"
	case diff.StepFailed, diff.NotChecked, "could_not_run":
		return "off"
	}
	return "framed"
}

// causePatch draws some problems of one kind as one square.
func causePatch(rows []problemRow) patch {
	p := patch{Class: squareOf(rows[0].Rule)}
	if p.Class == "off" {
		p.Bad = rows[0].Kind != store.KindCheck
		return p
	}
	var tools []string
	for _, x := range rows {
		for _, v := range toolsOf(x.Incident) {
			if !slices.Contains(tools, v) {
				tools = append(tools, v)
			}
		}
	}
	slices.SortStableFunc(tools, func(a, b string) int { return vendorRank(a) - vendorRank(b) })
	for i, v := range tools {
		ink := inkMark{Key: inkOf(v, i), At: i}
		if at := slices.Index(vendorOrder[:3], v); at >= 0 {
			ink.At = at
		}
		switch p.Class {
		case "none":
			ink.State = "miss"
		case "twice":
			ink.State = "dbl"
		}
		p.Inks = append(p.Inks, ink)
	}
	return p
}

// solidOf is a square after the repair.
func solidOf(now patch) patch {
	out := patch{Class: "ok"}
	for _, k := range now.Inks {
		out.Inks = append(out.Inks, inkMark{Key: k.Key, At: k.At})
	}
	return out
}

// mended is that square after the repair, and what has to become of it in words.
func mended(now patch, rule string) (patch, string) {
	then := solidOf(now)
	switch now.Class {
	case "early":
		say := "The square has to be empty: nothing is sent here."
		if privacyRules[rule] {
			say = "The square has to be empty: nothing is sent until the visitor agrees."
		}
		return patch{Class: "clear"}, say
	case "none":
		return then, "The square has to turn solid: " + plural(len(now.Inks), "the tool is told, once.", "every tool is told, once.")
	case "twice":
		return then, "The square has to turn solid: the tool is told once."
	}
	say := map[string]string{
		"wrong_type": "the tool gets a number it can add up.", "pii_leak": "the tool gets the event without personal data.", "server_unhashed_pii": "the tool gets personal data only hashed.",
		"missing_param": "the tool gets everything that was agreed.", "missing_items": "the tool gets the products too.", "consent_not_updated": "the tools hear what the visitor chose.",
		"cross_tool_mismatch": "all tools get the same amount.", "inconsistent": "all tools get the same amount.", "hit_outside_gtm": "the tool is told through the tag manager.",
	}[rule]
	return then, "The square has to turn solid: " + cmp.Or(say, "the tool gets what was agreed.")
}

// ---------- where ----------

// visitWords are short names for the visits TagProof writes itself.
var visitWords = map[string]string{"Visit on a computer": "Computer", "Visit on a phone": "Phone", "Visit on a tablet": "Tablet", "Visitor refuses cookies": "Refuses cookies"}

func (p problemRow) short() string {
	out := p.Journey
	if s := visitWords[p.Journey]; s != "" {
		out = s
	} else if p.Journey == "(all)" {
		out = "No visit"
	} else if p.Journey == "" {
		return "The whole scan"
	} else if p.Device != "" && p.Device != "(all)" {
		out += ", " + deviceRow(p.Device)
	}
	if s := p.StepText(); s != "" {
		out += ", " + s
	}
	return out
}

func deviceKind(d string) string {
	switch {
	case strings.HasPrefix(d, "iphone"), d == "android", d == "phone":
		return "the phone"
	case strings.HasPrefix(d, "desktop"), d == "computer":
		return "the computer"
	case strings.HasPrefix(d, "ipad"), d == "tablet":
		return "the tablet"
	}
	return deviceRow(d)
}

var (
	atStep    = map[string]string{"Any page": "on any page", "Product page": "on the product page", "Add to cart": "at add to cart", "Checkout": "at the checkout", "Purchase": "at the purchase"}
	paramRule = map[string]bool{"wrong_type": true, "invalid_value": true, "missing_param": true}
	reParam   = regexp.MustCompile(`^[a-z][a-z_]{1,29}$`)
)

// whereOf says in a few words where a cause is seen. devices is how many the shop is checked on, 0 when nobody knows.
func whereOf(rows []problemRow, devices int) string {
	var stops, params, kinds, visits []string
	add := func(list *[]string, s string) {
		if s != "" && !slices.Contains(*list, s) {
			*list = append(*list, s)
		}
	}
	before, after := false, false
	for _, x := range rows {
		if x.Event != "" {
			_, step, _ := stepOf(x.Event)
			add(&stops, step)
		}
		if parts := strings.Split(x.Fingerprint, "|"); paramRule[x.Rule] && len(parts) > 4 && reParam.MatchString(parts[4]) {
			add(&params, strings.ReplaceAll(parts[4], "_", " "))
		}
		if x.Device != "" && x.Device != "(all)" {
			add(&kinds, deviceKind(x.Device))
		}
		if x.Journey != "" && x.Journey != "(all)" {
			add(&visits, x.Journey)
		}
		before, after = before || strings.Contains(x.Message, "before the user answered"), after || strings.Contains(x.Message, "after the user rejected")
	}
	on := ""
	switch n := len(kinds); {
	case n == 0 || devices == 1:
	case devices == 2 && n == 2:
		on = ", on both devices"
	case devices > 2 && n == devices:
		on = fmt.Sprintf(", on all %d devices", n)
	default:
		on = ", on " + listOf(kinds)
	}
	switch rule := rows[0].Rule; {
	case rule == "consent_violation" && before && after:
		return "Before the cookie answer, and after a refusal"
	case rule == "consent_violation" && before:
		return "Before the cookie answer"
	case rule == "consent_violation" && after:
		return "After a refusal"
	case rule == "could_not_run":
		return "The whole scan"
	case len(params) > 0 && len(params) < 4 && len(stops) == 1:
		return "The " + listOf(params) + " " + cmp.Or(atStep[stops[0]], "of “"+stops[0]+"”")
	case len(stops) > 0:
		for i, s := range stops {
			if s == "Any page" {
				s = "Page views"
			}
			if atStep[stops[i]] != "" && i > 0 {
				s = strings.ToLower(s)
			}
			stops[i] = s
		}
		if rule == diff.NotChecked {
			on = ""
		}
		return capital(listOf(stops)) + on
	case len(visits) > 0:
		return capital(listOf(visits))
	}
	return "The whole scan"
}

// ---------- causes of a shop ----------

// view is what the cards need to know about their reader and the shop.
type causeView struct {
	box     func(store.Subject, string, string, string) *workBox
	members []store.Member
	me      int64
	owner   bool
}

func (s *Server) causeView(r *http.Request, project int64) (causeView, error) {
	box, err := s.boxes(r, project, 0, "")
	v := causeView{box: box}
	if err != nil || !can(r.Context(), analyst) {
		return v, err
	}
	a := accessOf(r)
	if a.User != nil {
		v.me = a.User.ID
	}
	v.owner = a.Role.Can(owner)
	v.members, err = s.workers(r)
	return v, err
}

// causes makes the cards of one list of a shop. kind is open, unchecked or gone.
// devices is how many the shop is checked on, 0 when nobody knows.
func (v causeView) causes(p *store.Project, devices int, rows []problemRow, kind string) []*cause {
	rows = onProject(v.box, rows)
	var groups []problemGroup
	if kind == "gone" { // repaired together, so told together
		at := map[string]int{}
		for _, x := range rows {
			key := fmt.Sprint(x.Label, x.State, x.EndScan)
			i, ok := at[key]
			if !ok {
				i = len(groups)
				at[key] = i
				groups = append(groups, problemGroup{Label: x.Label})
			}
			groups[i].Rows = append(groups[i].Rows, x)
		}
	} else {
		groups = groupProblems(rows)
	}
	var out []*cause
	for _, g := range groups {
		c := &cause{problemGroup: g, Project: p, Kind: kind, ID: fmt.Sprintf("c%d", g.Rows[0].ID), Plain: g.Plainly(), Where: whereOf(g.Rows, devices), Me: v.me, Members: v.members}
		if g.Rows[0].Rule == diff.NotChecked {
			c.Plain = [2]string{"Something required was not checked", "Nobody knows yet whether it is recorded."}
			if c.Where == "Purchase" {
				c.Plain = [2]string{"Purchases were not checked", "Nobody knows yet whether they are recorded."}
			}
		}
		var tools []string
		for _, x := range g.Rows {
			for _, t := range toolsOf(x.Incident) {
				if t != "other" && !slices.Contains(tools, t) {
					tools = append(tools, t)
				}
			}
		}
		slices.SortStableFunc(tools, func(a, b string) int { return vendorRank(a) - vendorRank(b) })
		for i, t := range tools {
			tools[i] = vendorLabel(t)
		}
		c.Tools = strings.Join(tools, ", ")
		if now := c.Patch(); now.Class != "off" && kind == "open" {
			then, turn := mended(now, g.Rows[0].Rule)
			c.Pair, c.Turn = &fixPair{Where: c.Where, Now: now, Then: then}, turn
		}
		var people []string
		common, mixed, nobody := int64(0), false, false
		for i, x := range g.Rows {
			pl := &place{problemRow: x, Short: x.short(), Patch: causePatch(g.Rows[i : i+1])}
			if x.Work != nil {
				pl.To = x.Work.To()
				if x.Work.Task != nil {
					pl.Who = x.Work.Task.Name
				}
			}
			if pl.Who == "" {
				nobody = true
			} else if !slices.Contains(people, pl.Who) {
				people = append(people, pl.Who)
			}
			if i == 0 {
				common = pl.To
			}
			mixed = mixed || pl.To != common
			c.Error, c.Repeat = c.Error || x.Severity == "error" && kind == "open", c.Repeat || x.Times > 1 && kind == "open"
			c.Places = append(c.Places, pl)
			w := slices.IndexFunc(c.Words, func(w wording) bool { return w.Message == x.Message })
			if w < 0 {
				w = len(c.Words)
				c.Words = append(c.Words, wording{Message: x.Message})
			}
			c.Words[w].Places = append(c.Words[w].Places, pl)
			if x.Work == nil {
				continue
			}
			for _, n := range x.Work.Notes {
				if slices.ContainsFunc(c.Words[w].Notes, func(o noteLine) bool { return o.ID == n.ID }) {
					continue
				}
				line := noteLine{Remark: n}
				if v.owner || v.me != 0 && n.UserID == v.me {
					line.Drop = x.Work.At + "/notes/drop"
				}
				c.Words[w].Notes = append(c.Words[w].Notes, line)
			}
		}
		if c.By = strings.Join(people, ", "); c.By == "" {
			c.By = "Nobody"
		} else if nobody {
			c.By += ", part of it"
		}
		if c.Give = common; mixed || common == 0 {
			c.Give = v.first()
		}
		out = append(out, c)
	}
	return out
}

// first is whose name stands in the list of a cause nobody looks after: who works on problems takes them, an owner gives
// them away.
func (v causeView) first() int64 {
	if v.owner {
		for _, m := range v.members {
			if m.ID != v.me {
				return m.ID
			}
		}
	}
	return v.me
}

func places(list []*cause) (n int) {
	for _, c := range list {
		n += len(c.Places)
	}
	return n
}

// ---------- which ones ----------

// sift is the row above a list: whose problems, and which of them.
type sift struct {
	Path                    string
	Whose                   string // "", me or nobody
	Errors, Repeat          bool
	Me                      int64
	Team                    bool // there are names to give problems to
	All, Mine, Nobody       int
	NErrors, NRepeat, Shown int
}

func (s *Server) siftOf(r *http.Request, v causeView) sift {
	f := sift{Path: r.URL.Path, Me: v.me, Team: len(v.members) > 0}
	if who := r.URL.Query().Get("who"); f.Team && (who == "nobody" || who == "me" && v.me != 0) {
		f.Whose = who
	}
	for _, x := range r.URL.Query()["focus"] {
		f.Errors, f.Repeat = f.Errors || x == "errors", f.Repeat || x == "repeat"
	}
	return f
}

// To is the address of the same list for somebody else's problems.
func (f sift) To(whose string) string {
	q := ""
	if f.Errors {
		q += "&focus=errors"
	}
	if f.Repeat {
		q += "&focus=repeat"
	}
	if whose != "" {
		q += "&who=" + whose
	}
	if q != "" {
		q = "?" + q[1:]
	}
	return f.Path + q + "#list"
}

func (f sift) On() bool { return f.Whose != "" || f.Errors || f.Repeat }

// apply counts what there is and hides what was not asked for.
func (f *sift) apply(list []*cause) {
	for _, c := range list {
		n := 0
		for _, p := range c.Places {
			f.All++
			mine, nobody := f.Me != 0 && p.To == f.Me, p.To == 0
			if mine {
				f.Mine++
			}
			if nobody {
				f.Nobody++
			}
			if p.Severity == "error" {
				f.NErrors++
			}
			if p.Times > 1 {
				f.NRepeat++
			}
			if p.Hidden = f.Whose == "me" && !mine || f.Whose == "nobody" && !nobody; !p.Hidden {
				n++
			}
		}
		if c.Hidden = n == 0 || f.Errors && !c.Error || f.Repeat && !c.Repeat; !c.Hidden {
			f.Shown += n
		}
	}
}

// openFirst opens the first card that is not hidden.
func openFirst(lists ...[]*cause) {
	for _, l := range lists {
		for _, c := range l {
			if !c.Hidden {
				c.Open = true
				return
			}
		}
	}
}

// ---------- who looks after what ----------

// heap is a cause on the board of one person: a square for each place, and the pen around them.
type heap struct {
	ID, Label, Shop string
	Places          []*place
	More            int
	Loop            bool // the pen goes around what is still open
}

type lane struct {
	To    int64
	Name  string
	You   bool
	N     int
	Heaps []heap
	Empty string
}

// heapMost is how many squares of one cause are drawn. More of them say nothing more.
const heapMost = 40

func heapOf(c *cause, places []*place, label string, shops bool) heap {
	h := heap{ID: c.ID, Label: label, Places: slices.Clone(places), Loop: true}
	if shops {
		h.Shop = c.Project.Name
	}
	if n := len(places); n > heapMost {
		h.Places, h.More = places[:heapMost], n-heapMost
	}
	return h
}

// lanes puts the open problems to whoever looks after them.
func (v causeView) lanes(list []*cause, shops bool) []lane {
	out := []lane{{Name: "Nobody", Empty: "Somebody looks after every open problem."}}
	for _, m := range v.members {
		out = append(out, lane{To: m.ID, Name: m.Called(), You: m.ID == v.me, Empty: "Nothing to look after."})
	}
	n := 0
	for _, c := range list {
		byLane := map[int][]*place{}
		for _, p := range c.Places {
			at := slices.IndexFunc(out, func(l lane) bool { return l.To == p.To })
			if at < 0 { // somebody who may no longer change anything, and still has it
				at = len(out)
				out = append(out, lane{To: p.To, Name: p.Who})
			}
			byLane[at] = append(byLane[at], p)
		}
		for i := range out {
			if ps := byLane[i]; len(ps) > 0 {
				out[i].N += len(ps)
				out[i].Heaps = append(out[i].Heaps, heapOf(c, ps, c.Label, shops))
			}
		}
	}
	for i := range out {
		for _, h := range out[i].Heaps {
			for _, p := range h.Places {
				p.I = n
				n++
			}
		}
	}
	if len(out) > 7 { // a large team: only who has something, and the reader
		out = slices.DeleteFunc(out, func(l lane) bool { return l.N == 0 && !l.You && l.To != 0 })
	}
	return out
}

// seenRow is a cause on the board of who may only look.
type seenRow struct {
	*cause
	Heap heap
}

func seenRows(list []*cause, shops bool, staff bool) (out []seenRow) {
	n := 0
	for _, c := range list {
		h := heapOf(c, c.Places, c.Title(staff), shops)
		for _, p := range h.Places {
			p.I = n
			n++
		}
		out = append(out, seenRow{c, h})
	}
	return out
}

// goneHeaps are the squares of what was repaired: solid again, and off the board of whoever had them.
func goneHeaps(list []*cause, shops, staff bool) (out []heap) {
	n := 0
	for _, c := range list {
		h := heapOf(c, c.Places, c.Title(staff), shops)
		h.Loop = false
		for i, p := range h.Places {
			solid := *p
			solid.Patch, solid.I = solidOf(p.Patch), n
			h.Places[i] = &solid
			n++
		}
		out = append(out, h)
	}
	return out
}

// toolKey names the inks that are on a board.
func toolKey(list []*cause) (out []sheetTool) {
	seen := map[string]bool{}
	for _, v := range vendorOrder {
		for _, c := range list {
			for _, x := range c.Rows {
				if k := inkOf(v, 0); len(k) > 0 && !seen[v] && slices.Contains(toolsOf(x.Incident), v) {
					seen[v] = true
					out = append(out, sheetTool{k, vendorLabel(v)})
				}
			}
		}
	}
	return out
}

// guideOf explains the squares that are on a board: what each kind of square means, at most four of them.
type guideLine struct {
	Patch      patch
	Name, Says string
}

// The first four are shown when there is nothing better to choose: what is on the board comes before them.
var squareGuide = []guideLine{
	{patch{Class: "early", Inks: []inkMark{{Key: "y"}}}, "Small colour", "This tool was told too early, after a refusal, or for nothing."},
	{patch{Class: "framed", Inks: []inkMark{{Key: "y"}}}, "Framed colour", "It was told, but one value is wrong."},
	{patch{Class: "none"}, "Empty frame", "It happened, and this tool was not told."},
	{patch{Class: "twice", Inks: []inkMark{{Key: "y", State: "dbl"}}}, "Two sheets", "The same thing was told twice."},
	{patch{Class: "off"}, "Dashed", "The visit could not go on here, so nobody looked."},
	{patch{Class: "ok", Inks: []inkMark{{Key: "y"}, {Key: "c", At: 1}}}, "Solid", "The same visit was done again and the problem is gone."},
}

func guideOf(repaired bool, list []*cause) (out []guideLine) {
	there := map[string]bool{"ok": repaired}
	for _, c := range list {
		there[c.Patch().Class] = true
	}
	n := len(there)
	if !repaired {
		n--
	}
	for _, x := range squareGuide {
		if there[x.Patch.Class] {
			out = append(out, x)
		} else if x.Patch.Class != "off" && x.Patch.Class != "ok" && n < 4 {
			out = append(out, x)
			n++
		}
	}
	return out
}

// ---------- scan by scan ----------

const maxScans = 12 // columns

// lifeCell is one scan in the row of a cause. Patch is nil before it was seen and after it ended.
type lifeCell struct {
	Patch *patch
	Says  string
}

type life struct {
	Cells []lifeCell
	Just  bool // repaired in the last scan
}

// results are the last scans that say something, the oldest first. A scan that could not run is one of them: its column
// shows that nobody looked.
func results(scans []store.Scan) (out []store.Scan) {
	for _, sc := range scans {
		if sc.Done() && sc.Status != store.StatusCancelled && len(out) < maxScans {
			out = append(out, sc)
		}
	}
	slices.Reverse(out)
	return out
}

// live fills the row of a cause. found are the findings of each scan.
func (c *cause) live(scans []store.Scan, found map[int64][]diff.Finding) {
	from, end := c.Oldest().FirstScan, int64(0)
	if c.Kind == "gone" {
		end = c.Rows[0].EndScan
	}
	in := func(x problemRow, fs []diff.Finding) bool {
		return slices.ContainsFunc(fs, func(f diff.Finding) bool { return f.Fingerprint == x.Fingerprint })
	}
	if end == 0 { // it came back: what was seen of it before belongs to its history
		for _, sc := range scans {
			if slices.ContainsFunc(c.Rows, func(x problemRow) bool { return x.Times > 1 && in(x, found[sc.ID]) }) {
				from = min(from, sc.ID)
				break
			}
		}
	}
	solid := solidOf(c.Patch())
	off := patch{Class: "off"}
	for _, sc := range scans {
		cell := lifeCell{}
		switch {
		case sc.ID < from || end != 0 && sc.ID > end:
		case sc.ID == end && c.Rows[0].State == store.IncidentFixed:
			cell = lifeCell{&solid, "not seen any more, fixed"}
		case sc.ID == end:
			cell = lifeCell{&patch{Class: "shut"}, "closed"}
		case c.Rows[0].Kind == store.KindScanner:
			if sc.Status == store.StatusError {
				cell = lifeCell{&patch{Class: "off", Bad: true}, "could not run"}
			}
		case sc.Status == store.StatusError || c.Rows[0].Rule == diff.NotChecked:
			cell = lifeCell{&off, "not checked"}
		default:
			var seen []problemRow
			for _, x := range c.Rows {
				if in(x, found[sc.ID]) {
					seen = append(seen, x)
				}
			}
			if len(seen) > 0 {
				p := causePatch(seen)
				cell = lifeCell{&p, "seen"}
				break
			}
			unproven := diff.Absence(found[sc.ID])
			cell = lifeCell{&solid, "not seen"}
			if slices.ContainsFunc(c.Rows, func(x problemRow) bool { return unproven(x.Finding) != "" }) {
				cell = lifeCell{&off, "not checked"}
			}
		}
		c.Life.Cells = append(c.Life.Cells, cell)
	}
	c.Life.Just = end != 0 && len(scans) > 0 && scans[len(scans)-1].ID == end && c.Rows[0].State == store.IncidentFixed
}

// dayWords is "today", or the day.
func dayWords(zone string, t time.Time) string {
	l, now := inZone(zone, t), inZone(zone, time.Now())
	if l.Format(time.DateOnly) == now.Format(time.DateOnly) {
		return "today"
	}
	if l.Year() != now.Year() {
		return l.Format("2 January 2006")
	}
	return l.Format("2 January")
}

// Says is how things stand with a cause, in the row of its scans.
func (c *cause) Says(one bool) string {
	x := c.Rows[0]
	switch {
	case c.Kind == "gone":
		return fmt.Sprintf("%s in scan #%d, %s.", map[bool]string{true: "Fixed", false: "Closed"}[x.State == store.IncidentFixed], x.EndScan, dayWords(c.Project.Timezone, *x.EndAt))
	case c.Kind == "unchecked" && c.Where == "Purchase":
		return "No visit places an order, so nobody knows whether it works."
	case c.Kind == "unchecked":
		return "No visit gets to it, so nobody knows whether it works."
	}
	for _, x := range c.Rows {
		if x.Times > 1 {
			say := fmt.Sprintf("Came back in scan #%d, so it needs %d clean scans in a row.", x.FirstScan, x.Needed)
			if x.Clean > 0 {
				say += fmt.Sprintf(" %d %s done.", x.Clean, plural(x.Clean, "is", "are"))
			}
			return say
		}
	}
	old := c.Oldest()
	if one {
		l := inZone(c.Project.Timezone, old.FirstAt)
		return "Open since " + dayWords(c.Project.Timezone, old.FirstAt) + ", " + l.Format("15:04") + "."
	}
	return fmt.Sprintf("Open since scan #%d.", old.FirstScan)
}

// ---------- what was done ----------

// logLine is one line of the history; the same done again by the same person is one line.
type logLine struct {
	store.Activity
	N int
}

func merged(list []store.Activity, most int) (out []logLine) {
	for _, a := range list {
		if n := len(out); n > 0 && out[n-1].Who == a.Who && out[n-1].What == a.What {
			out[n-1].N++
			continue
		}
		if len(out) == most {
			break
		}
		out = append(out, logLine{a, 1})
	}
	return out
}
