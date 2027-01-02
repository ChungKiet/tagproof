package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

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
	Current   bool // it still goes to one of the recipients of the project
}

func messageRows(p *store.Project, list []store.Delivery) (out []messageRow) {
	now := p.AlertTargets()
	for _, d := range list {
		to, title := targetName(d.Target), ""
		var ev alert.Event
		if json.Unmarshal(d.Body, &ev) == nil {
			title, _, _ = strings.Cut(ev.Text, "\n")
			title, _, _ = strings.Cut(title, " · http")
			// The first sign is for a list in Slack or an inbox. Here a square says the same.
			title = strings.TrimLeftFunc(strings.ReplaceAll(title, "*", ""), func(c rune) bool { return !unicode.IsLetter(c) && !unicode.IsDigit(c) })
		}
		out = append(out, messageRow{Delivery: d, To: to, Title: title, Email: strings.HasPrefix(d.Target, "mailto:"), Current: slices.Contains(now, d.Target)})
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

// recipientName is how the forms of the page name a recipient.
func recipientName(target string) string {
	if a, ok := strings.CutPrefix(target, "mailto:"); ok {
		return a
	}
	return webhookName
}

// OnItsWay says that the state can change any moment.
func (m messageRow) OnItsWay() bool {
	return m.State == store.DeliverySending || m.State == store.DeliveryQueued && (m.NextAt == nil || !m.NextAt.After(time.Now()))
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
		return "accepted by the webhook " + ago(m.EndAt)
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
	s.messagesPage(w, r, 200, p, "", nil)
}

// messagesPage shows who is told and what was sent. alertTo and actErr are what somebody typed and what is wrong with it.
func (s *Server) messagesPage(w http.ResponseWriter, r *http.Request, code int, p *store.Project, alertTo string, actErr error) {
	list, err := s.Store.Deliveries(r.Context(), p.ID, maxMessages)
	if err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	d := s.page(r, "Alerts · "+p.Name, "projects")
	rows := messageRows(p, list)
	d["Project"], d["Tab"], d["Messages"], d["Max"] = p, "messages", rows, maxMessages
	routes := routesOf(s.recipients(r, p))
	d["Routes"], d["Say"], d["AlertTo"], d["AlertError"] = routes, sayOfAlerts(routes), alertTo, actErr
	s.tabCounts(r, p, d)
	if actErr == nil && slices.ContainsFunc(rows, func(m messageRow) bool { return m.OnItsWay() && time.Since(m.CreatedAt) < 5*time.Minute }) {
		d["Refresh"] = 2
	}
	s.renderCode(w, code, "messages", d)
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
	To      string // for people
	Name    string // for the forms
	Last    *messageRow
	Stopped bool // by the owner of the address
}

func (s *Server) recipients(r *http.Request, p *store.Project) (out []recipient) {
	targets := p.AlertTargets()
	last, err := s.Store.LastDeliveries(r.Context(), p.ID, targets)
	if err != nil {
		s.Log.Error("last messages", "project", p.ID, "err", err)
	}
	rows := messageRows(p, last)
	for _, t := range targets {
		x := recipient{To: targetName(t), Name: recipientName(t)}
		for i := range rows {
			if rows[i].Target == t {
				x.Last = &rows[i]
			}
		}
		out = append(out, x)
	}
	for a := range strings.SplitSeq(p.AlertEmail, ", ") {
		if a != "" && p.StoppedBy(a) {
			out = append(out, recipient{To: a, Name: a, Stopped: true})
		}
	}
	return out
}

// alertRoute is the way of the last message to one recipient, as the page draws it: how far it came, and what that means.
type alertRoute struct {
	recipient
	Class string // refused, trying, ended, accepted or idle
	Web   bool
	Word  string
	At    string // how far it came, of the whole way
	Wrote string // what TagProof did
	Far   string // what the other side did
	Says  string
	Exact string // the answer as it came, for who can repair it
}

// Square is the same for a line of the list of messages.
func (m messageRow) Square() string {
	switch {
	case m.State == store.DeliveryFailed:
		return "refused"
	case m.State == store.DeliverySent:
		return "accepted"
	}
	return "trying"
}

func routesOf(list []recipient) (out []alertRoute) {
	for _, x := range list {
		t := alertRoute{recipient: x, Web: x.Name == webhookName, Wrote: "wrote it", At: "33.33%"}
		server, place := "The mail server", "Look in the inbox to be sure: a mail can still end in the spam folder."
		if t.Web {
			server, place = "The webhook", "Look in the channel to be sure."
		}
		switch m := x.Last; {
		case x.Stopped:
			t.Class, t.Word, t.At, t.Wrote, t.Far = "ended", "Stopped", "0%", "writes nothing here", "nothing is sent"
			t.Says = "The owner of this address ended the messages. Only they can start them again, with the link in one of the emails."
		case m == nil, m.State == store.DeliveryDropped:
			t.Class, t.Word, t.At, t.Wrote, t.Far = "idle", "No message yet", "0%", "wrote nothing yet", "nothing was sent"
			t.Says = "The first message is written when a problem opens, when it is fixed, or when a scan cannot run. Send a test to see that it arrives."
		case m.State == store.DeliverySent:
			t.Class, t.Word, t.Far = "accepted", "Accepted", "took it"
			t.Says = fmt.Sprintf("%s took the last message %s. %s", server, ago(m.EndAt), place)
		case m.State == store.DeliveryFailed:
			t.Class, t.Word = "refused", "Not delivered"
			t.Far, t.Says = whyNot(t.Web, m.Error)
			t.Says += fmt.Sprintf(" The last message was given up after %d %s.", m.Attempts, plural(m.Attempts, "try", "tries"))
			t.Exact = capital(m.Error)
		default:
			t.Class, t.Word, t.At, t.Far, t.Says = "trying", "On its way", "16.6%", "has not got it yet", "It is sent in a moment."
			if m.State == store.DeliverySending {
				t.Says = "It is being sent now."
			}
			if m.Error != "" {
				t.Far, t.Says = whyNot(t.Web, m.Error)
				t.Exact = capital(m.Error)
				if m.NextAt != nil && m.NextAt.After(time.Now()) {
					t.Says += fmt.Sprintf(" Try %d of %d starts %s.", m.Attempts+1, m.Tries(), ago(m.NextAt))
				} else {
					t.Says += " It is tried again now."
				}
			}
		}
		out = append(out, t)
	}
	// What needs somebody comes first.
	rank := map[string]int{"refused": 0, "trying": 1, "ended": 2, "idle": 3, "accepted": 4}
	slices.SortStableFunc(out, func(a, b alertRoute) int { return rank[a.Class] - rank[b.Class] })
	return out
}

// whyNot says an error of a delivery in plain words: what the other side did, and what that means.
func whyNot(web bool, err string) (far, says string) {
	low := strings.ToLower(err)
	has := func(words ...string) bool {
		return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(low, w) })
	}
	server := "The mail server"
	if web {
		server = "The webhook"
	}
	if answer, ok := strings.CutPrefix(err, "webhook answered "); ok {
		more := "."
		switch {
		case has("answered 404", "answered 410"):
			more = ": this link does not exist any more. Make a new one and put it here."
		case has("answered 401", "answered 403"):
			more = ": this link may not post there. Make a new one and put it here."
		case has("answered 429"):
			more = ": it got too many messages at once."
		case has("answered 5"):
			more = ": something is wrong on their side."
		}
		return "refused it", "The webhook answered “" + answer + "”" + more
	}
	switch {
	case has("no such host"):
		if web {
			return "was not found", "There is no server at this address. Look for a typing mistake in the link."
		}
		return "was not found", "The mail server was not found. Whoever runs this TagProof server has to look at its mail settings."
	case has("timeout", "deadline exceeded", "timed out"):
		return "did not answer", server + " did not answer in time."
	case has("certificate", "x509", "tls:"):
		return "is not safe", "The connection to it is not safe: its certificate was not accepted."
	case has("connection refused", "actively refused"):
		if web {
			return "refused it", "Nobody answered at this address: the computer there refused the connection."
		}
		return "refused it", "The mail server refused the connection."
	case has("not reached"):
		return "did not answer", server + " could not be reached."
	case has("sign-in"):
		return "refused it", "The mail server did not accept the sign-in. Whoever runs this TagProof server has to look at its mail settings."
	case has("refused the sender"):
		return "refused it", "The mail server does not let TagProof send from its address. Whoever runs this TagProof server has to look at its mail settings."
	case has("refused the message"):
		return "refused it", "The mail server read the message and refused it."
	case has("mail server refused"):
		return "refused it", "The mail server does not take mail for this address. Look for a typing mistake in it."
	case has("mail not sent"):
		return "refused it", "The mail service did not send it."
	case has("not set up"):
		return "is not set up", "This TagProof server can no longer send email."
	}
	return "did not take it", "The message did not go through."
}

// sayOfAlerts is the first line: whether the messages get through.
func sayOfAlerts(list []alertRoute) shopSay {
	by := map[string][]alertRoute{}
	for _, x := range list {
		by[x.Class] = append(by[x.Class], x)
	}
	names := func(l []alertRoute) string {
		var out []string
		for _, x := range l {
			out = append(out, x.To)
		}
		return listOf(out)
	}
	bad, trying, ended, idle, good := by["refused"], by["trying"], by["ended"], by["idle"], by["accepted"]
	took := ""
	switch n := len(good); {
	case n == 1 && good[0].Web:
		took = " " + good[0].To + " took it."
	case n == 1:
		took = " The mail server of " + good[0].To + " took it."
	case n > 1:
		took = fmt.Sprintf(" The other %d were accepted.", n)
	}
	switch n := len(bad); {
	case len(list) == 0:
		return shopSay{"Nobody is told", "A problem is only visible on these pages until you add somebody."}
	case n > 0:
		did := "did not get the last message"
		if !slices.ContainsFunc(bad, func(x alertRoute) bool { return x.Far != "refused it" || !x.Web }) {
			did = "refused the last message"
		}
		return shopSay{numberWord(n) + plural(n, " address gets nothing", " addresses get nothing"), names(bad) + " " + did + "." + took}
	case len(trying) > 0:
		n := len(trying)
		more := "It was written a moment ago."
		if slices.ContainsFunc(trying, func(x alertRoute) bool { return x.Exact != "" }) {
			more = names(trying) + plural(n, " has", " have") + " not got it yet. It is tried again by itself."
		}
		return shopSay{numberWord(n) + plural(n, " message is on its way", " messages are on their way"), more}
	case len(ended) > 0:
		n := len(ended)
		more := "Only they can start them again. "
		if rest := append(slices.Clone(idle), good...); len(rest) > 0 {
			more += names(rest) + plural(len(rest), " still gets every message.", " still get every message.")
		} else {
			more += "Nobody else is told."
		}
		return shopSay{numberWord(n) + plural(n, " reader ended the messages", " readers ended the messages"), more}
	case len(good) == 0:
		return shopSay{"No message was sent yet", "One is written when a problem opens, when it is fixed, and when a scan cannot run."}
	case len(good) == 1:
		more := "The server of " + good[0].To + " took it. Nobody can see from here whether it was read."
		if len(idle) > 0 {
			more += " " + names(idle) + plural(len(idle), " has", " have") + " had none yet."
		}
		return shopSay{"The last message was accepted", more}
	}
	who := "Both servers"
	if len(good) > 2 {
		who = fmt.Sprintf("All %d servers", len(good))
	}
	more := who + " took the last one. Nobody can see from here whether it was read."
	if len(idle) > 0 {
		more += " " + names(idle) + plural(len(idle), " has", " have") + " had none yet."
	}
	return shopSay{"Every message was accepted", more}
}
