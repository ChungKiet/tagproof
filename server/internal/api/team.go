package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"tagproof/server/internal/alert"
	"tagproof/server/internal/store"
	"tagproof/server/internal/tidy"
)

// The people and programs of a workspace, and for the operator the workspaces themselves.

// madeNow is what a page shows once and never again.
type madeNow struct {
	What, Value, Note string
}

func (s *Server) teamPage(w http.ResponseWriter, r *http.Request, code int, made *madeNow, msg string) {
	ctx, ws := r.Context(), accessOf(r).Workspace
	members, err1 := s.Store.Members(ctx, ws.ID)
	invites, err2 := s.Store.Invites(ctx, ws.ID)
	tokens, err3 := s.Store.AccessTokens(ctx, ws.ID)
	history, err4 := s.Store.History(ctx, ws.ID, 0, 0, 40)
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		s.broken(w, "team", err)
		return
	}
	d := s.page(r, "Team", "team")
	d["Members"], d["Invites"], d["Tokens"], d["History"], d["Made"], d["Error"] = members, invites, tokens, history, made, msg
	d["Roles"], d["Email"] = store.Roles, r.PostFormValue("email")
	s.renderCode(w, code, "team", d)
}

func (s *Server) uiTeam(w http.ResponseWriter, r *http.Request) { s.teamPage(w, r, 200, nil, "") }

func formID(r *http.Request, name string) int64 {
	id, _ := strconv.ParseInt(r.PostFormValue(name), 10, 64)
	return id
}

func (s *Server) uiRenameWorkspace(w http.ResponseWriter, r *http.Request) {
	if !s.form(w, r) {
		return
	}
	ws := *accessOf(r).Workspace
	if ws.Name = cleanName(r.PostFormValue("name")); ws.Name == "" {
		s.teamPage(w, r, 400, nil, "The workspace needs a name.")
		return
	}
	if err := s.Store.SaveWorkspace(r.Context(), &ws); err != nil {
		s.broken(w, "rename workspace", err)
		return
	}
	http.Redirect(w, r, "/team?done=saved", http.StatusSeeOther)
}

func (s *Server) uiInvite(w http.ResponseWriter, r *http.Request) {
	if !s.form(w, r) {
		return
	}
	a := accessOf(r)
	email, err := alert.ParseEmails(r.PostFormValue("email"))
	role := store.Role(r.PostFormValue("role"))
	switch {
	case err != nil:
		s.teamPage(w, r, 400, nil, err.Error())
		return
	case email == "" || strings.Contains(email, ","):
		s.teamPage(w, r, 400, nil, "Type one email address.")
		return
	case !role.Member():
		s.teamPage(w, r, 400, nil, "Choose what this person may do.")
		return
	case !s.invited.allow(strconv.FormatInt(a.Workspace.ID, 10), time.Now(), s.invitesPerHour(r)):
		s.teamPage(w, r, http.StatusTooManyRequests, nil, "Too many invitations within an hour. Go on later.")
		return
	}
	token, err := s.Store.NewInvite(r.Context(), a.Workspace.ID, email, role, a.who(), time.Now().Add(inviteFor))
	if errors.Is(err, store.ErrKnown) {
		s.teamPage(w, r, 409, nil, email+" is a member already. Change the role in the list.")
		return
	}
	if err != nil {
		s.broken(w, "invite", err)
		return
	}
	link := s.PublicURL + "/invite/" + token
	made := &madeNow{What: "Invitation for " + email, Value: link, Note: "It works once, for seven days. Send it to them yourself: this server cannot send email."}
	if s.MailReady {
		err := s.mail(r.Context(), email, &alert.Letter{Title: fmt.Sprintf("%s invites you to %s", a.who(), a.Workspace.Name),
			Lines: []string{"TagProof checks whether a shop's tracking works. In this workspace you see the same results as the rest of the team."}, Button: "Accept the invitation", URL: link,
			Note: "This link works once, for seven days.", Foot: "You get this because " + a.who() + " typed your address on " + host(s.PublicURL) + ". If you do not know them, you can ignore this email."})
		if made.Note = "It was sent by email. It works once, for seven days."; err != nil {
			s.Log.Warn("invitation not sent", "err", err)
			made.Note = "The email could not be sent. Give them this link yourself. It works once, for seven days."
		}
	}
	s.note(r, 0, 0, "invited "+email+" as "+string(role))
	s.teamPage(w, r, 200, made, "")
}

func (s *Server) uiDropInvite(w http.ResponseWriter, r *http.Request) {
	if !s.form(w, r) {
		return
	}
	email, err := s.Store.DropInvite(r.Context(), accessOf(r).Workspace.ID, formID(r, "id"))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.broken(w, "withdraw invitation", err)
		return
	}
	did(r, "withdrew the invitation of "+email)
	http.Redirect(w, r, "/team?done=invite-off", http.StatusSeeOther)
}

func (s *Server) uiSetRole(w http.ResponseWriter, r *http.Request) {
	if !s.form(w, r) {
		return
	}
	ctx, ws, id := r.Context(), accessOf(r).Workspace.ID, formID(r, "id")
	role, remove := store.Role(r.PostFormValue("role")), r.PostFormValue("remove") != ""
	if remove {
		role = ""
	} else if !role.Member() {
		s.teamPage(w, r, 400, nil, "Choose what this person may do.")
		return
	}
	u, err := s.Store.GetUser(ctx, id)
	if err == nil {
		err = s.Store.SetRole(ctx, ws, id, role)
	}
	switch {
	case errors.Is(err, store.ErrLastOwner):
		s.teamPage(w, r, 409, nil, "A workspace needs an owner. Make somebody else one first.")
		return
	case errors.Is(err, store.ErrNotFound):
		s.teamPage(w, r, 404, nil, "This person is no member any more.")
		return
	case err != nil:
		s.broken(w, "member", err)
		return
	}
	next := "/team?done=role"
	if did(r, "made "+u.Called()+" "+string(role)); remove {
		did(r, "removed "+u.Called())
		next = "/team?done=member-off"
	}
	if me := accessOf(r).User; me != nil && me.ID == id && role != store.Owner {
		next = "/" // no longer allowed on this page
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) uiNewToken(w http.ResponseWriter, r *http.Request) {
	if !s.form(w, r) {
		return
	}
	a := accessOf(r)
	name, role := cleanName(r.PostFormValue("name")), store.Role(r.PostFormValue("role"))
	if name == "" || !role.Member() {
		s.teamPage(w, r, 400, nil, "Give the token a name that says what uses it, and choose what it may do.")
		return
	}
	token, err := s.Store.NewAccessToken(r.Context(), a.Workspace.ID, name, role, a.who())
	if err != nil {
		s.broken(w, "access token", err)
		return
	}
	s.note(r, 0, 0, "made the API token "+name+" ("+string(role)+")")
	s.teamPage(w, r, 200, &madeNow{What: "API token " + name, Value: token, Note: "Copy it now. It is not shown again, and it only works for this workspace."}, "")
}

func (s *Server) uiDropToken(w http.ResponseWriter, r *http.Request) {
	if !s.form(w, r) {
		return
	}
	name, err := s.Store.DropAccessToken(r.Context(), accessOf(r).Workspace.ID, formID(r, "id"))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.broken(w, "access token", err)
		return
	}
	did(r, "deleted the API token "+name)
	http.Redirect(w, r, "/team?done=token-off", http.StatusSeeOther)
}

// ---------- the operator ----------

type workspaceRow struct {
	store.Workspace
	Members  []store.Member
	Projects int
}

func (s *Server) workspacesPage(w http.ResponseWriter, r *http.Request, code int, made *madeNow, msg string) {
	ctx := r.Context()
	ws, err := s.Store.Workspaces(ctx)
	rows := make([]workspaceRow, len(ws))
	for i, x := range ws {
		if err != nil {
			break
		}
		rows[i].Workspace = x
		if rows[i].Members, err = s.Store.Members(ctx, x.ID); err == nil {
			var ps []store.Project
			ps, err = s.Store.ListProjects(store.In(ctx, x.ID))
			rows[i].Projects = len(ps)
		}
	}
	if err != nil {
		s.broken(w, "workspaces", err)
		return
	}
	d := s.page(r, "Workspaces", "server")
	d["Rows"], d["Made"], d["Error"], d["First"] = rows, made, msg, store.FirstWorkspace
	s.renderCode(w, code, "workspaces", d)
}

func (s *Server) uiWorkspaces(w http.ResponseWriter, r *http.Request) {
	s.workspacesPage(w, r, 200, nil, "")
}

func (s *Server) uiCreateWorkspace(w http.ResponseWriter, r *http.Request) {
	if !s.form(w, r) {
		return
	}
	name := cleanName(r.PostFormValue("name"))
	if name == "" {
		s.workspacesPage(w, r, 400, nil, "The workspace needs a name.")
		return
	}
	ws, err := s.Store.CreateWorkspace(r.Context(), name)
	if err != nil {
		s.broken(w, "create workspace", err)
		return
	}
	s.choose(w, r, ws.ID)
	http.Redirect(w, r, "/team?done=workspace", http.StatusSeeOther)
}

func (s *Server) uiSaveWorkspace(w http.ResponseWriter, r *http.Request) {
	if !s.form(w, r) {
		return
	}
	ws, err := s.Store.GetWorkspace(r.Context(), formID(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		s.workspacesPage(w, r, 404, nil, "That workspace is gone.")
		return
	}
	if err != nil {
		s.broken(w, "workspace", err)
		return
	}
	running, err1 := strconv.Atoi(strings.TrimSpace(r.PostFormValue("max_running")))
	waiting, err2 := strconv.Atoi(strings.TrimSpace(r.PostFormValue("max_waiting")))
	daily, err3 := ws.MaxDaily, error(nil)
	if v := strings.TrimSpace(r.PostFormValue("max_daily")); v != "" { // scripts from before do not send it
		daily, err3 = strconv.Atoi(v)
	}
	if errors.Join(err1, err2, err3) != nil || running < 0 || waiting < 0 || daily < 0 || daily > 100000 || running > 1000 || waiting > 100000 {
		s.workspacesPage(w, r, 400, nil, "A limit is a number. 0 means no limit.")
		return
	}
	ws.MaxRunning, ws.MaxWaiting, ws.MaxDaily = running, waiting, daily
	if err := s.Store.SaveWorkspace(r.Context(), ws); err != nil {
		s.broken(w, "workspace", err)
		return
	}
	http.Redirect(w, r, "/server/workspaces?done=saved", http.StatusSeeOther)
}

func (s *Server) uiDeleteWorkspace(w http.ResponseWriter, r *http.Request) {
	if !s.form(w, r) {
		return
	}
	ctx, id := r.Context(), formID(r, "id")
	ws, err := s.Store.GetWorkspace(ctx, id)
	if err == nil && r.PostFormValue("name") != ws.Name {
		s.workspacesPage(w, r, 400, nil, "Nothing was deleted. Type the name of the workspace exactly as it is written.")
		return
	}
	if err == nil {
		err = s.Store.DeleteWorkspace(ctx, id)
	}
	switch {
	case errors.Is(err, store.ErrFirstWorkspace), errors.Is(err, store.ErrBusy):
		msg := err.Error()
		s.workspacesPage(w, r, 409, nil, strings.ToUpper(msg[:1])+msg[1:]+".")
		return
	case errors.Is(err, store.ErrNotFound):
	case err != nil:
		s.broken(w, "delete workspace", err)
		return
	}
	done := "workspace-off"
	if _, err := tidy.Files(ctx, s.Store, s.DataDir); err != nil {
		s.Log.Warn("files of a deleted workspace are still there", "workspace", id, "err", err)
		done = "workspace-later"
	}
	http.Redirect(w, r, "/server/workspaces?done="+done, http.StatusSeeOther)
}

// uiResetLink helps somebody who lost their password on a server without email. Only the operator can: an owner could
// otherwise take over somebody who is in the workspace of another client too.
func (s *Server) uiResetLink(w http.ResponseWriter, r *http.Request) {
	if !s.form(w, r) {
		return
	}
	u, err := s.Store.GetUser(r.Context(), formID(r, "id"))
	var token string
	if err == nil {
		token, err = s.Store.NewReset(r.Context(), u.ID, time.Now().Add(resetFor))
	}
	if errors.Is(err, store.ErrNotFound) {
		s.workspacesPage(w, r, 404, nil, "That person has no account any more.")
		return
	}
	if err != nil {
		s.broken(w, "reset link", err)
		return
	}
	s.workspacesPage(w, r, 200, &madeNow{What: "New password for " + u.Email, Value: s.PublicURL + "/reset/" + token, Note: "Send it only to them. It works once, for an hour. The old password works until then."}, "")
}

// ---------- API ----------

func (s *Server) apiWorkspaces(w http.ResponseWriter, r *http.Request) {
	ws, err := s.Store.Workspaces(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, ws)
}

func (s *Server) apiCreateWorkspace(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if in.Name = cleanName(in.Name); in.Name == "" {
		writeErr(w, 400, "name is required")
		return
	}
	ws, err := s.Store.CreateWorkspace(r.Context(), in.Name)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 201, ws)
}
