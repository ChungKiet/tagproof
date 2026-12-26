package api

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"tagproof/server/internal/recon"
	"tagproof/server/internal/reconsvc"
	"tagproof/server/internal/store"
)

// Getting the two files of a comparison in: how to export them, which column is what, and what is wrong with them,
// before anything is compared. The file as it came is kept only until it is saved or an hour has passed; what is
// stored has the needed columns and no others.

const stagedFor = time.Hour

type importField struct {
	Key, Label, Help string
	Level            int // 0 needed, 1 worth having, 2 more
}

var orderFields = []importField{
	{"id", "Order number", "The one the website sends as transaction_id.", 0},
	{"created", "Order placed at", "", 0},
	{"revenue", "Order total", "What the customer paid.", 0},
	{"goods", "Goods only", "The subtotal, without shipping and tax. GA4 expects this amount.", 1},
	{"currency", "Currency", "", 1},
	{"status", "Status", "Cancelled, refunded and test orders are not counted.", 1},
	{"cancelled", "Cancelled at", "", 1},
	{"refunded", "Refunded amount", "", 1},
	{"tax", "Tax", "", 2}, {"shipping", "Shipping", "", 2},
	{"source", "Sales channel", "Orders of a shop counter never pass the website.", 2},
	{"payment", "Payment method", "Shows orders of the shop's test gateway.", 2},
	{"channel", "Marketing channel", "", 2}, {"device", "Device", "", 2}, {"browser", "Browser", "", 2},
}

var purchaseFields = []importField{
	{"id", "Order number", "transaction_id in GA4.", 0},
	{"value", "Value", "", 1}, {"currency", "Currency", "", 1}, {"time", "Time or day", "", 1},
	{"count", "Number of purchases", "Only in reports: how often the order was counted.", 1},
}

type importSelect struct {
	importField
	Value string
}

type importProblem struct {
	Line         int
	Column, Text string
}

type importRow struct{ ID, When, Total, Goods, Currency, Status string }

type importStep struct {
	Title, Href string
	Now, Done   bool
}

var reStaged = regexp.MustCompile(`^[a-z0-9]{20,40}(\.csv|\.jsonl|\.json|\.ndjson)$`)

func importURL(projectID int64, slot string) string {
	if slot == "" {
		return fmt.Sprintf("/projects/%d/recon/import", projectID)
	}
	return fmt.Sprintf("/projects/%d/recon/import/%s", projectID, slot)
}

// staged is the path of an uploaded file that waits to be saved. Its name is in the address of the page.
func (s *Server) staged(projectID int64, slot, token string) (string, error) {
	if !reStaged.MatchString(token) {
		return "", errors.New("upload the file again")
	}
	file := filepath.Join(reconsvc.UploadDir(s.DataDir, projectID), ".staged-"+slot+"-"+token)
	info, err := os.Stat(file)
	if err != nil || time.Since(info.ModTime()) > stagedFor {
		return "", errors.New("the uploaded file is no longer kept, it waits an hour at most. Upload it again")
	}
	return file, nil
}

func (s *Server) unstage(projectID int64, slot string) {
	old, _ := filepath.Glob(filepath.Join(reconsvc.UploadDir(s.DataDir, projectID), ".staged-"+slot+"-*"))
	for _, f := range old {
		if rest := strings.TrimPrefix(filepath.Base(f), ".staged-"+slot+"-"); !reStaged.MatchString(rest) {
			continue // tracked-a is not tracked-a-b
		}
		if err := os.Remove(f); err != nil {
			s.Log.Warn("staged file not removed", "project", projectID, "err", err)
		}
	}
}

// importSlot is the source an import page is about.
func importSlot(r *http.Request) (store.ReconSource, bool) {
	src, err := slotOf(r.PathValue("slot"))
	return src, err == nil && src.Role != "daily"
}

func fieldsOf(src store.ReconSource) []importField {
	if src.Role == "tracked" {
		return purchaseFields
	}
	return orderFields
}

// chosenIn reads the columns from the form. Only what differs from the names TagProof finds itself is a choice.
func chosenIn(v url.Values, src store.ReconSource, file string) map[string]string {
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()
	auto, err := recon.LookAt(f, src.Role == "tracked", nil)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	if !v.Has("c_id") { // the first look: as the last file of this source was read, where that fits
		for field, name := range src.Columns {
			if name == "" || slices.ContainsFunc(auto.Header, func(h string) bool { return strings.EqualFold(h, name) }) {
				out[field] = name
			}
		}
		return out
	}
	for _, x := range fieldsOf(src) {
		if name := v.Get("c_" + x.Key); name != auto.Columns[x.Key] && (name == "" || slices.Contains(auto.Header, name)) {
			out[x.Key] = name
		}
	}
	return out
}

func (s *Server) uiImport(w http.ResponseWriter, r *http.Request) {
	p := s.projectFor(w, r)
	if p == nil {
		return
	}
	src, ok := importSlot(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.renderImport(w, r, p, src, r.URL.Query(), 200, "")
}

// uiImportTool leads to the page of a tool named by hand.
func (s *Server) uiImportTool(w http.ResponseWriter, r *http.Request) {
	p := s.projectFor(w, r)
	if p == nil {
		return
	}
	name := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("tool")))
	if !reSourceName.MatchString(name) {
		s.renderImport(w, r, p, store.ReconSource{Role: "tracked", Name: "ga4"}, nil, 422, "Name of the tool: up to 20 letters without accents, digits, - and _.")
		return
	}
	http.Redirect(w, r, importURL(p.ID, "tracked-"+name), http.StatusSeeOther)
}

func (s *Server) renderImport(w http.ResponseWriter, r *http.Request, p *store.Project, src store.ReconSource, q url.Values, status int, msg string) {
	cfg, err := s.reconConfig(r.Context(), p.ID)
	if err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	slot := reconsvc.Slot(src)
	title := "The orders of the shop"
	if src.Role == "tracked" {
		title = "The purchases " + vendorLabel(src.Name) + " recorded"
	}
	d := s.page(r, title+" · "+p.Name, "projects")
	d["Project"], d["Tab"], d["Slot"], d["Src"], d["H1"], d["Error"] = p, "recon", slot, src, title, msg
	d["Steps"] = importSteps(cfg, p.ID, slot)
	d["Tracked"] = src.Role == "tracked"
	if i := slices.IndexFunc(cfg.Sources, func(x store.ReconSource) bool { return reconsvc.Slot(x) == slot && x.File != "" }); i >= 0 {
		d["Have"] = cfg.Sources[i]
	}
	if token := q.Get("file"); token != "" && msg == "" {
		file, err := s.staged(p.ID, slot, token)
		if err != nil {
			d["Error"] = sentence(err.Error())
		} else {
			src = sourceIn(cfg, src)
			src.Columns = chosenIn(q, src, file)
			if q.Has("zone") {
				src.Zone = q.Get("zone")
				if _, err := time.LoadLocation(src.Zone); err != nil {
					src.Zone = ""
				}
			}
			preview(d, p, src, file, token, q)
		}
	}
	s.renderCode(w, status, "recon-import", d)
}

func preview(d map[string]any, p *store.Project, src store.ReconSource, file, token string, q url.Values) {
	got, err := reconsvc.Read(file, src, p)
	d["File"], d["Token"] = got, token
	var bad *recon.Unreadable
	switch {
	case errors.As(err, &bad):
		var rows []importProblem
		for _, x := range bad.Problems {
			rows = append(rows, importProblem{x.Line, x.Column, x.Text})
		}
		d["Problems"], d["ProblemCount"] = rows, bad.Count
	case err != nil:
		d["Wrong"] = sentence(strings.TrimPrefix(strings.TrimPrefix(err.Error(), "orders: "), src.Name+": "))
	}
	if !got.Export && len(got.Look.Header) > 0 {
		var groups [3][]importSelect
		var seen strings.Builder
		for _, f := range fieldsOf(src) {
			x := importSelect{f, got.Look.Columns[f.Key]}
			groups[f.Level] = append(groups[f.Level], x)
			fmt.Fprintf(&seen, "%s=%s;", x.Key, x.Value)
		}
		d["Needed"], d["Useful"], d["More"] = groups[0], groups[1], groups[2]
		var lacks []string
		for _, x := range groups[0] {
			if x.Value == "" {
				lacks = append(lacks, strings.ToLower(x.Label))
			}
		}
		if err != nil && bad == nil && len(lacks) > 0 {
			d["Wrong"] = "No column was recognised as " + strings.Join(lacks, " or ") + ". Choose it below, then look again."
		}
		d["Seen"] = seen.String() + src.Zone
		d["Changed"] = q.Has("changed")
	}
	zone := reconsvc.ZoneOf(p, src)
	if got.NoZone || src.Zone != "" {
		d["Zone"], d["Zones"], d["ProjectZone"] = src.Zone, zones, zoneName(p.Timezone)
		if src.Zone != "" && !slices.Contains(zones, src.Zone) {
			d["Zones"] = append([]string{src.Zone}, zones...)
		}
	}
	when := func(t time.Time, prec recon.Precision) string {
		switch {
		case t.IsZero():
			return "–"
		case prec == recon.Day:
			return t.Format(time.DateOnly)
		}
		return t.In(zone).Format("2006-01-02 15:04")
	}
	money := func(v float64, has bool) string {
		if !has {
			return "–"
		}
		return strconv.FormatFloat(v, 'f', 2, 64)
	}
	var rows []importRow
	for _, o := range got.Orders[:min(5, len(got.Orders))] {
		rows = append(rows, importRow{recon.Mask(o.RawID), when(o.Created, o.Precision), money(o.Revenue, o.AmountNote == ""), money(o.Goods, o.HasGoods), orDash(o.Currency), orDash(o.Status)})
	}
	for _, h := range got.Purchases[:min(5, len(got.Purchases))] {
		rows = append(rows, importRow{ID: recon.Mask(h.RawTxnID), When: when(h.Time, h.Precision), Total: money(h.Value, h.HasValue), Currency: orDash(h.Currency)})
	}
	d["Rows"], d["Ready"] = rows, err == nil
}

func orDash(s string) string {
	if s == "" {
		return "–"
	}
	return s
}

func sentence(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func importSteps(cfg *store.ReconConfig, projectID int64, now string) []importStep {
	have := func(role string) (slot string) {
		for _, x := range cfg.Sources {
			if x.Role == role {
				return reconsvc.Slot(x)
			}
		}
		return ""
	}
	tool := have("tracked")
	second := tool
	if strings.HasPrefix(now, "tracked-") {
		second = now
	} else if second == "" {
		second = "tracked-ga4"
	}
	return []importStep{
		{"Orders of the shop", importURL(projectID, "orders"), now == "orders", have("orders") != ""},
		{"Purchases of the tool", importURL(projectID, second), strings.HasPrefix(now, "tracked-"), tool != ""},
		{"Compare", importURL(projectID, ""), now == "", false},
	}
}

// uiImportFile takes the file in and leads to the look at it.
func (s *Server) uiImportFile(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	p := s.projectFor(w, r)
	if p == nil {
		return
	}
	src, ok := importSlot(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxReconUpload+1<<20)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		s.renderImport(w, r, p, src, nil, 400, fmt.Sprintf("The upload broke off, or the file is larger than %d MB.", maxReconUpload>>20))
		return
	}
	defer r.MultipartForm.RemoveAll()
	f, h, err := r.FormFile("file")
	if err != nil {
		s.renderImport(w, r, p, src, nil, 422, "Choose a file first.")
		return
	}
	defer f.Close()
	slot := reconsvc.Slot(src)
	s.unstage(p.ID, slot)
	file, err := s.takeIn(p.ID, src, h.Filename, f, ".staged-"+slot+"-"+strings.ToLower(rand.Text())+"*")
	if err != nil {
		s.renderImport(w, r, p, src, nil, 422, sentence(err.Error())+".")
		return
	}
	token := strings.TrimPrefix(filepath.Base(file), ".staged-"+slot+"-")
	http.Redirect(w, r, importURL(p.ID, slot)+"?file="+url.QueryEscape(token), http.StatusSeeOther)
}

func (s *Server) uiImportDiscard(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	p := s.projectFor(w, r)
	if p == nil {
		return
	}
	src, ok := importSlot(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.unstage(p.ID, reconsvc.Slot(src))
	http.Redirect(w, r, importURL(p.ID, reconsvc.Slot(src)), http.StatusSeeOther)
}

// uiImportSave stores the file the way it was looked at.
func (s *Server) uiImportSave(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	p := s.projectFor(w, r)
	if p == nil {
		return
	}
	src, ok := importSlot(r)
	if !ok || r.ParseForm() != nil {
		http.NotFound(w, r)
		return
	}
	q := url.Values{}
	for k, v := range r.PostForm {
		if k == "file" || k == "zone" || strings.HasPrefix(k, "c_") {
			q[k] = v
		}
	}
	back := func(changed bool) {
		if changed {
			q.Set("changed", "1")
		}
		http.Redirect(w, r, importURL(p.ID, reconsvc.Slot(src))+"?"+q.Encode(), http.StatusSeeOther)
	}
	file, err := s.staged(p.ID, reconsvc.Slot(src), q.Get("file"))
	if err != nil {
		back(false) // the page says it
		return
	}
	if seen := r.PostForm.Get("seen"); seen != "" {
		var now strings.Builder
		for _, f := range fieldsOf(src) {
			fmt.Fprintf(&now, "%s=%s;", f.Key, q.Get("c_"+f.Key))
		}
		if now.String()+q.Get("zone") != seen {
			back(true) // nobody has seen yet what these columns hold
			return
		}
	}
	s.sources.Lock()
	defer s.sources.Unlock()
	cfg, err := s.reconConfig(r.Context(), p.ID)
	if err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	src = sourceIn(cfg, src)
	src.Columns = chosenIn(q, src, file)
	if zone := q.Get("zone"); q.Has("zone") {
		if _, err := time.LoadLocation(zone); err != nil {
			zone = ""
		}
		src.Zone = zone
	}
	put, err := s.keep(p, src, file)
	if err != nil {
		s.renderImport(w, r, p, src, nil, 422, sentence(err.Error())+".")
		return
	}
	if err := put(cfg); err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	if err := s.saveRecon(r.Context(), cfg); err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	s.unstage(p.ID, reconsvc.Slot(src))
	next := importURL(p.ID, "")
	if !slices.ContainsFunc(cfg.Sources, func(x store.ReconSource) bool { return x.Role == "tracked" }) {
		next = importURL(p.ID, "tracked-ga4")
	} else if !slices.ContainsFunc(cfg.Sources, func(x store.ReconSource) bool { return x.Role == "orders" }) {
		next = importURL(p.ID, "orders")
	}
	http.Redirect(w, r, next+"?done=file-saved", http.StatusSeeOther)
}

type pairRow struct {
	store.ReconSource
	Href string
	// What is known before the comparison.
	Common   [2]string // days in both files
	None     bool      // there is none
	Part     bool      // the tool's file covers only a part of the orders
	DaysOpen bool      // its file does not say which days it covers
	Recent   bool      // the newest orders may still be on their way
}

// uiImportCompare is the last step: what the files have in common.
func (s *Server) uiImportCompare(w http.ResponseWriter, r *http.Request) {
	p := s.projectFor(w, r)
	if p == nil {
		return
	}
	cfg, err := s.reconConfig(r.Context(), p.ID)
	if err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	d := s.page(r, "Compare · "+p.Name, "projects")
	d["Project"], d["Tab"], d["H1"], d["Config"] = p, "recon", "Compare the two files", cfg
	d["Steps"] = importSteps(cfg, p.ID, "")
	var orders *store.ReconSource
	for i, x := range cfg.Sources {
		if x.Role == "orders" {
			orders = &cfg.Sources[i]
		}
	}
	var tools []pairRow
	usable := 0
	for _, x := range cfg.Sources {
		if x.Role != "tracked" {
			continue
		}
		row := pairOf(orders, x)
		row.Href = importURL(p.ID, reconsvc.Slot(x))
		if !row.None {
			usable++
		}
		tools = append(tools, row)
	}
	d["Orders"], d["Tools"], d["Ready"] = orders, tools, orders != nil && usable > 0
	if orders != nil && cfg.WindowDays > 0 {
		from, e1 := time.Parse(time.DateOnly, orders.Days[0])
		to, e2 := time.Parse(time.DateOnly, orders.Days[1])
		d["Cut"] = e1 == nil && e2 == nil && to.Sub(from) >= time.Duration(cfg.WindowDays)*24*time.Hour
	}
	s.render(w, "recon-compare", d)
}

func pairOf(orders *store.ReconSource, tool store.ReconSource) pairRow {
	row := pairRow{ReconSource: tool}
	if orders == nil || tool.File == "" || tool.Uploaded == nil {
		return row
	}
	o, t := orders.Days, tool.Days
	row.DaysOpen = tool.Count > 0 && t[0] == ""
	if o[0] == "" || t[0] == "" {
		return row
	}
	row.Common = [2]string{max(o[0], t[0]), min(o[1], t[1])}
	row.None = row.Common[0] > row.Common[1]
	row.Part = !row.None && row.Common != o
	if last, err := time.Parse(time.DateOnly, o[1]); err == nil && !row.None {
		row.Recent = tool.Uploaded.Sub(last) < recon.ReportDelay+24*time.Hour
	}
	return row
}
