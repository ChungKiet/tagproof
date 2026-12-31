package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"

	"tagproof/server/internal/recon"
	"tagproof/server/internal/reconreport"
)

// The page of one reconciliation: how each share came about, and the orders behind every number.

const shownItems = 25

type groupRow struct {
	recon.Group
	Tool                      string
	LineOf                    string
	Purchases                 bool // the lines are those of the tool's file
	Shown                     []recon.Item
	More                      string // where the rest is
	Cut                       int    // how many of the rest are kept, if not all
	HasOrder, HasTool, HasWhy bool
}

type classRow struct {
	Title, About string
	Groups       []groupRow
}

type toolRow struct {
	recon.Destination
	Classes []classRow
	Changed []groupRow // since the comparison before
	Squares *orderSquares
	Look    []lookRow // where most of the missing orders are
}

// orderSquares draws every compared order as one square, and above maxSquares several orders as one.
type orderSquares struct {
	Ink   string
	Each  int // orders in one square
	Kinds []orderKind
}

type orderKind struct {
	Class, Name string // miss twice other same
	N           int
	Href        string
	Squares     []struct{}
}

const maxSquares = 400

// otherAmount counts the orders that carry another amount, currency or none and were not already counted as received twice.
func otherAmount(d recon.Destination) int {
	twice, other := map[string]bool{}, map[string]bool{}
	for _, key := range []string{"repeat", "value", "currency", "no_value"} {
		for _, g := range d.Groups {
			if g.Key != key {
				continue
			}
			if len(g.Items) < g.Count { // the list is cut, so the overlap is not known
				return min(d.Mismatched, d.Matched-min(d.Duplicated, d.Matched))
			}
			for _, x := range g.Items {
				if id := x.ID + " " + fmt.Sprint(x.Line, x.Day); key == "repeat" {
					twice[id] = true
				} else if !twice[id] {
					other[id] = true
				}
			}
		}
	}
	return min(len(other), d.Matched-min(d.Duplicated, d.Matched))
}

// newOrderSquares counts no order twice, so that the kinds add up to the orders that were compared.
func newOrderSquares(d recon.Destination) *orderSquares {
	if d.Locked != "" || d.Orders == 0 {
		return nil
	}
	twice := min(d.Duplicated, d.Matched)
	other := otherAmount(d)
	o := &orderSquares{Ink: inkOf(d.Name, 0), Each: (d.Orders + maxSquares - 1) / maxSquares}
	name := vendorLabel(d.Name)
	for _, k := range []orderKind{
		{Class: "miss", Name: "not in " + name, N: d.Missing, Href: "missing"},
		{Class: "twice", Name: "told more than once", N: twice, Href: "repeat"},
		{Class: "other", Name: "with another amount or none", N: other},
		{Class: "same", Name: "the shop and " + name + " agree", N: d.Matched - twice - other},
	} {
		if k.N <= 0 {
			continue
		}
		if k.Href != "" {
			k.Href = "#" + d.Name + "-" + k.Href
		}
		k.Squares = make([]struct{}, (k.N+o.Each-1)/o.Each) // a kind that is there is seen
		o.Kinds = append(o.Kinds, k)
	}
	return o
}

var classAbout = map[string][2]string{
	recon.Check:     {"To look at", "the data shows that something differs"},
	recon.Unclear:   {"Not clear", "the data does not say enough"},
	recon.Explained: {"Explained", "no sign of a problem"},
}

func newGroupRow(runID int64, tool string, g recon.Group, max int) groupRow {
	row := groupRow{Group: g, Tool: vendorLabel(tool), LineOf: "Line in the orders file", Purchases: g.Of == "purchase", Shown: g.Items[:min(max, len(g.Items))]}
	if row.Purchases {
		row.LineOf = "Line in the " + row.Tool + " file"
	}
	if len(g.Items) > len(row.Shown) {
		row.More = fmt.Sprintf("/recon-runs/%d?group=%s-%s", runID, tool, g.Key)
		if g.Count > len(g.Items) {
			row.Cut = len(g.Items)
		}
	}
	for _, x := range row.Shown {
		row.HasOrder, row.HasTool, row.HasWhy = row.HasOrder || x.Order != "", row.HasTool || x.Tool != "", row.HasWhy || x.Why != ""
	}
	return row
}

func toolRows(runID int64, res *recon.Result) []toolRow {
	var out []toolRow
	for _, d := range res.Destinations {
		row := toolRow{Destination: d, Squares: newOrderSquares(d)}
		for _, c := range reconreport.Classes {
			cr := classRow{Title: classAbout[c.Key][0], About: classAbout[c.Key][1]}
			for _, g := range d.Groups {
				if g.Class == c.Key {
					cr.Groups = append(cr.Groups, newGroupRow(runID, d.Name, g, shownItems))
				}
			}
			row.Classes = append(row.Classes, cr)
		}
		if d.Since != nil {
			for _, g := range d.Since.Groups {
				row.Changed = append(row.Changed, newGroupRow(runID, d.Name, g, shownItems))
			}
		}
		out = append(out, row)
	}
	return out
}

// readRecon returns the comparison of a run, nil if it is from a version without lists.
func readRecon(dir string) (*recon.Result, error) {
	b, err := os.ReadFile(filepath.Join(dir, "report.json"))
	if err != nil {
		return nil, err
	}
	var rep struct {
		Recon json.RawMessage `json:"reconciliation"`
	}
	if err := json.Unmarshal(b, &rep); err != nil || rep.Recon == nil {
		return nil, err
	}
	var res recon.Result
	if json.Unmarshal(rep.Recon, &res) != nil || res.InFile == 0 && res.Orders > 0 {
		return nil, nil
	}
	return &res, nil
}

func (s *Server) uiReconRun(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	run, err := s.Store.GetReconRun(r.Context(), id)
	if err != nil || run.ReportDir == "" {
		http.NotFound(w, r)
		return
	}
	p, err := s.Store.GetProject(r.Context(), run.ProjectID)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	res, err := readRecon(run.ReportDir)
	if err != nil {
		http.NotFound(w, r) // the report was cleared away
		return
	}
	d := s.page(r, fmt.Sprintf("Reconciliation #%d · %s", run.ID, p.Name), "projects")
	d["Project"], d["Run"], d["Tab"] = p, run, "recon"
	if want := r.URL.Query().Get("group"); want != "" {
		var only *groupRow
		if res != nil {
			for _, t := range res.Destinations {
				all := t.Groups
				if t.Since != nil {
					all = slices.Concat(all, t.Since.Groups)
				}
				if i := slices.IndexFunc(all, func(g recon.Group) bool { return t.Name+"-"+g.Key == want }); i >= 0 {
					row := newGroupRow(run.ID, t.Name, all[i], len(all[i].Items))
					only = &row
				}
			}
		}
		if only == nil {
			http.NotFound(w, r)
			return
		}
		d["Only"] = only
	} else if res != nil {
		rows := toolRows(run.ID, res)
		for i := range rows {
			if rows[i].Look, err = s.look(r.Context(), p.ID, res, rows[i].Destination); err != nil {
				http.Error(w, "internal error", 500)
				return
			}
		}
		d["Result"], d["Tools"] = res, rows
	}
	s.render(w, "recon-run", d)
}
