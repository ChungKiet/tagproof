package api

import (
	"crypto/subtle"
	"net"
	"net/http"
	"strings"
)

// A server whose host gives it an address nobody can remember can stand behind a front with a better one, such as
// deploy/front. What the host in between says about visitor and address is then about the front, so the front says it
// itself, in headers that count only with the secret both of them know.
const (
	frontSecret  = "X-TagProof-Front"
	frontVisitor = "X-TagProof-Visitor"
)

func (s *Server) behindFront(h http.Handler) http.Handler {
	if s.Front == "" {
		return h
	}
	public := host(s.PublicURL)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		given, visitor := r.Header.Get(frontSecret), r.Header.Get(frontVisitor)
		r.Header.Del(frontSecret)
		r.Header.Del(frontVisitor)
		if subtle.ConstantTimeCompare([]byte(given), []byte(s.Front)) == 1 {
			r.Host = public
			if net.ParseIP(visitor) != nil {
				r.RemoteAddr = net.JoinHostPort(visitor, "0")
				r.Header.Del("X-Forwarded-For")
			}
		} else if via := r.Header.Get("X-Forwarded-Host"); via != "" && !strings.EqualFold(via, public) && forPeople(r) {
			// Somebody with the old address: a sign-in there would be a second one, and Google sends people back to the new one.
			http.Redirect(w, r, strings.TrimRight(s.PublicURL, "/")+r.URL.RequestURI(), http.StatusTemporaryRedirect)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// forPeople leaves out what programs call: they keep the address they were given.
func forPeople(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	for _, p := range []string{"/healthz", "/api/", "/hooks/", "/ingest/"} {
		if strings.HasPrefix(r.URL.Path, p) {
			return false
		}
	}
	return true
}
