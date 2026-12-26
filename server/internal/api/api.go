// Package api serves the JSON API, the deploy webhook, scan report files and the web UI.
package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"tagproof/server/internal/alert"
	"tagproof/server/internal/diff"
	"tagproof/server/internal/health"
	"tagproof/server/internal/ingest"
	"tagproof/server/internal/pull"
	"tagproof/server/internal/report"
	"tagproof/server/internal/scanner"
	"tagproof/server/internal/store"
	"tagproof/server/internal/tidy"
	"tagproof/server/internal/vault"
)

type Server struct {
	Store     *store.Store
	Scanner   scanner.Scanner
	Token     string // if set, required for the API (Bearer) and the UI (sign-in page, or Basic auth for scripts)
	PublicURL string
	Version   string
	Log       *slog.Logger
	Ingest    *ingest.Hub // server-side events from the sites' backends; nil turns /ingest off
	DataDir   string      // uploaded reconciliation files live under it

	// PublicAudit lets anyone with the address of this server audit a site at /audit, without signing in.
	PublicAudit bool
	// AuditWorkers is how many audits run at once, to tell people how long they will wait.
	AuditWorkers int
	// AuditAllowPrivate accepts localhost and private addresses in audits asked for by the owner.
	AuditAllowPrivate bool
	// TrustProxy reads the visitor's address from the last X-Forwarded-For entry (set by your reverse proxy).
	TrustProxy bool

	// Vault seals the keys of connected shops and accounts, Dial reaches them. Without them nothing can be connected.
	Vault *vault.Vault
	Dial  func(kind, account string, secret []byte) (pull.Source, error)

	// Limits is what the server was started with, for the page about it.
	Limits health.Limits
	// Notifier sends news for the owner; MailReady says it can send email.
	Notifier  Notifier
	MailReady bool
	// NotifyTo is told when a visitor asks for daily checks (a target for Notifier). Empty: only the web pages show it.
	NotifyTo string

	upgrades  upgradeCache
	baselines baselineCache
	sources   sync.Mutex // held while the order sources of a project are read, changed and written
	attempts  limiter    // failed UI sign-ins per client address
	visitors  visitRate  // public audits per client address
	askers    visitRate  // requests for daily checks per client address
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") })

	api := http.NewServeMux()
	api.HandleFunc("GET /api/health", s.apiHealth)
	api.HandleFunc("GET /api/projects", s.listProjects)
	api.HandleFunc("POST /api/projects", s.createProject)
	api.HandleFunc("GET /api/projects/{id}", s.getProject)
	api.HandleFunc("PUT /api/projects/{id}", s.updateProject)
	api.HandleFunc("DELETE /api/projects/{id}", s.deleteProject)
	api.HandleFunc("POST /api/projects/{id}/scans", s.startScan)
	api.HandleFunc("GET /api/projects/{id}/scans", s.listScans)
	api.HandleFunc("GET /api/projects/{id}/trend", s.trend)
	api.HandleFunc("GET /api/scans/{id}", s.getScan)
	api.HandleFunc("GET /api/projects/{id}/incidents", s.apiIncidents)
	api.HandleFunc("POST /api/projects/{id}/alerts/test", s.apiTestAlert)
	api.HandleFunc("GET /api/projects/{id}/messages", s.apiMessages)
	api.HandleFunc("POST /api/projects/{id}/messages/{message}/resend", s.apiResend)
	api.HandleFunc("POST /api/scans/{id}/cancel", s.apiCancelScan)
	api.HandleFunc("POST /api/projects/{id}/pause", s.apiPause(true))
	api.HandleFunc("POST /api/projects/{id}/resume", s.apiPause(false))
	api.HandleFunc("GET /api/projects/{id}/recon", s.apiRecon)
	api.HandleFunc("PUT /api/projects/{id}/recon", s.apiSaveRecon)
	api.HandleFunc("PUT /api/projects/{id}/recon/files/{slot}", s.apiUploadRecon)
	api.HandleFunc("POST /api/projects/{id}/recon/runs", s.apiStartRecon)
	api.HandleFunc("GET /api/projects/{id}/recon/runs", s.apiListRecon)
	api.HandleFunc("GET /api/recon-runs/{id}", s.apiReconRun)
	api.HandleFunc("GET /api/audits", s.apiListAudits)
	api.HandleFunc("POST /api/audits", s.apiStartAudit)
	api.HandleFunc("GET /api/audits/{id}", s.apiGetAudit)
	api.HandleFunc("DELETE /api/audits/{id}", s.apiDeleteAudit)
	api.HandleFunc("PUT /api/audits/{id}/share", s.apiShareAudit)
	api.HandleFunc("POST /api/audits/{id}/monitor", s.apiMonitorAudit)
	api.HandleFunc("POST /api/audits/{id}/recheck", s.apiRecheckAudit)
	api.HandleFunc("GET /api/audits/{id}/files/{file}", s.auditFile)
	api.HandleFunc("GET /api/projects/{id}/plan-upgrade", s.apiUpgrade)
	api.HandleFunc("POST /api/projects/{id}/plan-upgrade", s.apiStartUpgrade)
	api.HandleFunc("DELETE /api/projects/{id}/plan-upgrade", s.apiDropUpgrade)
	api.HandleFunc("POST /api/projects/{id}/plan-upgrade/apply", s.apiApplyUpgrade)
	api.HandleFunc("GET /api/projects/{id}/baseline", s.apiBaseline)
	api.HandleFunc("POST /api/projects/{id}/baseline/approve", s.apiApproveBaseline)
	api.HandleFunc("GET /api/projects/{id}/plan-versions", s.apiPlanVersions)
	api.HandleFunc("POST /api/projects/{id}/plan-versions/{version}/restore", s.apiRestorePlan)
	mux.Handle("/api/", s.bearer(api))

	// Deploy webhook: authenticated by the project's own secret token, so CI never needs the admin token.
	mux.HandleFunc("POST /hooks/deploy/{token}", s.deployHook)
	mux.HandleFunc("POST /ingest/{token}/{rest...}", s.ingestCall)
	mux.HandleFunc("GET /ingest/{token}/{$}", s.ingestPing)

	// Public parts of the UI: assets and the sign-in page.
	mux.HandleFunc("GET /static/", s.staticFile)
	mux.HandleFunc("GET /audit", s.publicAuditForm)
	mux.HandleFunc("GET /audit/example", s.exampleAudit)
	mux.HandleFunc("POST /audit", s.publicAuditStart)
	mux.HandleFunc("GET /demo", s.demoStart)
	mux.HandleFunc("GET /demo/report", s.demoReport)
	mux.HandleFunc("GET /demo/monitoring", s.demoMonitoring)
	mux.HandleFunc("GET /demo/scan-report", s.demoFile("scan-report.html"))
	mux.HandleFunc("GET /demo/orders", s.demoOrders)
	mux.HandleFunc("GET /demo/orders-report", s.demoFile("orders-report.html"))
	mux.HandleFunc("GET /r/{token}/{$}", s.sharedAudit)
	mux.HandleFunc("GET /r/{token}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/r/"+url.PathEscape(r.PathValue("token"))+"/", http.StatusSeeOther)
	})
	mux.HandleFunc("GET /r/{token}/audit.pdf", s.sharedAuditPDF("audit.pdf"))
	mux.HandleFunc("GET /r/{token}/summary.pdf", s.sharedAuditPDF("summary.pdf"))
	mux.HandleFunc("GET /r/{token}/monitor", s.askDaily)
	mux.HandleFunc("POST /r/{token}/monitor", s.askDailyPost)
	mux.HandleFunc("GET /stop/{token}", s.stopPage)
	mux.HandleFunc("POST /stop/{token}", s.stopPost)
	mux.HandleFunc("GET /login", s.uiLogin)
	mux.HandleFunc("POST /login", s.uiLoginPost)
	mux.HandleFunc("POST /logout", s.uiLogout)
	mux.HandleFunc("POST /theme", s.uiTheme)

	ui := http.NewServeMux()
	ui.HandleFunc("GET /{$}", s.uiProjects)
	ui.HandleFunc("GET /about", s.uiAbout)
	ui.HandleFunc("GET /server", s.uiHealth)
	ui.HandleFunc("GET /start", s.uiStart)
	ui.HandleFunc("GET /audits", s.uiAudits)
	ui.HandleFunc("POST /audits", s.uiStartAudit)
	ui.HandleFunc("POST /audits/branding", s.uiSaveBranding)
	ui.HandleFunc("GET /audits/{id}", s.uiAudit)
	ui.HandleFunc("GET /audits/{id}/files/{file}", s.auditFile)
	ui.HandleFunc("POST /audits/{id}/share", s.uiShareAudit)
	ui.HandleFunc("POST /audits/{id}/monitor", s.uiMonitorAudit)
	ui.HandleFunc("POST /audits/{id}/recheck", s.uiRecheckAudit)
	ui.HandleFunc("GET /audits/{id}/plan", s.uiPlanForm)
	ui.HandleFunc("POST /audits/{id}/plan", s.uiPlanPost)
	ui.HandleFunc("POST /audits/{id}/request/drop", s.uiDropRequest)
	ui.HandleFunc("POST /audits/{id}/delete", s.uiDeleteAudit)
	ui.HandleFunc("GET /brand/logo", s.uiBrandLogo)
	ui.HandleFunc("GET /projects/new", s.uiNewProject)
	ui.HandleFunc("POST /projects/new", s.uiCreateProject)
	ui.HandleFunc("GET /projects/{id}", s.uiProject)
	ui.HandleFunc("GET /projects/{id}/settings", s.uiSettings)
	ui.HandleFunc("POST /projects/{id}/settings", s.uiSaveSettings)
	ui.HandleFunc("POST /projects/{id}/delete", s.uiDeleteProject)
	ui.HandleFunc("POST /projects/{id}/scan", s.uiStartScan)
	ui.HandleFunc("POST /projects/{id}/watch", s.uiWatch)
	ui.HandleFunc("GET /projects/{id}/upgrade", s.uiUpgrade)
	ui.HandleFunc("POST /projects/{id}/upgrade", s.uiStartUpgrade)
	ui.HandleFunc("POST /projects/{id}/upgrade/apply", s.uiApplyUpgrade)
	ui.HandleFunc("POST /projects/{id}/upgrade/drop", s.uiDropUpgrade)
	ui.HandleFunc("GET /projects/{id}/baseline", s.uiBaseline)
	ui.HandleFunc("POST /projects/{id}/baseline/approve", s.uiApproveBaseline)
	ui.HandleFunc("GET /projects/{id}/versions/{version}", s.uiPlanVersion)
	ui.HandleFunc("POST /projects/{id}/versions/{version}/restore", s.uiRestorePlan)
	ui.HandleFunc("POST /projects/{id}/alerts", s.uiAddAlerts)
	ui.HandleFunc("POST /projects/{id}/alerts/remove", s.uiDropAlerts)
	ui.HandleFunc("POST /projects/{id}/alerts/test", s.uiTestAlert)
	ui.HandleFunc("POST /projects/{id}/pause", s.uiPause)
	ui.HandleFunc("GET /projects/{id}/problems", s.uiProblems)
	ui.HandleFunc("GET /projects/{id}/messages", s.uiMessages)
	ui.HandleFunc("POST /projects/{id}/messages/{message}/resend", s.uiResend)
	ui.HandleFunc("GET /scans/{id}", s.uiScan)
	ui.HandleFunc("POST /scans/{id}/cancel", s.uiCancelScan)
	ui.HandleFunc("POST /scans/{id}/now", s.uiStartNow)
	ui.HandleFunc("GET /scans/{id}/files/{file...}", s.reportFile)
	ui.HandleFunc("GET /projects/{id}/recon", s.uiRecon)
	ui.HandleFunc("POST /projects/{id}/recon", s.uiSaveRecon)
	ui.HandleFunc("POST /projects/{id}/recon/run", s.uiStartRecon)
	ui.HandleFunc("GET /projects/{id}/recon/import", s.uiImportCompare)
	ui.HandleFunc("GET /projects/{id}/recon/import-tool", s.uiImportTool)
	ui.HandleFunc("GET /projects/{id}/recon/import/{slot}", s.uiImport)
	ui.HandleFunc("POST /projects/{id}/recon/import/{slot}", s.uiImportFile)
	ui.HandleFunc("POST /projects/{id}/recon/import/{slot}/save", s.uiImportSave)
	ui.HandleFunc("POST /projects/{id}/recon/import/{slot}/discard", s.uiImportDiscard)
	ui.HandleFunc("GET /projects/{id}/recon/connect/{slot}", s.uiConnect)
	ui.HandleFunc("POST /projects/{id}/recon/connect/{slot}", s.uiConnectCheck)
	ui.HandleFunc("POST /projects/{id}/recon/connect/{slot}/confirm", s.uiConnectConfirm)
	ui.HandleFunc("POST /projects/{id}/recon/connect/{slot}/cancel", s.uiConnectCancel)
	ui.HandleFunc("POST /projects/{id}/recon/connect/{slot}/load", s.uiConnectLoad)
	ui.HandleFunc("POST /projects/{id}/recon/connect/{slot}/disconnect", s.uiDisconnect)
	ui.HandleFunc("GET /recon-runs/{id}", s.uiReconRun)
	ui.HandleFunc("GET /recon-runs/{id}/files/{file}", s.reconFile)
	mux.Handle("/", s.ui(ui))
	return securityHeaders(mux)
}

func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		h.ServeHTTP(w, r)
	})
}

func (s *Server) tokenOK(given string) bool {
	return subtle.ConstantTimeCompare([]byte(given), []byte(s.Token)) == 1
}

func (s *Server) bearer(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Token != "" {
			given, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok || !s.tokenOK(given) {
				writeErr(w, http.StatusUnauthorized, "missing or wrong API token")
				return
			}
		}
		h.ServeHTTP(w, r)
	})
}

// ---- helpers ----

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	s.Log.Error("request failed", "err", err)
	writeErr(w, http.StatusInternalServerError, "internal error")
}

// ---- projects ----

type projectInput struct {
	Name       string   `json:"name"`
	BaseURL    string   `json:"base_url"`
	Devices    []string `json:"devices"`
	Journeys   string   `json:"journeys"`
	Plan       string   `json:"plan"`
	Schedule   string   `json:"schedule"`
	WebhookURL string   `json:"webhook_url"`
	// AlertEmail is who gets alerts by email, separated by commas; omitted keeps the current setting.
	AlertEmail *string `json:"alert_email,omitempty"`
	// ServerEvents turns server-side event checks on or off; omitted keeps the current setting.
	ServerEvents *bool `json:"server_events,omitempty"`
	// WatchChanges scans when a new GTM version or another Shopify theme goes live; omitted keeps the current setting.
	WatchChanges *bool `json:"watch_changes,omitempty"`
	// Timezone is where the schedule is read, such as "Europe/Berlin"; "" is the zone of the server. Omitted keeps it.
	Timezone *string `json:"timezone,omitempty"`
	// DeployDelay is how many minutes after a deploy the scan starts; omitted keeps the current setting.
	DeployDelay *int `json:"deploy_delay,omitempty"`
}

type projectView struct {
	store.Project
	DeployURL  string      `json:"deploy_url,omitempty"`
	IngestURL  string      `json:"ingest_url,omitempty"`
	LatestScan *store.Scan `json:"latest_scan,omitempty"`
	// Watch is what is live on the site, when changes are watched.
	Watch *store.Watch `json:"watch,omitempty"`
}

func (s *Server) view(ctx context.Context, p store.Project, withSecret bool) projectView {
	v := projectView{Project: p}
	if withSecret {
		v.DeployURL = s.PublicURL + "/hooks/deploy/" + p.DeployToken
		v.IngestURL = s.ingestURL(&p)
	} else {
		v.DeployToken = ""
	}
	v.IngestToken = ""
	if sc, err := s.Store.LatestScan(ctx, p.ID); err == nil {
		v.LatestScan = sc
	}
	if wa, err := s.Store.GetWatch(ctx, p.ID); err == nil {
		v.Watch = wa
	}
	return v
}

func checkHTTPURL(field, raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%s must be an http(s) URL", field)
	}
	return nil
}

// apply validates input and copies it onto p. The plan and journeys are checked by the CLI itself.
func (s *Server) apply(ctx context.Context, in projectInput, p *store.Project) (int, error) {
	in.Name = strings.TrimSpace(in.Name)
	for _, v := range []string{in.Name, in.BaseURL, in.Journeys, in.Plan, in.Schedule, in.WebhookURL} {
		if !utf8.ValidString(v) {
			return 400, errors.New("the text is not valid UTF-8; save the files as UTF-8 and try again")
		}
	}
	if in.Name == "" || len(in.Name) > 120 {
		return 400, errors.New("name is required (max 120 characters)")
	}
	if strings.TrimSpace(in.Journeys) == "" || strings.TrimSpace(in.Plan) == "" {
		return 400, errors.New("journeys and plan (YAML text) are required")
	}
	for _, f := range []struct{ name, val string }{{"base_url", in.BaseURL}, {"webhook_url", in.WebhookURL}} {
		if err := checkHTTPURL(f.name, f.val); err != nil {
			return 400, err
		}
	}
	for _, d := range in.Devices {
		if strings.TrimSpace(d) == "" || strings.Contains(d, ",") {
			return 400, errors.New("devices must be non-empty names without commas")
		}
	}
	email := p.AlertEmail
	if in.AlertEmail != nil {
		var err error
		if email, err = alert.ParseEmails(*in.AlertEmail); err != nil {
			return 400, fmt.Errorf("alert email: %w", err)
		}
		if email != "" && email != p.AlertEmail && !s.MailReady {
			return 400, errors.New("alert email: email is not set up on this server; set TAGPROOF_SMTP_HOST, or use a webhook")
		}
	}
	zone, delay := p.Timezone, p.DeployDelay
	if in.Timezone != nil {
		zone = strings.TrimSpace(*in.Timezone)
	}
	if in.DeployDelay != nil {
		if delay = *in.DeployDelay; delay < 0 || delay > maxDeployDelay {
			return 400, fmt.Errorf("deploy delay: 0 to %d minutes", maxDeployDelay)
		}
	}
	next, err := nextRun(strings.TrimSpace(in.Schedule), zone, time.Now())
	if err != nil {
		return 400, err
	}
	if err := s.Scanner.Validate(ctx, in.Journeys, in.Plan); err != nil {
		var cfg *scanner.ConfigError
		if errors.As(err, &cfg) {
			return 422, fmt.Errorf("invalid plan or journeys: %s", cfg.Msg)
		}
		return 500, err
	}
	p.Name, p.BaseURL, p.Devices = in.Name, in.BaseURL, in.Devices
	p.Journeys, p.Plan = strings.ReplaceAll(in.Journeys, "\r\n", "\n"), strings.ReplaceAll(in.Plan, "\r\n", "\n") // forms send CRLF
	p.Schedule, p.NextRunAt, p.WebhookURL = strings.TrimSpace(in.Schedule), next, in.WebhookURL
	p.AlertEmail, p.Timezone, p.DeployDelay = email, zone, delay
	if in.WatchChanges != nil {
		p.WatchChanges = *in.WatchChanges
	}
	if in.ServerEvents != nil {
		switch {
		case *in.ServerEvents && p.IngestToken == "":
			p.IngestToken = store.NewToken()
		case !*in.ServerEvents:
			p.IngestToken = ""
		}
	}
	return 0, nil
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 2<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("invalid JSON body: %w", err)
	}
	return nil
}

func isUniqueErr(err error) bool { return err != nil && strings.Contains(err.Error(), "UNIQUE") }

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	ps, err := s.Store.ListProjects(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]projectView, 0, len(ps))
	for _, p := range ps {
		out = append(out, s.view(r.Context(), p, false))
	}
	writeJSON(w, 200, out)
}

func (s *Server) createProject(w http.ResponseWriter, r *http.Request) {
	var in projectInput
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	var p store.Project
	if code, err := s.apply(r.Context(), in, &p); err != nil {
		writeErr(w, code, err.Error())
		return
	}
	if err := s.Store.CreateProject(r.Context(), &p); err != nil {
		if isUniqueErr(err) {
			writeErr(w, 409, "a project with this name already exists")
			return
		}
		s.fail(w, err)
		return
	}
	writeJSON(w, 201, s.view(r.Context(), p, true))
}

func (s *Server) getProject(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "not found")
		return
	}
	p, err := s.Store.GetProject(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, s.view(r.Context(), *p, true))
}

func (s *Server) updateProject(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "not found")
		return
	}
	p, err := s.Store.GetProject(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	var in projectInput
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	was := *p
	if code, err := s.apply(r.Context(), in, p); err != nil {
		writeErr(w, code, err.Error())
		return
	}
	if err := s.saveProject(r.Context(), &was, p); err != nil {
		if isUniqueErr(err) {
			writeErr(w, 409, "a project with this name already exists")
			return
		}
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, s.view(r.Context(), *p, true))
}

// dropProject deletes a project and its files: reports, pictures, uploaded orders. left says that some files are still in
// use, by a scan that runs for example; they go with the next hourly clean-up.
func (s *Server) dropProject(ctx context.Context, id int64, audits bool) (left bool, err error) {
	if err := s.Store.DeleteProject(ctx, id, audits); err != nil {
		return false, err
	}
	if _, err := tidy.Files(ctx, s.Store, s.DataDir); err != nil {
		s.Log.Warn("files of a deleted project are still there", "project", id, "err", err)
		return true, nil
	}
	return false, nil
}

func (s *Server) deleteProject(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "not found")
		return
	}
	left, err := s.dropProject(r.Context(), id, r.URL.Query().Get("audits") == "1")
	if err != nil {
		s.fail(w, err)
		return
	}
	if left {
		writeJSON(w, http.StatusAccepted, map[string]string{"message": "deleted; some of its files were in use and are removed within the hour"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- scans ----

func (s *Server) enqueue(w http.ResponseWriter, r *http.Request, projectID int64, trigger, ref string, order bool, key string) {
	if _, err := s.Store.GetProject(r.Context(), projectID); err != nil {
		s.fail(w, err)
		return
	}
	var sc *store.Scan
	var created bool
	var err error
	if order {
		sc, created, err = s.Store.EnqueueOrder(r.Context(), projectID, trigger, ref, key)
	} else {
		sc, created, err = s.Store.Enqueue(r.Context(), projectID, trigger, ref)
	}
	if errors.Is(err, store.ErrOrderKey) {
		writeErr(w, 400, `"allow_orders" needs an "Idempotency-Key" header with a new value for each order you allow (8 to 200 characters). Send the same value when you repeat a request`)
		return
	}
	if errors.Is(err, store.ErrOrderUsed) {
		writeErr(w, 409, err.Error())
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"scan": sc, "already_queued": !created})
}

func (s *Server) startScan(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "not found")
		return
	}
	// With a ref ({"ref": "GTM version 42"}) this is a scan after a change, like the deploy hook.
	ref, order := scanRequest(r)
	if ref != "" {
		s.enqueue(w, r, id, "deploy", ref, order, r.Header.Get("Idempotency-Key"))
		return
	}
	s.enqueue(w, r, id, "api", "", order, r.Header.Get("Idempotency-Key"))
}

func (s *Server) deployHook(w http.ResponseWriter, r *http.Request) {
	p, err := s.Store.ProjectByToken(r.Context(), r.PathValue("token"))
	if err != nil {
		writeErr(w, 404, "not found")
		return
	}
	// Whoever has the deploy address can start a scan, but not an order.
	ref, _ := scanRequest(r)
	sc, created, err := s.Store.Deployed(r.Context(), p, ref)
	if err != nil {
		s.fail(w, err)
		return
	}
	if sc == nil { // no error: a deploy must not fail because somebody paused the checks
		writeJSON(w, 200, map[string]any{"scan": nil, "paused": true, "message": "Automatic checks of this project are paused. No scan was started."})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"scan": sc, "already_queued": !created})
}

// scanRequest reads the optional body {"ref": "<commit or release>", "allow_orders": true}. Anything else is ignored.
func scanRequest(r *http.Request) (ref string, order bool) {
	var body struct {
		Ref         string `json:"ref"`
		AllowOrders bool   `json:"allow_orders"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body)
	return store.ClipRef(strings.Join(strings.Fields(body.Ref), " ")), body.AllowOrders
}

// ingestURL is where the project's backend sends its server-side calls ("" when turned off).
func (s *Server) ingestURL(p *store.Project) string {
	if p.IngestToken == "" {
		return ""
	}
	return s.PublicURL + "/ingest/" + p.IngestToken
}

// ingestCall receives one Conversions API / Measurement Protocol / Events API call from a site backend.
func (s *Server) ingestCall(w http.ResponseWriter, r *http.Request) {
	if s.Ingest == nil {
		writeErr(w, 404, "not found")
		return
	}
	p, err := s.Store.ProjectByIngestToken(r.Context(), r.PathValue("token"))
	if err != nil {
		writeErr(w, 404, "not found")
		return
	}
	req, err := s.Ingest.ReadRequest(r, r.PathValue("rest"))
	if err != nil {
		writeErr(w, 413, err.Error())
		return
	}
	s.Ingest.Record(p.ID, req)
	path, _, _ := strings.Cut(req.URL, "?")
	ingest.Reply(w, path, req.Body)
}

// ingestPing lets someone check the URL with curl before configuring the backend.
func (s *Server) ingestPing(w http.ResponseWriter, r *http.Request) {
	if s.Ingest == nil {
		writeErr(w, 404, "not found")
		return
	}
	p, err := s.Store.ProjectByIngestToken(r.Context(), r.PathValue("token"))
	if err != nil {
		writeErr(w, 404, "not found")
		return
	}
	writeJSON(w, 200, map[string]string{"tagproof": "ingest", "project": p.Name,
		"use": "set this URL as the base URL of the Graph API (/v19.0/<pixel>/events), Measurement Protocol (/mp/collect) or TikTok Events API (/open_api/v1.3/event/track/)"})
}

func (s *Server) listScans(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "not found")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	scans, err := s.Store.ListScans(r.Context(), id, limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	if scans == nil {
		scans = []store.Scan{}
	}
	writeJSON(w, 200, scans)
}

type scanDetail struct {
	Scan     *store.Scan    `json:"scan"`
	Findings []diff.Finding `json:"findings"`
	// Compared against: the previous completed scan, or ?against=<id>.
	ComparedTo *int64       `json:"compared_to"`
	Diff       *diff.Result `json:"diff,omitempty"`
	Files      []string     `json:"files,omitempty"`
}

var reportFiles = []string{"report.html", "report.json", "report.md", "junit.xml", "scan.log"}
var reScreenshot = regexp.MustCompile(`^screenshots/[a-z0-9-]+\.(png|jpg)$`)

func (s *Server) scanDetail(ctx context.Context, id int64, against int64) (*scanDetail, error) {
	sc, err := s.Store.GetScan(ctx, id)
	if err != nil {
		return nil, err
	}
	d := &scanDetail{Scan: sc, Findings: []diff.Finding{}}
	if sc.ReportDir != "" {
		for _, f := range reportFiles {
			if _, err := os.Stat(sc.ReportDir + string(os.PathSeparator) + f); err == nil {
				d.Files = append(d.Files, f)
			}
		}
	}
	if !sc.Done() {
		return d, nil
	}
	if d.Findings, err = s.Store.Findings(ctx, id); err != nil {
		return nil, err
	}
	if d.Findings == nil {
		d.Findings = []diff.Finding{}
	}
	if rep, err := report.Load(filepath.Join(sc.ReportDir, "report.json")); err == nil {
		where := map[string]*diff.Where{}
		for _, i := range rep.Issues {
			where[i.Key()] = i.Where
		}
		for i := range d.Findings {
			d.Findings[i].Where = where[d.Findings[i].Fingerprint]
		}
	}
	var base *store.Scan
	if against > 0 {
		if base, err = s.Store.GetScan(ctx, against); err != nil {
			return nil, err
		}
		if base.ProjectID != sc.ProjectID || !base.Done() {
			return nil, store.ErrNotFound
		}
	} else if base, err = s.Store.PreviousCompleted(ctx, sc.ProjectID, id); errors.Is(err, store.ErrNotFound) {
		return d, nil
	} else if err != nil {
		return nil, err
	}
	prev, err := s.Store.Findings(ctx, base.ID)
	if err != nil {
		return nil, err
	}
	p, err := s.Store.GetProject(ctx, sc.ProjectID)
	if err != nil {
		return nil, err
	}
	res := diff.Compare(prev, d.Findings, store.SettingsNote(p, base, sc))
	d.ComparedTo, d.Diff = &base.ID, &res
	return d, nil
}

func (s *Server) getScan(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "not found")
		return
	}
	against, _ := strconv.ParseInt(r.URL.Query().Get("against"), 10, 64)
	d, err := s.scanDetail(r.Context(), id, against)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, d)
}

func (s *Server) trend(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "not found")
		return
	}
	if _, err := s.Store.GetProject(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	scans, err := s.Store.ListScans(r.Context(), id, limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	vols, err := s.Store.EventVolumes(r.Context(), id, limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	type point struct {
		ScanID     int64      `json:"scan_id"`
		Status     string     `json:"status"`
		FinishedAt *time.Time `json:"finished_at"`
		Errors     int        `json:"errors"`
		Warnings   int        `json:"warnings"`
		Hits       int        `json:"hits"`
	}
	pts := []point{}
	for i := len(scans) - 1; i >= 0; i-- {
		sc := scans[i]
		if sc.Done() {
			pts = append(pts, point{sc.ID, sc.Status, sc.FinishedAt, sc.Errors, sc.Warnings, sc.Hits})
		}
	}
	if vols == nil {
		vols = []store.EventVolume{}
	}
	writeJSON(w, 200, map[string]any{"scans": pts, "event_volumes": vols})
}

// reportFile serves the files the CLI wrote for a scan (report.html, screenshots, ...).
func (s *Server) reportFile(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	sc, err := s.Store.GetScan(r.Context(), id)
	if err != nil || sc.ReportDir == "" {
		http.NotFound(w, r)
		return
	}
	name := r.PathValue("file")
	// Only what the scan wrote for reading: the journeys next to it contain what they type into forms.
	if !slices.Contains(reportFiles, name) && !reScreenshot.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	// os.DirFS + ServeFileFS reject "..", absolute paths and backslashes, so this stays inside the scan folder.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src 'self' data:; script-src 'unsafe-inline'")
	http.ServeFileFS(w, r, os.DirFS(sc.ReportDir), name)
}
