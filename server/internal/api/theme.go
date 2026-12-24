package api

import (
	"net/http"
	"strings"
)

// The colour theme is a user preference kept in a cookie, so the server can
// render the chosen theme on the first paint (no flash, no inline script).
// "system" follows the operating system setting.

const themeCookie = "tagproof_theme"

var themes = []string{"system", "light", "dark"}

func validTheme(t string) bool {
	for _, v := range themes {
		if v == t {
			return true
		}
	}
	return false
}

// themeOf returns the theme saved for this browser, "system" by default.
func themeOf(r *http.Request) string {
	if c, err := r.Cookie(themeCookie); err == nil && validTheme(c.Value) {
		return c.Value
	}
	return "system"
}

// nextTheme is the theme the toggle switches to: system -> light -> dark -> system.
func nextTheme(t string) string {
	for i, v := range themes {
		if v == t {
			return themes[(i+1)%len(themes)]
		}
	}
	return "light"
}

// localPath keeps redirects on this server (the sign-in page included).
func localPath(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.HasPrefix(p, "/\\") {
		return "/"
	}
	return p
}

// uiTheme saves the theme and goes back to the page the toggle was on.
// It is public so the sign-in page can switch theme too; it only sets a
// display preference.
func (s *Server) uiTheme(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	t := r.FormValue("theme")
	if !validTheme(t) {
		http.Error(w, "unknown theme", http.StatusBadRequest)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: themeCookie, Value: t, Path: "/", MaxAge: 365 * 24 * 3600, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil})
	http.Redirect(w, r, localPath(r.FormValue("next")), http.StatusSeeOther)
}
