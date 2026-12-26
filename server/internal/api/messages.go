package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"tagproof/server/internal/alert"
	"tagproof/server/internal/deliver"
	"tagproof/server/internal/store"
)

// The messages a project sent, or tries to send: what they said, to whom, and whether they were accepted.

// messageRow is one message to one recipient on the page.
type messageRow struct {
	store.Delivery
	To, Title string
	Email     bool
}

func messageRows(list []store.Delivery) (out []messageRow) {
	for _, d := range list {
		to, title := targetName(d.Target), ""
		var ev alert.Event
		if json.Unmarshal(d.Body, &ev) == nil {
			title, _, _ = strings.Cut(ev.Text, "\n")
			title, _, _ = strings.Cut(title, " · http")
			title = strings.ReplaceAll(title, "*", "")
		}
		out = append(out, messageRow{Delivery: d, To: to, Title: title, Email: strings.HasPrefix(d.Target, "mailto:")})
	}
	return out
}

// targetName names a recipient for people; of a webhook only the host, the rest is a secret.
func targetName(target string) string {
	if a, ok := strings.CutPrefix(target, "mailto:"); ok {
		return a
	}
	return host(target)
}

// Tries is how often a message is sent before it is given up.
func (messageRow) Tries() int { return len(deliver.Waits) + 1 }

// Trouble says that the last try did not go through.
func (m messageRow) Trouble() bool {
	return m.State == store.DeliveryFailed || m.State != store.DeliverySent && m.State != store.DeliveryDropped && m.Error != ""
}

// Says is the state in words. Accepted is all a sender can know: nobody can tell whether a message was read.
func (m messageRow) Says() string {
	switch m.State {
	case store.DeliverySent:
		if m.Email {
			return "accepted by the mail server " + ago(m.EndAt)
		}
		return "accepted by " + m.To + " " + ago(m.EndAt)
	case store.DeliveryFailed:
		return fmt.Sprintf("not delivered, given up after %d %s", m.Attempts, map[bool]string{true: "try", false: "tries"}[m.Attempts == 1])
	case store.DeliveryDropped:
		return "not sent: " + m.Error
	case store.DeliverySending:
		return "being sent now"
	}
	if m.Attempts == 0 {
		return "waiting to be sent"
	}
	if m.NextAt != nil && m.NextAt.After(time.Now()) {
		return fmt.Sprintf("not delivered yet, try %d of %d %s", m.Attempts+1, m.Tries(), ago(m.NextAt))
	}
	return "not delivered yet, trying again now"
}

const maxMessages = 200

func (s *Server) uiMessages(w http.ResponseWriter, r *http.Request) {
	p := s.projectFor(w, r)
	if p == nil {
		return
	}
	list, err := s.Store.Deliveries(r.Context(), p.ID, maxMessages)
	if err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	d := s.page(r, "Messages · "+p.Name, "projects")
	d["Project"], d["Tab"], d["Messages"], d["Max"] = p, "messages", messageRows(list), maxMessages
	s.render(w, "messages", d)
}

func (s *Server) uiResend(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	p := s.projectFor(w, r)
	if p == nil {
		return
	}
	done := "resend"
	switch err := s.resend(r, p); {
	case errors.Is(err, store.ErrNotFound): // pressed twice, or it went through meanwhile
		done = "resend-not"
	case err != nil:
		s.Log.Error("resend", "project", p.ID, "err", err)
		http.Error(w, "internal error", 500)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/projects/%d/messages?done=%s", p.ID, done), http.StatusSeeOther)
}

func (s *Server) resend(r *http.Request, p *store.Project) error {
	id, err := strconv.ParseInt(r.PathValue("message"), 10, 64)
	if err != nil {
		return store.ErrNotFound
	}
	return s.Store.Resend(r.Context(), p.ID, id)
}

func (s *Server) apiMessages(w http.ResponseWriter, r *http.Request) {
	p := s.apiProject(w, r)
	if p == nil {
		return
	}
	list, err := s.Store.Deliveries(r.Context(), p.ID, maxMessages)
	if err != nil {
		s.fail(w, err)
		return
	}
	type view struct {
		store.Delivery
		To   string `json:"to"`
		Text string `json:"text"`
	}
	out := []view{}
	for _, d := range list {
		var ev alert.Event
		_ = json.Unmarshal(d.Body, &ev)
		out = append(out, view{d, targetName(d.Target), ev.Text})
	}
	writeJSON(w, 200, map[string]any{"messages": out})
}

func (s *Server) apiResend(w http.ResponseWriter, r *http.Request) {
	p := s.apiProject(w, r)
	if p == nil {
		return
	}
	switch err := s.resend(r, p); {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusConflict, "only a message that was given up can be sent again")
	case err != nil:
		s.fail(w, err)
	default:
		writeJSON(w, http.StatusAccepted, map[string]any{"state": store.DeliveryQueued})
	}
}

// recipient is one destination of a project with the state of the last message to it.
type recipient struct {
	To   string
	Last *messageRow
}

func (s *Server) recipients(r *http.Request, p *store.Project) (out []recipient) {
	targets := p.AlertTargets()
	last, err := s.Store.LastDeliveries(r.Context(), p.ID, targets)
	if err != nil {
		s.Log.Error("last messages", "project", p.ID, "err", err)
	}
	rows := messageRows(last)
	for _, t := range targets {
		x := recipient{To: targetName(t)}
		for i := range rows {
			if rows[i].Target == t {
				x.Last = &rows[i]
			}
		}
		out = append(out, x)
	}
	return out
}
