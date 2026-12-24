package api

import (
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"

	"tagproof/server/internal/store"
)

var funcs = template.FuncMap{
	"when": func(t *time.Time) string {
		if t == nil {
			return "–"
		}
		return t.Local().Format("2006-01-02 15:04")
	},
	"dur": func(a, b *time.Time) string {
		if a == nil || b == nil {
			return ""
		}
		return b.Sub(*a).Round(time.Second).String()
	},
	"pct": func(v, max int) int {
		if max <= 0 {
			return 0
		}
		return v * 100 / max
	},
}

const layout = `{{define "top"}}<!doctype html><html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1"><title>{{.Title}} · TagProof</title>
<style>
:root{--bg:#f7f7f8;--card:#fff;--fg:#1d1d1f;--mute:#6b6b70;--line:#e4e4e7;--red:#c8102e;--amber:#a15c00;--green:#1a7f37;--blue:#0b57d0}
@media(prefers-color-scheme:dark){:root{--bg:#141416;--card:#1d1d20;--fg:#ececef;--mute:#9a9aa2;--line:#2e2e33;--red:#ff6b6b;--amber:#f0b34a;--green:#4cc36b;--blue:#8ab4f8}}
*{box-sizing:border-box}body{margin:0;font:14px/1.5 system-ui,-apple-system,Segoe UI,Roboto,sans-serif;background:var(--bg);color:var(--fg)}
header{padding:14px 24px;border-bottom:1px solid var(--line);background:var(--card);display:flex;gap:16px;align-items:center}
header a{color:var(--fg);text-decoration:none;font-weight:600}main{max-width:1100px;margin:0 auto;padding:24px}
a{color:var(--blue)}h1{font-size:20px;margin:0 0 4px}h2{font-size:15px;margin:28px 0 8px}.mute{color:var(--mute)}
table{width:100%;border-collapse:collapse;background:var(--card);border:1px solid var(--line);border-radius:8px;overflow:hidden}
th,td{text-align:left;padding:8px 12px;border-bottom:1px solid var(--line);vertical-align:top}th{font-weight:600;color:var(--mute);font-size:12px;text-transform:uppercase;letter-spacing:.03em}
tr:last-child td{border-bottom:0}.num{text-align:right;font-variant-numeric:tabular-nums}
.badge{display:inline-block;padding:1px 8px;border-radius:99px;font-size:12px;font-weight:600;border:1px solid currentColor}
.passed{color:var(--green)}.failed,.error{color:var(--red)}.queued,.running{color:var(--mute)}.warning{color:var(--amber)}
.cards{display:flex;gap:12px;flex-wrap:wrap;margin:16px 0}.card{background:var(--card);border:1px solid var(--line);border-radius:8px;padding:12px 16px;min-width:130px}
.card b{display:block;font-size:22px}button{font:inherit;padding:6px 14px;border-radius:6px;border:1px solid var(--line);background:var(--card);color:var(--fg);cursor:pointer}
.bar{display:inline-block;height:8px;background:var(--red);border-radius:2px;vertical-align:middle}
pre{background:var(--card);border:1px solid var(--line);border-radius:8px;padding:12px;overflow:auto;white-space:pre-wrap}
.empty{padding:24px;text-align:center;color:var(--mute);background:var(--card);border:1px dashed var(--line);border-radius:8px}
code{font-size:12px}
</style></head><body><header><a href="/">TagProof</a><span class="mute">tracking monitor</span></header><main>{{end}}
{{define "bottom"}}</main></body></html>{{end}}
{{define "status"}}<span class="badge {{.}}">{{.}}</span>{{end}}`

var pages = template.Must(template.New("").Funcs(funcs).Parse(layout + `
{{define "projects"}}{{template "top" .}}
<h1>Projects</h1><p class="mute">Each project runs its journeys on a schedule or on deploy, and alerts when new tracking errors appear.</p>
{{if .Projects}}<table><tr><th>Project</th><th>Schedule</th><th>Last scan</th><th class="num">Errors</th><th class="num">Warnings</th><th>Finished</th></tr>
{{range .Projects}}<tr><td><a href="/projects/{{.ID}}">{{.Name}}</a></td><td>{{if .Schedule}}<code>{{.Schedule}}</code>{{else}}<span class="mute">manual</span>{{end}}</td>
{{with .LatestScan}}<td><a href="/scans/{{.ID}}">#{{.ID}}</a> {{template "status" .Status}}</td><td class="num">{{.Errors}}</td><td class="num">{{.Warnings}}</td><td>{{when .FinishedAt}}</td>
{{else}}<td colspan="4" class="mute">no scans yet</td>{{end}}</tr>{{end}}</table>
{{else}}<div class="empty">No projects yet. Create one with <code>POST /api/projects</code> (see the README).</div>{{end}}
{{template "bottom"}}{{end}}

{{define "project"}}{{template "top" .}}
<h1>{{.Project.Name}}</h1>
<p class="mute">{{if .Project.BaseURL}}{{.Project.BaseURL}} · {{end}}{{if .Project.Schedule}}schedule <code>{{.Project.Schedule}}</code>, next run {{when .Project.NextRunAt}}{{else}}no schedule{{end}}{{if .Project.WebhookURL}} · alerts on{{end}}</p>
<form method="post" action="/projects/{{.Project.ID}}/scan"><button type="submit">Run scan now</button></form>
<h2>Scan history</h2>
{{if .Scans}}<table><tr><th>Scan</th><th>Status</th><th>Trigger</th><th class="num">Errors</th><th></th><th class="num">Warnings</th><th class="num">Hits</th><th>Finished</th><th>Took</th></tr>
{{range .Scans}}<tr><td><a href="/scans/{{.ID}}">#{{.ID}}</a></td><td>{{template "status" .Status}}</td><td>{{.Trigger}}{{if .TriggerRef}} <code>{{.TriggerRef}}</code>{{end}}</td>
<td class="num">{{.Errors}}</td><td style="width:120px"><span class="bar" style="width:{{pct .Errors $.MaxErrors}}%"></span></td><td class="num">{{.Warnings}}</td><td class="num">{{.Hits}}</td><td>{{when .FinishedAt}}</td><td class="mute">{{dur .StartedAt .FinishedAt}}</td></tr>{{end}}</table>
{{else}}<div class="empty">No scans yet.</div>{{end}}
{{template "bottom"}}{{end}}

{{define "findings"}}{{if .}}<table><tr><th></th><th>Rule</th><th>Finding</th><th>Where</th></tr>
{{range .}}<tr><td><span class="badge {{.Severity}}">{{.Severity}}</span></td><td><code>{{.Rule}}</code></td><td>{{.Message}}</td><td class="mute">{{.Journey}} · {{.Device}}</td></tr>{{end}}</table>
{{else}}<div class="empty">None.</div>{{end}}{{end}}

{{define "scan"}}{{template "top" .}}
<p><a href="/projects/{{.Project.ID}}">← {{.Project.Name}}</a></p>
<h1>Scan #{{.D.Scan.ID}} {{template "status" .D.Scan.Status}}</h1>
<p class="mute">{{.D.Scan.Trigger}}{{if .D.Scan.TriggerRef}} <code>{{.D.Scan.TriggerRef}}</code>{{end}} · queued {{when .Queued}} · finished {{when .D.Scan.FinishedAt}}</p>
{{if .D.Scan.Message}}<pre>{{.D.Scan.Message}}</pre>{{end}}
{{if .D.Scan.Done}}<div class="cards">
<div class="card"><b class="{{if .D.Scan.Errors}}failed{{else}}passed{{end}}">{{.D.Scan.Errors}}</b>errors</div>
<div class="card"><b class="warning">{{.D.Scan.Warnings}}</b>warnings</div>
<div class="card"><b>{{.D.Scan.Hits}}</b>hits in {{.D.Scan.Runs}} runs</div>
{{with .D.Diff}}<div class="card"><b class="failed">{{len .New}}</b>new since #{{$.ComparedTo}}</div><div class="card"><b class="passed">{{len .Resolved}}</b>fixed since #{{$.ComparedTo}}</div>{{end}}
</div>{{end}}
{{if .D.Files}}<p>Files: {{range .D.Files}}<a href="/scans/{{$.D.Scan.ID}}/files/{{.}}">{{.}}</a> {{end}}</p>{{end}}
{{with .D.Diff}}
<h2>New since scan #{{$.ComparedTo}}</h2>{{template "findings" .New}}
<h2>Fixed since scan #{{$.ComparedTo}}</h2>{{template "findings" .Resolved}}
<h2>Still open</h2>{{template "findings" .Persisting}}
{{else}}{{if .D.Scan.Done}}<h2>Findings</h2>{{template "findings" .D.Findings}}{{end}}{{end}}
{{template "bottom"}}{{end}}
`))

func (s *Server) render(w http.ResponseWriter, name string, data map[string]any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'")
	if err := pages.ExecuteTemplate(w, name, data); err != nil {
		s.Log.Error("render", "page", name, "err", err)
	}
}

func (s *Server) uiProjects(w http.ResponseWriter, r *http.Request) {
	ps, err := s.Store.ListProjects(r.Context())
	if err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	views := make([]projectView, 0, len(ps))
	for _, p := range ps {
		views = append(views, s.view(r.Context(), p, false))
	}
	s.render(w, "projects", map[string]any{"Title": "Projects", "Projects": views})
}

func (s *Server) uiProject(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	p, err := s.Store.GetProject(r.Context(), id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	scans, err := s.Store.ListScans(r.Context(), id, 100)
	if err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	maxErr := 0
	for _, sc := range scans {
		maxErr = max(maxErr, sc.Errors)
	}
	s.render(w, "project", map[string]any{"Title": p.Name, "Project": p, "Scans": scans, "MaxErrors": maxErr})
}

// sameOrigin blocks cross-site form posts (CSRF) to the UI's only state-changing endpoint.
func sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" {
		return site == "same-origin" || site == "none"
	}
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		return err == nil && strings.EqualFold(u.Host, r.Host)
	}
	return true // non-browser client
}

func (s *Server) uiStartScan(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if _, err := s.Store.GetProject(r.Context(), id); err != nil {
		http.NotFound(w, r)
		return
	}
	if _, _, err := s.Store.Enqueue(r.Context(), id, "manual", ""); err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	http.Redirect(w, r, r.URL.Path[:len(r.URL.Path)-len("/scan")], http.StatusSeeOther)
}

func (s *Server) uiScan(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	d, err := s.scanDetail(r.Context(), id, 0)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	} else if err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	p, err := s.Store.GetProject(r.Context(), d.Scan.ProjectID)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var cmp int64
	if d.ComparedTo != nil {
		cmp = *d.ComparedTo
	}
	q := d.Scan.QueuedAt
	s.render(w, "scan", map[string]any{"Title": "Scan #" + r.PathValue("id"), "Project": p, "D": d, "ComparedTo": cmp, "Queued": &q})
}
