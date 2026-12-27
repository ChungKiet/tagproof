package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"tagproof/server/internal/store"
)

// Who may do what. Every page and API call behind the sign-in is a row in routes.go with the role it needs. The gate finds
// out whose the project, audit or scan in the address is, and what the caller is there, before the handler runs. What it
// hands on is limited to that workspace (store.In), so a handler that forgets to ask finds nothing instead of the data of
// somebody else.

// access is who asks, and what they are in the workspace they ask about.
type access struct {
	User      *store.User        // nil: somebody with the token of the server, or a program
	Token     *store.AccessToken // a program of one workspace
	Role      store.Role
	Workspace *store.Workspace

	// did is what goes into the history if it worked; a handler that knows more than the table of routes changes it.
	did string
}

type accessKey struct{}

// accessOf is nil on the public pages.
func accessOf(r *http.Request) *access { return accessIn(r.Context()) }

func accessIn(ctx context.Context) *access {
	a, _ := ctx.Value(accessKey{}).(*access)
	return a
}

func withAccess(ctx context.Context, a *access) context.Context {
	return context.WithValue(ctx, accessKey{}, a)
}

// can says whether whoever asks may do what needs this role.
func can(ctx context.Context, need store.Role) bool {
	a := accessIn(ctx)
	return a != nil && a.Role.Can(need)
}

// who names the caller in the history.
func (a *access) who() string {
	switch {
	case a.User != nil:
		return a.User.Called()
	case a.Token != nil:
		return "token " + a.Token.Name
	}
	return "server token"
}

// operator says that the caller holds the token of the server, or that it has none and only listens on this machine.
func (a *access) operator() bool { return a.User == nil && a.Token == nil }

const (
	workspaceCookie = "tagproof_workspace"
	workspaceHeader = "X-TagProof-Workspace"
)

// roleIn is what the caller is in a workspace, "" for nothing.
func (s *Server) roleIn(ctx context.Context, a *access, workspace int64) (store.Role, error) {
	switch {
	case a.operator():
		return store.Operator, nil
	case a.Token != nil:
		if a.Token.WorkspaceID == workspace {
			return a.Token.Role, nil
		}
		return "", nil
	}
	role, err := s.Store.RoleIn(ctx, workspace, a.User.ID)
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	return role, err
}

// kinds are the things with a number of their own in an address.
var kinds = []string{"projects", "audits", "scans", "recon-runs"}

// kindOf reads from a pattern such as "GET /api/scans/{id}" what the number in it is of.
func kindOf(pattern string) string {
	_, path, _ := strings.Cut(pattern, " ")
	segs := strings.Split(strings.TrimPrefix(strings.TrimPrefix(path, "/api"), "/"), "/")
	if len(segs) > 1 && segs[1] == "{id}" && slices.Contains(kinds, segs[0]) {
		return segs[0]
	}
	return ""
}

// place finds the workspace a request is about and what the caller is there. ErrNotFound covers what does not exist and
// what belongs to others alike, so that nobody can find out which numbers are in use.
func (s *Server) place(r *http.Request, a *access, kind string, api bool) (int64, store.Role, error) {
	ctx := r.Context()
	if kind != "" {
		id, ok := pathID(r)
		if !ok {
			return 0, "", store.ErrNotFound
		}
		ws, err := s.Store.WorkspaceOf(ctx, kind, id)
		if err != nil {
			return 0, "", err
		}
		role, err := s.roleIn(ctx, a, ws)
		if err == nil && role == "" {
			err = store.ErrNotFound
		}
		return ws, role, err
	}
	if a.Token != nil {
		return a.Token.WorkspaceID, a.Token.Role, nil
	}
	chosen := ""
	if api {
		chosen = r.Header.Get(workspaceHeader)
	} else if c, err := r.Cookie(workspaceCookie); err == nil {
		chosen = c.Value
	}
	if id, err := strconv.ParseInt(chosen, 10, 64); err == nil {
		if role, err := s.roleIn(ctx, a, id); err != nil {
			return 0, "", err
		} else if role != "" {
			if _, err := s.Store.GetWorkspace(ctx, id); err == nil {
				return id, role, nil
			} else if !errors.Is(err, store.ErrNotFound) {
				return 0, "", err
			}
		}
	}
	if api && chosen != "" {
		return 0, "", store.ErrNotFound // a program that names a workspace must not work in another one
	}
	if a.operator() {
		return store.FirstWorkspace, store.Operator, nil
	}
	ms, err := s.Store.Memberships(ctx, a.User.ID)
	if err != nil {
		return 0, "", err
	}
	if len(ms) == 0 {
		return 0, "", store.ErrNotFound
	}
	return ms[0].ID, ms[0].Role, nil
}

// gate lets a request through to its handler if the caller may do this in that workspace.
func (s *Server) gate(rt route, api bool) http.HandlerFunc {
	kind := kindOf(rt.pattern)
	refuse := func(w http.ResponseWriter, r *http.Request, code int, msg string) {
		if api {
			writeErr(w, code, msg)
		} else {
			s.refused(w, r, code, msg)
		}
	}
	return func(w http.ResponseWriter, r *http.Request) {
		a := accessOf(r)
		if !api && r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		ws, role, err := s.place(r, a, kind, api)
		var in *store.Workspace
		if err == nil {
			in, err = s.Store.GetWorkspace(r.Context(), ws)
		}
		switch {
		case errors.Is(err, store.ErrNotFound):
			refuse(w, r, http.StatusNotFound, "not found")
			return
		case err != nil:
			s.Log.Error("access", "err", err)
			refuse(w, r, http.StatusInternalServerError, "internal error")
			return
		}
		here := *a
		here.Role, here.Workspace, here.did = role, in, rt.did
		r = r.WithContext(context.WithValue(store.In(r.Context(), ws), accessKey{}, &here))
		if !role.Can(rt.need) {
			refuse(w, r, http.StatusForbidden, "this needs the role "+string(rt.need)+"; you are "+string(role)+" in this workspace")
			return
		}
		// A link from an alert leads to a workspace; the pages after it stay there.
		if c, e := r.Cookie(workspaceCookie); !api && kind != "" && (e != nil && ws != store.FirstWorkspace || e == nil && c.Value != strconv.FormatInt(ws, 10)) {
			s.choose(w, r, ws)
		}
		if rt.did == "" {
			rt.h(w, r)
			return
		}
		project, audit := s.about(r, kind)
		seen := &outcome{ResponseWriter: w}
		rt.h(seen, r)
		// A page answers a form that worked by going on to another one. Shown again, it says what was wrong.
		if ok := seen.code < 400 && (api || seen.code == http.StatusSeeOther); ok && here.did != "" {
			if rt.need == owner && strings.HasSuffix(rt.pattern, "{id}/delete") || r.Method == http.MethodDelete && kind != "" && strings.HasSuffix(rt.pattern, "{id}") {
				project, audit = 0, 0 // it is gone, and its own history with it
			}
			s.note(r, project, audit, here.did)
		}
	}
}

// outcome remembers how a handler answered.
type outcome struct {
	http.ResponseWriter
	code int
}

func (o *outcome) WriteHeader(code int) {
	if o.code == 0 {
		o.code = code
	}
	o.ResponseWriter.WriteHeader(code)
}

func (o *outcome) Write(b []byte) (int, error) {
	if o.code == 0 {
		o.code = http.StatusOK
	}
	return o.ResponseWriter.Write(b)
}

func (o *outcome) Unwrap() http.ResponseWriter { return o.ResponseWriter }

// about says which project or audit the history of a request belongs to.
func (s *Server) about(r *http.Request, kind string) (project, audit int64) {
	id, _ := pathID(r)
	switch kind {
	case "projects":
		return id, 0
	case "audits":
		return 0, id
	case "scans":
		if sc, err := s.Store.GetScan(r.Context(), id); err == nil {
			return sc.ProjectID, 0
		}
	}
	return 0, 0
}

// did tells the history more than the table of routes knows.
func did(r *http.Request, what string) {
	if a := accessOf(r); a != nil {
		a.did = what
	}
}

func (s *Server) choose(w http.ResponseWriter, r *http.Request, workspace int64) {
	http.SetCookie(w, &http.Cookie{Name: workspaceCookie, Value: strconv.FormatInt(workspace, 10), Path: "/", MaxAge: 365 * 24 * 3600, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.secure(r)})
}

// secure says whether cookies may only travel encrypted.
func (s *Server) secure(r *http.Request) bool {
	return r.TLS != nil || strings.HasPrefix(s.PublicURL, "https://")
}

// refused is the page for something that is not there for this person.
func (s *Server) refused(w http.ResponseWriter, r *http.Request, code int, msg string) {
	if code == http.StatusForbidden && r.Method == http.MethodGet {
		d := s.page(r, "Not allowed", "refused")
		d["Why"] = msg
		s.renderCode(w, code, "refused", d)
		return
	}
	http.Error(w, msg, code)
}

// note writes down who did something. The history is no reason for an action to fail.
func (s *Server) note(r *http.Request, project, audit int64, what string) {
	a := accessOf(r)
	if a == nil || a.Workspace == nil {
		return
	}
	if err := s.Store.Note(context.WithoutCancel(r.Context()), a.Workspace.ID, project, audit, a.who(), what); err != nil {
		s.Log.Error("history", "err", err)
	}
}

// ---------- signing in ----------

// bearer finds out who calls the API: the server token, or a token of a workspace.
func (s *Server) bearer(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		given, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		a := &access{}
		if ok && strings.HasPrefix(given, store.TokenPrefix) {
			t, err := s.Store.TokenOf(r.Context(), given)
			if err != nil {
				if !errors.Is(err, store.ErrNotFound) {
					s.Log.Error("access token", "err", err)
				}
				writeErr(w, http.StatusUnauthorized, "missing or wrong API token")
				return
			}
			a.Token = t
		} else if s.Token != "" && (!ok || !s.tokenOK(given)) {
			writeErr(w, http.StatusUnauthorized, "missing or wrong API token")
			return
		}
		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), accessKey{}, a)))
	})
}

// signedIn finds out who opens a page: a user with an account, or whoever holds the token of the server. nil: nobody.
func (s *Server) signedIn(r *http.Request) *access {
	if token, ok := userSession(r); ok {
		u, err := s.Store.SessionUser(r.Context(), token)
		if err == nil {
			return &access{User: u}
		}
		if !errors.Is(err, store.ErrNotFound) {
			s.Log.Error("session", "err", err)
		}
	}
	if s.Token == "" || s.validSession(r) {
		return &access{}
	}
	if _, pass, ok := r.BasicAuth(); ok && s.tokenOK(pass) {
		return &access{}
	}
	return nil
}

// ---------- pages without what the reader may not use ----------

// workspaces lists where the reader can switch to.
func (s *Server) workspaces(r *http.Request, a *access) []store.Membership {
	if a.User != nil {
		ms, err := s.Store.Memberships(r.Context(), a.User.ID)
		if err != nil {
			s.Log.Warn("workspaces", "err", err)
		}
		return ms
	}
	ws, err := s.Store.Workspaces(r.Context())
	if err != nil {
		s.Log.Warn("workspaces", "err", err)
	}
	out := make([]store.Membership, len(ws))
	for i, w := range ws {
		out[i] = store.Membership{Workspace: w, Role: store.Operator}
	}
	return out
}

// needs says what role an address needs, "" when it is none of the pages behind the sign-in.
func (s *Server) needs(method, path string) store.Role {
	if s.pages == nil || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return ""
	}
	r, err := http.NewRequest(method, path, nil)
	if err != nil {
		return ""
	}
	_, pattern := s.pages.Handler(r)
	return s.need[pattern]
}

// allowed says whether the reader of a page may use one of its links or forms.
func (s *Server) allowed(a *access, method, path string) bool {
	need := s.needs(method, path)
	return need == "" || a.Role.Can(need)
}
