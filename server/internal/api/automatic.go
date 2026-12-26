package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"tagproof/server/internal/schedule"
	"tagproof/server/internal/store"
)

// What starts by itself: schedules in the time zone of the project, the wait after a deploy, the pause, and stopping a
// scan that waits or runs.

const maxDeployDelay = 24 * 60 // minutes

// zones are offered in the form. Any other name of the IANA list works too.
var zones = strings.Fields(`UTC Europe/London Europe/Dublin Europe/Lisbon Europe/Paris Europe/Berlin Europe/Madrid Europe/Rome Europe/Amsterdam
Europe/Brussels Europe/Zurich Europe/Vienna Europe/Prague Europe/Warsaw Europe/Budapest Europe/Copenhagen Europe/Stockholm Europe/Oslo Europe/Helsinki
Europe/Athens Europe/Bucharest Europe/Kyiv Europe/Istanbul Africa/Casablanca Africa/Lagos Africa/Cairo Africa/Johannesburg Africa/Nairobi Asia/Jerusalem
Asia/Riyadh Asia/Dubai Asia/Karachi Asia/Kolkata Asia/Dhaka Asia/Bangkok Asia/Ho_Chi_Minh Asia/Jakarta Asia/Singapore Asia/Kuala_Lumpur Asia/Manila
Asia/Hong_Kong Asia/Shanghai Asia/Taipei Asia/Seoul Asia/Tokyo Australia/Perth Australia/Brisbane Australia/Adelaide Australia/Sydney Pacific/Auckland
America/St_Johns America/Halifax America/New_York America/Toronto America/Chicago America/Denver America/Phoenix America/Los_Angeles America/Vancouver
America/Anchorage Pacific/Honolulu America/Mexico_City America/Bogota America/Lima America/Santiago America/Argentina/Buenos_Aires America/Sao_Paulo`)

// ---------- a schedule as a person chooses it ----------

type scheduleForm struct {
	Kind    string // "" | hourly | six | daily | weekdays | weekly | custom
	At      string // 06:00
	Weekday string // 0 is Sunday
	Cron    string
}

var scheduleKinds = []option{
	{Value: "", Label: "Manual only"}, {Value: "@hourly", Label: "Every hour"}, {Value: "0 */6 * * *", Label: "Every 6 hours"},
	{Value: "daily", Label: "Every day"}, {Value: "weekdays", Label: "Weekdays"}, {Value: "weekly", Label: "Every week"}, {Value: "custom", Label: "Cron"},
}

var weekdays = []option{{Value: "1", Label: "Monday"}, {Value: "2", Label: "Tuesday"}, {Value: "3", Label: "Wednesday"}, {Value: "4", Label: "Thursday"}, {Value: "5", Label: "Friday"}, {Value: "6", Label: "Saturday"}, {Value: "0", Label: "Sunday"}}

var reAtFixedTime = regexp.MustCompile(`^([0-5]?\d) ([01]?\d|2[0-3]) \* \* (\*|1-5|[0-6])$`)

func scheduleFormOf(spec string) scheduleForm {
	f := scheduleForm{Kind: spec, At: "06:00", Weekday: "1"}
	if m := reAtFixedTime.FindStringSubmatch(spec); m != nil {
		minute, _ := strconv.Atoi(m[1])
		hour, _ := strconv.Atoi(m[2])
		f.At = fmt.Sprintf("%02d:%02d", hour, minute)
		switch m[3] {
		case "*":
			f.Kind = "daily"
		case "1-5":
			f.Kind = "weekdays"
		default:
			f.Kind, f.Weekday = "weekly", m[3]
		}
		return f
	}
	if !slices.ContainsFunc(scheduleKinds, func(o option) bool { return o.Value == spec }) {
		f.Kind, f.Cron = "custom", spec
	}
	return f
}

func (f scheduleForm) Kinds() []option {
	out := slices.Clone(scheduleKinds)
	for i := range out {
		out[i].Selected = out[i].Value == f.Kind
	}
	return out
}

func (f scheduleForm) Weekdays() []option {
	out := slices.Clone(weekdays)
	for i := range out {
		out[i].Selected = out[i].Value == f.Weekday
	}
	return out
}

// scheduleOf is what the form shows: what was typed, when it comes back with an error, else what is saved.
func scheduleOf(r *http.Request, saved string) scheduleForm {
	kind := r.PostFormValue("preset")
	if r.Method != http.MethodPost || !slices.ContainsFunc(scheduleKinds, func(o option) bool { return o.Value == kind }) {
		return scheduleFormOf(saved)
	}
	return scheduleForm{Kind: kind, At: r.PostFormValue("at"), Weekday: cmpOr(r.PostFormValue("weekday"), "1"), Cron: strings.TrimSpace(r.PostFormValue("schedule"))}
}

// readSchedule puts the fields of the form together. Without them (a script, an older page) "schedule" is the expression.
func readSchedule(r *http.Request) (string, error) {
	kind, sent := r.PostForm["preset"]
	cron := strings.TrimSpace(r.PostFormValue("schedule"))
	if !sent || len(kind) == 0 {
		return cron, nil
	}
	if kind[0] == "custom" {
		if cron == "" {
			return "", errors.New("schedule: write a cron expression, for example 0 6 * * 1-5")
		}
		return cron, nil
	}
	days := map[string]string{"daily": "*", "weekdays": "1-5", "weekly": r.PostFormValue("weekday")}[kind[0]]
	if days == "" {
		return kind[0], nil
	}
	at, err := time.Parse("15:04", strings.TrimSpace(r.PostFormValue("at")))
	if err != nil {
		return "", errors.New("schedule: choose a time, for example 06:00")
	}
	return fmt.Sprintf("%d %d * * %s", at.Minute(), at.Hour(), days), nil
}

// browserZone is the time zone a form was sent from. The person did not choose it, so one we do not know is no error.
func browserZone(r *http.Request) string {
	zone := r.PostFormValue("tz")
	if _, err := schedule.Zone(zone); err != nil {
		return ""
	}
	return zone
}

func scheduleLabel(spec string) string {
	f := scheduleFormOf(spec)
	switch f.Kind {
	case "":
		return "manual and deploys only"
	case "daily", "weekdays":
		return f.Kind + " " + f.At
	case "weekly":
		for _, d := range weekdays {
			if d.Value == f.Weekday {
				return d.Label + "s " + f.At
			}
		}
	case "custom":
		return "cron " + spec
	}
	for _, k := range scheduleKinds {
		if k.Value == f.Kind {
			return strings.ToLower(k.Label)
		}
	}
	return spec
}

// nextRun checks a schedule and says when it comes first.
func nextRun(spec, zone string, after time.Time) (*time.Time, error) {
	loc, err := schedule.Zone(zone)
	if err != nil {
		return nil, err
	}
	if err := schedule.Check(spec, loc); err != nil {
		return nil, err
	}
	return schedule.Next(spec, loc, after)
}

// comingRuns are the next times of a schedule, to see that it is what was meant.
func comingRuns(p *store.Project, n int) (out []time.Time) {
	if p.PausedAt != nil {
		return nil
	}
	for at := p.NextRunAt; at != nil && len(out) < n; {
		out = append(out, *at)
		next, err := nextRun(p.Schedule, p.Timezone, *at)
		if err != nil {
			break
		}
		at = next
	}
	return out
}

func zoneName(zone string) string {
	if zone != "" {
		return zone
	}
	if n := time.Local.String(); n != "Local" && n != "" {
		return n
	}
	return "server time (UTC" + time.Now().Format("-07:00") + ")"
}

// clockIn is a moment as the clocks of a zone show it.
func clockIn(zone string, t time.Time) string {
	loc, err := schedule.Zone(zone)
	if err != nil {
		loc = time.Local
	}
	return t.In(loc).Format("Mon 2 Jan, 15:04")
}

// saveProject saves the settings. The schedule of the reconciliation follows the time zone.
func (s *Server) saveProject(ctx context.Context, was, p *store.Project) error {
	if err := s.Store.UpdateProject(ctx, p); err != nil {
		return err
	}
	if was.Timezone == p.Timezone {
		return nil
	}
	cfg, err := s.Store.GetReconConfig(ctx, p.ID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && cfg.Schedule == "") {
		return nil
	} else if err != nil {
		return err
	}
	next, err := nextRun(cfg.Schedule, p.Timezone, time.Now())
	if err != nil {
		return err
	}
	return s.Store.SetReconNextRun(ctx, p.ID, next)
}

// ---------- pause, stop, start now ----------

func (s *Server) setPaused(ctx context.Context, p *store.Project, on bool) error {
	if on {
		return s.Store.Pause(ctx, p.ID)
	}
	now := time.Now()
	next, err := nextRun(p.Schedule, p.Timezone, now)
	if err != nil {
		return err
	}
	var nextRecon *time.Time
	if cfg, err := s.Store.GetReconConfig(ctx, p.ID); err == nil {
		if nextRecon, err = nextRun(cfg.Schedule, p.Timezone, now); err != nil {
			return err
		}
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	return s.Store.Resume(ctx, p.ID, next, nextRecon)
}

func (s *Server) uiPause(w http.ResponseWriter, r *http.Request) {
	p := s.projectPost(w, r)
	if p == nil {
		return
	}
	on := r.PostFormValue("on") == "1"
	if err := s.setPaused(r.Context(), p, on); err != nil {
		s.Log.Error("pause", "project", p.ID, "on", on, "err", err)
		http.Error(w, "internal error", 500)
		return
	}
	done := map[bool]string{true: "paused", false: "resumed"}[on]
	did(r, done+" the automatic checks")
	http.Redirect(w, r, fmt.Sprintf("/projects/%d?done=%s", p.ID, done), http.StatusSeeOther)
}

func (s *Server) apiPause(on bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := s.apiProject(w, r)
		if p == nil {
			return
		}
		if err := s.setPaused(r.Context(), p, on); err != nil {
			s.fail(w, err)
			return
		}
		p, err := s.Store.GetProject(r.Context(), p.ID)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, s.view(r.Context(), *p, true))
	}
}

// scanPost is the scan a form post is about.
func (s *Server) scanPost(w http.ResponseWriter, r *http.Request) *store.Scan {
	if !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return nil
	}
	id, ok := pathID(r)
	if ok {
		if sc, err := s.Store.GetScan(r.Context(), id); err == nil {
			return sc
		}
	}
	http.NotFound(w, r)
	return nil
}

func (s *Server) uiCancelScan(w http.ResponseWriter, r *http.Request) {
	sc := s.scanPost(w, r)
	if sc == nil {
		return
	}
	stopped, err := s.Store.CancelScan(r.Context(), sc.ID)
	if err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	done := map[bool]string{true: "?done=cancelled", false: ""}[stopped] // it may have ended a moment ago
	http.Redirect(w, r, fmt.Sprintf("/scans/%d%s", sc.ID, done), http.StatusSeeOther)
}

func (s *Server) uiStartNow(w http.ResponseWriter, r *http.Request) {
	sc := s.scanPost(w, r)
	if sc == nil {
		return
	}
	if err := s.Store.StartNow(r.Context(), sc.ID); err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/scans/%d", sc.ID), http.StatusSeeOther)
}

func (s *Server) apiCancelScan(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "not found")
		return
	}
	stopped, err := s.Store.CancelScan(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	sc, err := s.Store.GetScan(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if !stopped {
		writeErr(w, 409, "this scan has ended already: "+sc.Status)
		return
	}
	writeJSON(w, 200, sc)
}
