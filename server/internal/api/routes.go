package api

import (
	"net/http"

	"tagproof/server/internal/store"
)

// route is an address behind the sign-in, and the role somebody needs in the workspace it is about.
type route struct {
	need    store.Role
	pattern string
	h       http.HandlerFunc
	did     string // for the history of the workspace; empty: not worth a line
}

const (
	viewer   = store.Viewer
	analyst  = store.Analyst
	owner    = store.Owner
	operator = store.Operator
)

func (s *Server) apiRoutes() []route {
	return []route{
		{operator, "GET /api/health", s.apiHealth, ""},
		{operator, "GET /api/workspaces", s.apiWorkspaces, ""},
		{operator, "POST /api/workspaces", s.apiCreateWorkspace, ""},
		{viewer, "GET /api/projects", s.listProjects, ""},
		{analyst, "POST /api/projects", s.createProject, "created a project"},
		{viewer, "GET /api/projects/{id}", s.getProject, ""},
		{analyst, "PUT /api/projects/{id}", s.updateProject, "changed the settings"},
		{owner, "DELETE /api/projects/{id}", s.deleteProject, "deleted a project"},
		{analyst, "POST /api/projects/{id}/scans", s.startScan, "started a scan"},
		{viewer, "GET /api/projects/{id}/scans", s.listScans, ""},
		{viewer, "GET /api/projects/{id}/trend", s.trend, ""},
		{viewer, "GET /api/scans/{id}", s.getScan, ""},
		{viewer, "GET /api/projects/{id}/incidents", s.apiIncidents, ""},
		{viewer, "GET /api/incidents", s.apiAllIncidents, ""},
		{analyst, "PUT /api/projects/{id}/incidents/{problem}/assignee", s.apiWork(s.jsonAssign), "changed who looks after a problem"},
		{analyst, "POST /api/projects/{id}/incidents/{problem}/notes", s.apiWork(s.jsonNote), "wrote a private note"},
		{analyst, "DELETE /api/projects/{id}/incidents/{problem}/notes/{note}", s.apiWork(s.pathDropNote), "deleted a private note"},
		{analyst, "POST /api/projects/{id}/alerts/test", s.apiTestAlert, ""},
		{analyst, "GET /api/projects/{id}/messages", s.apiMessages, ""},
		{analyst, "POST /api/projects/{id}/messages/{message}/resend", s.apiResend, ""},
		{analyst, "POST /api/scans/{id}/cancel", s.apiCancelScan, "stopped a scan"},
		{analyst, "POST /api/projects/{id}/pause", s.apiPause(true), "paused the automatic checks"},
		{analyst, "POST /api/projects/{id}/resume", s.apiPause(false), "resumed the automatic checks"},
		{analyst, "GET /api/projects/{id}/recon", s.apiRecon, ""},
		{analyst, "PUT /api/projects/{id}/recon", s.apiSaveRecon, "changed the sources of real orders"},
		{analyst, "PUT /api/projects/{id}/recon/files/{slot}", s.apiUploadRecon, "uploaded real orders or purchases"},
		{analyst, "POST /api/projects/{id}/recon/runs", s.apiStartRecon, "compared real orders"},
		{viewer, "GET /api/projects/{id}/recon/runs", s.apiListRecon, ""},
		{viewer, "GET /api/recon-runs/{id}", s.apiReconRun, ""},
		{viewer, "GET /api/audits", s.apiListAudits, ""},
		{analyst, "POST /api/audits", s.apiStartAudit, "started an audit"},
		{viewer, "GET /api/audits/{id}", s.apiGetAudit, ""},
		{owner, "DELETE /api/audits/{id}", s.apiDeleteAudit, "deleted an audit"},
		{analyst, "PUT /api/audits/{id}/share", s.apiShareAudit, "changed the share link"},
		{analyst, "PUT /api/audits/{id}/approval", s.apiApproveAudit, "approved the report"},
		{analyst, "PUT /api/audits/{id}/assignee", s.apiWork(s.jsonAssign), "changed who looks after the audit"},
		{analyst, "POST /api/audits/{id}/notes", s.apiWork(s.jsonNote), "wrote a private note"},
		{analyst, "DELETE /api/audits/{id}/notes/{note}", s.apiWork(s.pathDropNote), "deleted a private note"},
		{analyst, "POST /api/audits/{id}/monitor", s.apiMonitorAudit, "turned on daily checks"},
		{analyst, "POST /api/audits/{id}/recheck", s.apiRecheckAudit, "audited the site again"},
		{viewer, "GET /api/audits/{id}/files/{file}", s.auditFile, ""},
		{analyst, "GET /api/projects/{id}/preset", s.apiPreset, ""},
		{analyst, "GET /api/projects/{id}/plan-upgrade", s.apiUpgrade, ""},
		{analyst, "POST /api/projects/{id}/plan-upgrade", s.apiStartUpgrade, ""},
		{analyst, "DELETE /api/projects/{id}/plan-upgrade", s.apiDropUpgrade, ""},
		{analyst, "POST /api/projects/{id}/plan-upgrade/apply", s.apiApplyUpgrade, "added new checks"},
		{viewer, "GET /api/projects/{id}/baseline", s.apiBaseline, ""},
		{analyst, "POST /api/projects/{id}/baseline/approve", s.apiApproveBaseline, "approved what is checked"},
		{viewer, "GET /api/projects/{id}/plan-versions", s.apiPlanVersions, ""},
		{analyst, "POST /api/projects/{id}/plan-versions/{version}/restore", s.apiRestorePlan, "went back to an earlier version of what is checked"},
	}
}

func (s *Server) uiRoutes() []route {
	return []route{
		{viewer, "GET /{$}", s.uiProjects, ""},
		{viewer, "GET /about", s.uiAbout, ""},
		{operator, "GET /server", s.uiHealth, ""},
		{operator, "GET /server/workspaces", s.uiWorkspaces, ""},
		{operator, "POST /server/workspaces", s.uiCreateWorkspace, ""},
		{operator, "POST /server/workspaces/save", s.uiSaveWorkspace, ""},
		{operator, "POST /server/workspaces/delete", s.uiDeleteWorkspace, ""},
		{operator, "POST /server/workspaces/reset", s.uiResetLink, ""},
		{viewer, "POST /workspace", s.uiSwitch, ""},
		{viewer, "GET /account", s.uiAccount, ""},
		{viewer, "POST /account", s.uiSaveAccount, ""},
		{viewer, "POST /account/password", s.uiSavePassword, ""},
		{viewer, "POST /account/sessions", s.uiEndSessions, ""},
		{viewer, "POST /account/delete", s.uiDeleteAccount, ""},
		{owner, "GET /team", s.uiTeam, ""},
		{owner, "POST /team/name", s.uiRenameWorkspace, "renamed the workspace"},
		{owner, "POST /team/invite", s.uiInvite, ""},
		{owner, "POST /team/invite/drop", s.uiDropInvite, "withdrew an invitation"},
		{owner, "POST /team/role", s.uiSetRole, "changed a member"},
		{owner, "POST /team/tokens", s.uiNewToken, ""},
		{owner, "POST /team/tokens/drop", s.uiDropToken, "deleted an API token"},
		{analyst, "GET /start", s.uiStart, ""},
		{viewer, "GET /audits", s.uiAudits, ""},
		{analyst, "POST /audits", s.uiStartAudit, "started an audit"},
		{owner, "POST /audits/branding", s.uiSaveBranding, "changed the name or logo on reports"},
		{viewer, "GET /audits/{id}", s.uiAudit, ""},
		{viewer, "GET /audits/{id}/ready", s.uiSignupReady, ""},
		{viewer, "GET /audits/{id}/files/{file}", s.auditFile, ""},
		{analyst, "POST /audits/{id}/share", s.uiShareAudit, "changed the share link"},
		{analyst, "POST /audits/{id}/approve", s.uiApproveAudit, "approved the report"},
		{analyst, "POST /audits/{id}/assign", s.uiWork("task", s.formAssign), "changed who looks after the audit"},
		{analyst, "POST /audits/{id}/notes", s.uiWork("note", s.formNote), "wrote a private note"},
		{analyst, "POST /audits/{id}/notes/drop", s.uiWork("note-off", s.formDropNote), "deleted a private note"},
		{analyst, "POST /audits/{id}/monitor", s.uiMonitorAudit, "turned on daily checks"},
		{analyst, "POST /audits/{id}/recheck", s.uiRecheckAudit, "audited the site again"},
		{analyst, "GET /audits/{id}/plan", s.uiPlanForm, ""},
		{analyst, "POST /audits/{id}/plan", s.uiPlanPost, "made a project from the requirements"},
		{analyst, "POST /audits/{id}/request/drop", s.uiDropRequest, "removed the request for daily checks"},
		{owner, "POST /audits/{id}/delete", s.uiDeleteAudit, "deleted an audit"},
		{viewer, "GET /brand/logo", s.uiBrandLogo, ""},
		{analyst, "GET /projects/like", s.uiLike, ""},
		{analyst, "GET /projects/new", s.uiNewProject, ""},
		{analyst, "POST /projects/new", s.uiCreateProject, "created a project"},
		{viewer, "GET /projects/{id}", s.uiProject, ""},
		{owner, "POST /projects/{id}/ownership", s.uiOwnership, "updated domain verification"},
		{analyst, "GET /projects/{id}/settings", s.uiSettings, ""},
		{analyst, "POST /projects/{id}/settings", s.uiSaveSettings, "changed the settings"},
		{owner, "POST /projects/{id}/delete", s.uiDeleteProject, "deleted a project"},
		{analyst, "POST /projects/{id}/scan", s.uiStartScan, "started a scan"},
		{analyst, "POST /projects/{id}/watch", s.uiWatch, "changed whether changes on the site start a scan"},
		{analyst, "GET /projects/{id}/upgrade", s.uiUpgrade, ""},
		{analyst, "POST /projects/{id}/upgrade", s.uiStartUpgrade, ""},
		{analyst, "POST /projects/{id}/upgrade/apply", s.uiApplyUpgrade, "added new checks"},
		{analyst, "POST /projects/{id}/upgrade/drop", s.uiDropUpgrade, ""},
		{viewer, "GET /projects/{id}/baseline", s.uiBaseline, ""},
		{analyst, "POST /projects/{id}/baseline/approve", s.uiApproveBaseline, "approved what is checked"},
		{viewer, "GET /projects/{id}/versions/{version}", s.uiPlanVersion, ""},
		{analyst, "POST /projects/{id}/versions/{version}/restore", s.uiRestorePlan, "went back to an earlier version of what is checked"},
		{analyst, "POST /projects/{id}/alerts", s.uiAddAlerts, "changed who is told"},
		{analyst, "POST /projects/{id}/alerts/remove", s.uiDropAlerts, "changed who is told"},
		{analyst, "POST /projects/{id}/alerts/test", s.uiTestAlert, ""},
		{analyst, "POST /projects/{id}/pause", s.uiPause, "paused the automatic checks"},
		{viewer, "GET /problems", s.uiAllProblems, ""},
		{viewer, "GET /projects/{id}/problems", s.uiProblems, ""},
		{analyst, "POST /projects/{id}/problems/{problem}/assign", s.uiWork("task", s.formAssign), "changed who looks after a problem"},
		{analyst, "POST /projects/{id}/problems/{problem}/notes", s.uiWork("note", s.formNote), "wrote a private note"},
		{analyst, "POST /projects/{id}/problems/{problem}/notes/drop", s.uiWork("note-off", s.formDropNote), "deleted a private note"},
		{analyst, "GET /projects/{id}/messages", s.uiMessages, ""},
		{analyst, "POST /projects/{id}/messages/{message}/resend", s.uiResend, ""},
		{viewer, "GET /scans/{id}", s.uiScan, ""},
		{analyst, "POST /scans/{id}/cancel", s.uiCancelScan, "stopped a scan"},
		{analyst, "POST /scans/{id}/now", s.uiStartNow, ""},
		{viewer, "GET /scans/{id}/files/{file...}", s.reportFile, ""},
		{viewer, "GET /projects/{id}/recon", s.uiRecon, ""},
		{analyst, "POST /projects/{id}/recon", s.uiSaveRecon, "changed the sources of real orders"},
		{analyst, "POST /projects/{id}/recon/trace", s.uiTrace, ""},
		{analyst, "POST /projects/{id}/recon/run", s.uiStartRecon, "compared real orders"},
		{analyst, "GET /projects/{id}/recon/import", s.uiImportCompare, ""},
		{analyst, "GET /projects/{id}/recon/import-tool", s.uiImportTool, ""},
		{analyst, "GET /projects/{id}/recon/import/{slot}", s.uiImport, ""},
		{analyst, "POST /projects/{id}/recon/import/{slot}", s.uiImportFile, ""},
		{analyst, "POST /projects/{id}/recon/import/{slot}/save", s.uiImportSave, "imported real orders or purchases"},
		{analyst, "POST /projects/{id}/recon/import/{slot}/discard", s.uiImportDiscard, ""},
		// Whoever connects a shop hands over a key of its owner.
		{owner, "GET /projects/{id}/recon/connect/{slot}", s.uiConnect, ""},
		{owner, "POST /projects/{id}/recon/connect/{slot}", s.uiConnectCheck, ""},
		{owner, "POST /projects/{id}/recon/connect/{slot}/google", s.uiGoogleStart, ""},
		{owner, "POST /projects/{id}/recon/connect/{slot}/property", s.uiGoogleChoose, ""},
		{owner, "POST /projects/{id}/recon/connect/{slot}/install", s.uiShopifyInstall, ""},
		{owner, "POST /projects/{id}/recon/connect/{slot}/confirm", s.uiConnectConfirm, "connected a shop or analytics account"},
		{owner, "POST /projects/{id}/recon/connect/{slot}/cancel", s.uiConnectCancel, ""},
		{analyst, "POST /projects/{id}/recon/connect/{slot}/load", s.uiConnectLoad, ""},
		{owner, "POST /projects/{id}/recon/connect/{slot}/disconnect", s.uiDisconnect, "disconnected a shop or analytics account"},
		// Google sends people back here. Whose project it is, and that they own it, the handler asks: the address does not say.
		{viewer, "GET " + googleBack, s.uiGoogleBack, ""},
		{owner, "GET /shopify/link", s.uiShopLink, ""},
		{owner, "POST /shopify/link", s.uiShopLinkPost, ""},
		{viewer, "GET /recon-runs/{id}", s.uiReconRun, ""},
		{viewer, "GET /recon-runs/{id}/files/{file}", s.reconFile, ""},
	}
}

// guarded puts the rows of a table behind the gate.
func (s *Server) guarded(rows []route, api bool) *http.ServeMux {
	mux := http.NewServeMux()
	for _, rt := range rows {
		mux.HandleFunc(rt.pattern, s.gate(rt, api))
	}
	return mux
}
