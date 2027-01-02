package api

import (
	"errors"
	"net/http"

	"tagproof/server/internal/store"
)

// uiStart offers the four checks and says what each one needs and leaves out.
func (s *Server) uiStart(w http.ResponseWriter, r *http.Request) {
	s.startPage(w, r, 200, auditStart{})
}

func (s *Server) startPage(w http.ResponseWriter, r *http.Request, code int, typed auditStart) {
	const show = 5
	projects, err1 := s.Store.ListProjects(r.Context())
	all, err2 := s.Store.ListAudits(r.Context(), 100)
	if err := errors.Join(err1, err2); err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	var audits, plans []store.Audit
	seen := map[string]bool{}
	for i := range all { // newest first: an older audit of the same site is no baseline
		a := &all[i]
		if len(audits) == show && len(plans) == show {
			break
		}
		if !a.Done() || seen[a.URL] {
			continue
		}
		seen[a.URL] = true
		if len(plans) < show {
			plans = append(plans, *a)
		}
		if len(audits) < show && a.ProjectID == 0 && a.ForProject == 0 && s.auditView(a).CanFollow {
			audits = append(audits, *a)
		}
	}
	d := s.page(r, "What do you want to check?", "new")
	d["Projects"], d["MoreProjects"], d["Audits"] = projects[:min(show, len(projects))], len(projects) > show, audits
	d["Plans"] = plans
	if len(all) > 0 && !all[0].Public {
		d["Latest"] = &all[0]
	} else if len(all) > 0 {
		if a, err := s.Store.LatestPrivateAudit(r.Context()); err == nil {
			d["Latest"] = a
		}
	}
	d["NewShop"] = len(projects) == 0
	s.allowance(r, d)
	typed.into(d)
	s.renderCode(w, code, "start", d)
}

// checkKind is what one of the four checks looks at, as a row of a sheet.
type checkKind struct {
	Kind string
	Cols []checkStep
}

type checkStep struct {
	sheetCol
	Patch patch
	Word  string
}

func looksAt(kind string) checkKind {
	k := checkKind{Kind: kind}
	ok := patch{Class: "ok", Inks: []inkMark{{Key: "y"}, {Key: "c", At: 1}}}
	last := map[string]string{"website": "never ordered", "release": "with a test order, if the owner permits", "orders": "every real order, by its number", "daily": "never ordered"}[kind]
	for i, c := range []sheetCol{{"Before the cookie answer", "must stay empty", ""}, {"After a refusal", "must stay empty", ""}, {"Any page", "", "cut"}, {"Product page", "", ""}, {"Add to cart", "", ""}, {"Checkout", "", ""}, {"Purchase", "", "out"}} {
		s := checkStep{sheetCol: c, Patch: ok}
		if i < 2 {
			s.Patch = patch{Class: "clear"}
		}
		switch {
		case i == 6:
			s.Word = last
			if kind == "website" || kind == "daily" {
				s.Patch = patch{Class: "off"}
			}
		case kind == "orders":
			s.Patch, s.Word = patch{Class: "off"}, "not looked at"
		}
		k.Cols = append(k.Cols, s)
	}
	return k
}
