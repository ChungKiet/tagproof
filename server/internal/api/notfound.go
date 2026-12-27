package api

import (
	"net/http"
	"strings"
)

// Handlers answer an unknown address with one plain line, which is right for programs. Somebody with a browser gets a page
// with a way back. It says the same whether something never existed or belongs to others.

type findable struct {
	http.ResponseWriter
	page func()
	gone bool
}

func (f *findable) WriteHeader(code int) {
	if code == http.StatusNotFound && !f.gone && strings.HasPrefix(f.Header().Get("Content-Type"), "text/plain") {
		f.gone = true
		f.page()
		return
	}
	f.ResponseWriter.WriteHeader(code)
}

func (f *findable) Write(b []byte) (int, error) {
	if f.gone { // the plain line
		return len(b), nil
	}
	return f.ResponseWriter.Write(b)
}

func (f *findable) Unwrap() http.ResponseWriter { return f.ResponseWriter }

func (s *Server) kindly(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (r.Method != http.MethodGet && r.Method != http.MethodHead) || !strings.Contains(r.Header.Get("Accept"), "text/html") {
			h.ServeHTTP(w, r)
			return
		}
		h.ServeHTTP(&findable{ResponseWriter: w, page: func() {
			w.Header().Del("Content-Length")
			s.renderCode(w, http.StatusNotFound, "notfound", s.page(r, "Not found", ""))
		}}, r)
	})
}
