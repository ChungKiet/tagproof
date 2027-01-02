package api

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"tagproof/server/internal/alert"
	"tagproof/server/internal/store"
)

// Who looks after a problem or an audit, and what the team notes about it. A viewer is often the client: to them these
// pages do not say that there is anything of the kind, and no report, link or alert carries it.

const maxRemark = 2000 // characters

// workBox is what a page shows of it for one problem or audit.
type workBox struct {
	*store.Work
	At      string // where its forms go
	ID      string // for the ids of its fields
	What    string
	Members []store.Member // who can look after it
	Me      int64          // 0: a program, or the token of the server
	Any     bool           // may delete the notes of others
	Back    string         // the list the reader came from
}

// To is who looks after it, 0 for nobody.
func (b workBox) To() int64 {
	if b.Task == nil {
		return 0
	}
	return b.Task.UserID
}

// Says is the line that opens the box.
func (b workBox) Says() string {
	var out []string
	if b.Task != nil {
		out = append(out, "With "+b.Task.Name)
	} else if len(b.Members) > 0 {
		out = append(out, "Nobody looks after it")
	}
	switch n := len(b.Notes); {
	case n == 1:
		out = append(out, "1 private note")
	case n > 1:
		out = append(out, fmt.Sprintf("%d private notes", n))
	case len(out) == 0:
		out = append(out, "Add a private note")
	}
	return strings.Join(out, ", ")
}

// workers are the members who can look after something.
func (s *Server) workers(r *http.Request) ([]store.Member, error) {
	ms, err := s.Store.Members(r.Context(), accessOf(r).Workspace.ID)
	return slices.DeleteFunc(ms, func(m store.Member) bool { return !m.Role.Can(analyst) }), err
}

// boxes makes the box of each subject, or nil for a reader who is not to see any.
func (s *Server) boxes(r *http.Request, project, audit int64, back string) (func(sub store.Subject, at, id, what string) *workBox, error) {
	if !can(r.Context(), analyst) {
		return func(store.Subject, string, string, string) *workBox { return nil }, nil
	}
	members, err1 := s.workers(r)
	work, err2 := s.Store.WorkOf(r.Context(), project, audit)
	a := accessOf(r)
	var me int64
	if a.User != nil {
		me = a.User.ID
	}
	return func(sub store.Subject, at, id, what string) *workBox {
		return &workBox{Work: cmp.Or(work[sub], &store.Work{}), At: at, ID: id, What: what, Members: members, Me: me, Any: a.Role.Can(owner), Back: back}
	}, errors.Join(err1, err2)
}

// past is the end of the history of a project or an audit, for the team.
func (s *Server) past(r *http.Request, project, audit int64) []store.Activity {
	if !can(r.Context(), analyst) {
		return nil
	}
	list, err := s.Store.History(r.Context(), accessOf(r).Workspace.ID, project, audit, 40)
	if err != nil {
		s.Log.Warn("history", "err", err)
	}
	return list
}

// ---------- pages ----------

// onProject puts the boxes to the problems of one project.
func onProject(box func(store.Subject, string, string, string) *workBox, rows []problemRow) []problemRow {
	for i, x := range rows {
		rows[i].Work = box(store.Subject{Project: x.ProjectID, Topic: x.Fingerprint}, fmt.Sprintf("/projects/%d/problems/%d", x.ProjectID, x.ID), strconv.FormatInt(x.ID, 10), x.Label)
	}
	return rows
}

// shopCauses are the cards of one shop on the page of all shops.
type shopCauses struct {
	Project *store.Project
	Causes  []*cause
}

func (x shopCauses) Places() int { return places(x.Causes) }

// Shown says whether the filter leaves something of the shop.
func (x shopCauses) Shown() bool {
	return slices.ContainsFunc(x.Causes, func(c *cause) bool { return !c.Hidden })
}

// newsOf is how long a repair stays at the top of the page of all shops.
const newsOf = 24 * time.Hour

// uiAllProblems lists what is open in all projects of the workspace, and who looks after it.
func (s *Server) uiAllProblems(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	open, err1 := s.Store.OpenEverywhere(ctx, maxIncidents)
	fixed, err2 := s.Store.FixedEverywhere(ctx, time.Now().Add(-newsOf), maxIncidents)
	projects, err3 := s.Store.ListProjects(ctx)
	view, err4 := s.causeView(r, 0)
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		s.broken(w, "problems", err)
		return
	}
	byProject, goneIn := map[int64][]store.Incident{}, map[int64][]store.Incident{}
	for _, x := range open {
		byProject[x.ProjectID] = append(byProject[x.ProjectID], x)
	}
	for _, x := range fixed {
		goneIn[x.ProjectID] = append(goneIn[x.ProjectID], x)
	}
	var shops []shopCauses
	var all, gone []*cause
	unseen := [2]int{} // what could not be checked: places, shops
	for i := range projects {
		p := &projects[i]
		wrong, unchecked := notChecked(problemRows(byProject[p.ID]))
		if n := len(unchecked); n > 0 {
			unseen[0], unseen[1] = unseen[0]+n, unseen[1]+1
		}
		if len(wrong) == 0 && len(goneIn[p.ID]) == 0 {
			continue
		}
		scans, err := s.Store.ListScans(ctx, p.ID, 20)
		if err != nil {
			s.broken(w, "problems", err)
			return
		}
		devices := devicesOf(scans)
		if len(wrong) > 0 {
			shops = append(shops, shopCauses{p, view.causes(p, devices, wrong, "open")})
		}
		// A repair is news until the next scan has something newer to say.
		if last := results(scans); len(last) > 0 {
			for _, c := range view.causes(p, devices, problemRows(goneIn[p.ID]), "gone") {
				if c.Rows[0].EndScan == last[len(last)-1].ID {
					gone = append(gone, c)
				}
			}
		}
	}
	slices.SortStableFunc(shops, func(a, b shopCauses) int {
		return a.Causes[0].Oldest().FirstAt.Compare(b.Causes[0].Oldest().FirstAt)
	})
	for _, x := range shops {
		all = append(all, x.Causes...)
	}
	f := s.siftOf(r, view)
	f.apply(all)
	openFirst(all)
	staff := can(ctx, analyst)
	if slices.ContainsFunc(all, func(c *cause) bool {
		return slices.ContainsFunc(gone, func(g *cause) bool {
			return slices.ContainsFunc(c.Rows, func(x problemRow) bool { return !x.FirstAt.Before(*g.Rows[0].EndAt) })
		})
	}) {
		gone = nil // something new is wrong since: that is the news
	}
	d := s.page(r, "Problems", "problems")
	d["Say"] = sayOfAll(len(shops), all, gone, unseen, staff)
	d["Shops"], d["Causes"], d["NGone"] = shops, all, places(gone)
	d["Sift"], d["Members"], d["Full"] = f, view.members, len(open) == maxIncidents
	many := len(shops) > 1
	if len(view.members) > 0 {
		d["Lanes"] = view.lanes(all, many)
	} else {
		d["Seen"] = seenRows(all, many, staff)
	}
	d["Rows"], d["Everywhere"], d["GoneHeaps"] = len(all)+len(shops), true, goneHeaps(gone, many, staff)
	d["Key"], d["Guide"] = toolKey(append(slices.Clone(all), gone...)), guideOf(len(gone) > 0, all)
	s.render(w, "allproblems", d)
}

// sayOfAll is the first line of the page of all shops.
func sayOfAll(shops int, open, gone []*cause, unseen [2]int, staff bool) shopSay {
	tail := ""
	if unseen[0] > 0 {
		tail = fmt.Sprintf(" Besides, %d required %s not checked in %d %s.", unseen[0], plural(unseen[0], "event was", "events were"), unseen[1], plural(unseen[1], "shop", "shops"))
	}
	if len(open) == 0 && len(gone) == 0 {
		return shopSay{"No problem is open", "A shop that was never checked says so in your list of shops." + tail}
	}
	n := places(open)
	in := fmt.Sprintf("In %d %s", shops, plural(shops, "shop", "shops"))
	if k := places(gone); k > 0 {
		by, them := "Later scans did the same visits again", plural(k, "it", "them")
		if scan := gone[0].Rows[0].EndScan; !slices.ContainsFunc(gone, func(c *cause) bool { return c.Rows[0].EndScan != scan }) {
			by = fmt.Sprintf("Scan #%d did the same visits again", scan)
		}
		if !staff {
			say := fmt.Sprintf("%d %s repaired", len(gone), plural(len(gone), "thing is", "things are"))
			if len(open) == 0 {
				return shopSay{say, by + ". Nothing else is wrong." + tail}
			}
			return shopSay{things(len(open), "still "), by + ". " + say + "." + tail}
		}
		left := "No other problem is open."
		if len(open) == 1 {
			left = fmt.Sprintf("%d %s left, %swith one cause.", n, plural(n, "is", "are"), plural(n, "", "all "))
		} else if len(open) > 1 {
			left = fmt.Sprintf("%d are left, with %d causes.", n, len(open))
		}
		return shopSay{fmt.Sprintf("%d %s gone", k, plural(k, "problem is", "problems are")), fmt.Sprintf("%s and no longer saw %s. %s%s", by, them, left, tail)}
	}
	if !staff {
		return shopSay{things(len(open), ""), in + ". Your team sees the same list and how to repair it." + tail}
	}
	return shopSay{causesSay(len(open), n), in + ", open longest first. One repair can close every problem of a cause." + tail}
}

// ---------- what the forms and the API do ----------

// subject finds what a request is about: the problem of a project, or an audit.
func (s *Server) subject(r *http.Request) (sub store.Subject, what string, err error) {
	id, ok := pathID(r)
	if !ok {
		return sub, "", store.ErrNotFound
	}
	if r.PathValue("problem") == "" {
		a, err := s.Store.GetAudit(r.Context(), id)
		if err != nil {
			return sub, "", err
		}
		return store.Subject{Audit: a.ID}, "the audit", nil
	}
	n, err := strconv.ParseInt(r.PathValue("problem"), 10, 64)
	if err != nil {
		return sub, "", store.ErrNotFound
	}
	x, err := s.Store.GetIncident(r.Context(), id, n)
	if err != nil {
		return sub, "", err
	}
	return store.Subject{Project: id, Topic: x.Fingerprint}, "the problem “" + problemLabel(*x) + "”", nil
}

// assign gives the subjects to somebody, or to nobody when user is 0. what names them in the history and in the message.
func (s *Server) assign(r *http.Request, subs []store.Subject, what string, user int64) error {
	a := accessOf(r)
	for _, sub := range subs {
		if err := s.Store.Assign(r.Context(), a.Workspace.ID, sub, user, a.who()); err != nil {
			return err
		}
	}
	if user == 0 {
		did(r, "took "+what+" from whoever looked after it")
		return nil
	}
	u, err := s.Store.GetUser(r.Context(), user)
	if err != nil {
		return err
	}
	if a.User != nil && a.User.ID == user {
		did(r, "looks after "+what)
		return nil
	}
	did(r, "gave "+what+" to "+u.Called())
	if s.MailReady && s.given.allow(strconv.FormatInt(user, 10), time.Now(), 20) {
		link := fmt.Sprintf("%s/audits/%d", s.PublicURL, subs[0].Audit)
		if subs[0].Project != 0 {
			link = fmt.Sprintf("%s/projects/%d/problems", s.PublicURL, subs[0].Project)
		}
		if err := s.mail(r.Context(), u.Email, &alert.Letter{Title: fmt.Sprintf("%s asks you to look after %s", a.who(), what),
			Lines: []string{"Workspace: " + a.Workspace.Name}, Button: "Open it in TagProof", URL: link, Foot: "You get this because you are a member of this workspace."}); err != nil {
			s.Log.Warn("message about a task not sent", "err", err)
		}
	}
	return nil
}

var (
	errNoNote  = errors.New("Write something first.")
	errBigNote = fmt.Errorf("A note can have %d characters at most.", maxRemark)
)

func (s *Server) addNote(r *http.Request, sub store.Subject, what, text string) (*store.Remark, error) {
	text = strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(text, ""), "\r\n", "\n"))
	if text == "" {
		return nil, errNoNote
	}
	if utf8.RuneCountInString(text) > maxRemark {
		return nil, errBigNote
	}
	a := accessOf(r)
	var user int64
	if a.User != nil {
		user = a.User.ID
	}
	n, err := s.Store.AddNote(r.Context(), a.Workspace.ID, sub, user, a.who(), text)
	if err == nil {
		did(r, "wrote a private note on "+what)
	}
	return n, err
}

// dropNote deletes a note: whoever wrote it may, and an owner.
func (s *Server) dropNote(r *http.Request, sub store.Subject, what string, id int64) error {
	a := accessOf(r)
	var user int64
	if !a.Role.Can(owner) {
		if a.User == nil {
			return store.ErrNotFound // a program that is no owner has no notes of its own: tokens are not told apart
		}
		user = a.User.ID
	}
	err := s.Store.DropNote(r.Context(), sub, id, user)
	if err == nil {
		did(r, "deleted a private note on "+what)
	}
	return err
}

// workCode says how an error of the three above is answered.
func workCode(err error) int {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, store.ErrNoWorker), errors.Is(err, errNoNote), errors.Is(err, errBigNote), errors.Is(err, errNoPlace):
		return http.StatusBadRequest
	case errors.Is(err, store.ErrManyNotes):
		return http.StatusConflict
	}
	return http.StatusInternalServerError
}

// uiWork answers a form of a box, and goes back to the page it was on.
func (s *Server) uiWork(done string, do func(r *http.Request, sub store.Subject, what string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.form(w, r) {
			return
		}
		sub, what, err := s.subject(r)
		if errors.Is(err, store.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		if err == nil {
			err = do(r, sub, what)
		}
		if err != nil {
			code := workCode(err)
			switch {
			case code == http.StatusInternalServerError:
				s.broken(w, "task", err)
			case code == http.StatusNotFound:
				http.NotFound(w, r)
			case sub.Audit != 0:
				s.auditPage(w, r, code, err)
			default:
				s.problemsPage(w, r, code, err)
			}
			return
		}
		to := fmt.Sprintf("/audits/%d?done=%s#team-work", sub.Audit, done)
		if sub.Project != 0 {
			to = backTo(r, sub.Project, done, r.PathValue("problem"))
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
	}
}

// backTo is the page a form on a problem was on.
func backTo(r *http.Request, project int64, done, problem string) string {
	if r.PostFormValue("back") == "all" {
		return fmt.Sprintf("/problems?done=%s#p%s", done, problem)
	}
	return fmt.Sprintf("/projects/%d/problems?done=%s#p%s", project, done, problem)
}

// maxGiven is how many problems one form can be about.
const maxGiven = maxIncidents

var errNoPlace = errors.New("Tick at least one place first.")

// uiWorkMany answers the form of a card: it is about every problem that is ticked.
func (s *Server) uiWorkMany(done string, do func(r *http.Request, subs []store.Subject, what string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.form(w, r) {
			return
		}
		project, ok := pathID(r)
		ids := r.PostForm["problem"]
		if !ok || len(ids) > maxGiven {
			http.NotFound(w, r)
			return
		}
		err := errNoPlace
		var subs []store.Subject
		label, same := "", true
		for i, id := range ids {
			n, bad := strconv.ParseInt(id, 10, 64)
			if bad != nil {
				http.NotFound(w, r)
				return
			}
			var x *store.Incident
			if x, err = s.Store.GetIncident(r.Context(), project, n); err != nil {
				break
			}
			if sub := (store.Subject{Project: project, Topic: x.Fingerprint}); !slices.Contains(subs, sub) {
				subs = append(subs, sub)
			}
			same = same && (i == 0 || label == problemLabel(*x))
			label = problemLabel(*x)
		}
		if err == nil {
			what := fmt.Sprintf("%d problems", len(ids))
			if same {
				if what = "the problem “" + label + "”"; len(ids) > 1 {
					what += fmt.Sprintf(", %d places", len(ids))
				}
			}
			err = do(r, subs, what)
		}
		if err != nil {
			switch code := workCode(err); code {
			case http.StatusInternalServerError:
				s.broken(w, "task", err)
			case http.StatusNotFound:
				http.NotFound(w, r)
			default:
				s.problemsPage(w, r, code, err)
			}
			return
		}
		http.Redirect(w, r, backTo(r, project, done, ids[0]), http.StatusSeeOther)
	}
}

func (s *Server) formGive(r *http.Request, subs []store.Subject, what string) error {
	return s.assign(r, subs, what, formID(r, "user"))
}

// formNoteMany writes one note, on the first place that is ticked: it is read on the card, next to what the scan said there.
func (s *Server) formNoteMany(r *http.Request, subs []store.Subject, what string) error {
	name, _, _ := strings.Cut(what, ", ")
	_, err := s.addNote(r, subs[0], name, r.PostFormValue("text"))
	return err
}

func (s *Server) formAssign(r *http.Request, sub store.Subject, what string) error {
	return s.assign(r, []store.Subject{sub}, what, formID(r, "user"))
}

func (s *Server) formNote(r *http.Request, sub store.Subject, what string) error {
	_, err := s.addNote(r, sub, what, r.PostFormValue("text"))
	return err
}

func (s *Server) formDropNote(r *http.Request, sub store.Subject, what string) error {
	return s.dropNote(r, sub, what, formID(r, "note"))
}

// apiWork does the same for the API. do returns what to answer with; nil: what the team keeps about the subject now.
func (s *Server) apiWork(do func(r *http.Request, sub store.Subject, what string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sub, what, err := s.subject(r)
		if err == nil {
			err = do(r, sub, what)
		}
		var all map[store.Subject]*store.Work
		if err == nil {
			all, err = s.Store.WorkOf(r.Context(), sub.Project, sub.Audit)
		}
		if err != nil {
			if code := workCode(err); code != http.StatusInternalServerError {
				writeErr(w, code, err.Error())
				return
			}
			var bad badJSON
			if errors.As(err, &bad) {
				writeErr(w, http.StatusBadRequest, bad.Error())
				return
			}
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, cmp.Or(all[sub], &store.Work{Notes: []store.Remark{}}))
	}
}

// badJSON is a body that could not be read.
type badJSON struct{ error }

func (s *Server) jsonAssign(r *http.Request, sub store.Subject, what string) error {
	var in struct {
		UserID int64  `json:"user_id"`
		Email  string `json:"email"`
	}
	if err := decode(r, &in); err != nil {
		return badJSON{err}
	}
	if in.Email != "" {
		u, err := s.Store.UserByEmail(r.Context(), in.Email)
		if errors.Is(err, store.ErrNotFound) {
			return store.ErrNoWorker // the same as for a stranger: the answer does not say who has an account
		}
		if err != nil {
			return err
		}
		in.UserID = u.ID
	}
	return s.assign(r, []store.Subject{sub}, what, in.UserID)
}

func (s *Server) jsonNote(r *http.Request, sub store.Subject, what string) error {
	var in struct {
		Text string `json:"text"`
	}
	if err := decode(r, &in); err != nil {
		return badJSON{err}
	}
	_, err := s.addNote(r, sub, what, in.Text)
	return err
}

func (s *Server) pathDropNote(r *http.Request, sub store.Subject, what string) error {
	id, _ := strconv.ParseInt(r.PathValue("note"), 10, 64)
	return s.dropNote(r, sub, what, id)
}

// incidentView is a problem in the API. Work is there for the team only.
type incidentView struct {
	store.Incident
	*store.Work
}

func (s *Server) incidentViews(r *http.Request, project int64, list []store.Incident) ([]incidentView, error) {
	out := make([]incidentView, len(list))
	var work map[store.Subject]*store.Work
	team := can(r.Context(), analyst)
	if team {
		var err error
		if work, err = s.Store.WorkOf(r.Context(), project, 0); err != nil {
			return nil, err
		}
	}
	for i, x := range list {
		out[i].Incident = x
		if team {
			out[i].Work = cmp.Or(work[store.Subject{Project: x.ProjectID, Topic: x.Fingerprint}], &store.Work{Notes: []store.Remark{}})
		}
	}
	return out, nil
}

// apiAllIncidents lists the open problems of all projects of the workspace.
func (s *Server) apiAllIncidents(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.OpenEverywhere(r.Context(), maxIncidents)
	var open []incidentView
	if err == nil {
		open, err = s.incidentViews(r, 0, list)
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"open": open})
}

// ---------- approval of a report ----------

var errNotDone = errors.New("Only a finished report can be approved.")

// approveReport writes down that whoever asks read the report and it can go out, or takes that back.
func (s *Server) approveReport(r *http.Request, a *store.Audit, on bool) error {
	by := ""
	if on {
		by = accessOf(r).who()
	}
	now, err := s.Store.ApproveAudit(r.Context(), a.ID, by)
	if errors.Is(err, store.ErrNotFound) {
		return errNotDone
	}
	if err != nil {
		return err
	}
	if did(r, "took back the approval of the report"); on {
		did(r, "approved the report")
	}
	a.ApprovedBy, a.ApprovedAt = now.ApprovedBy, now.ApprovedAt
	return nil
}

func (s *Server) uiApproveAudit(w http.ResponseWriter, r *http.Request) {
	a := s.auditPost(w, r)
	if a == nil {
		return
	}
	on := r.PostFormValue("on") == "1"
	if err := s.approveReport(r, a, on); errors.Is(err, errNotDone) {
		s.auditPage(w, r, 409, err)
		return
	} else if err != nil {
		s.broken(w, "approve", err)
		return
	}
	done := "report-approved"
	if !on {
		done = "report-open"
	}
	http.Redirect(w, r, fmt.Sprintf("/audits/%d?done=%s#send", a.ID, done), http.StatusSeeOther)
}

func (s *Server) apiApproveAudit(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Approved bool `json:"approved"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	a := s.auditFor(w, r)
	if a == nil {
		return
	}
	if err := s.approveReport(r, a, in.Approved); errors.Is(err, errNotDone) {
		writeErr(w, 409, err.Error())
		return
	} else if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, s.auditView(a))
}
