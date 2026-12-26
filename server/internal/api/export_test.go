package api

import "tagproof/server/internal/store"

// Row is a line of the tables of addresses, for tests that go through all of them.
type Row struct {
	Need    store.Role
	Pattern string
	Kind    string
}

func Rows(api bool) (out []Row) {
	s := &Server{}
	routes := s.uiRoutes()
	if api {
		routes = s.apiRoutes()
	}
	for _, r := range routes {
		out = append(out, Row{r.need, r.pattern, kindOf(r.pattern)})
	}
	return out
}
