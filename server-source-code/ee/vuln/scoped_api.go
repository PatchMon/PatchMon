package vuln

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// mountScoped adds the routes for scoped API credentials.
func (a *api) mountScoped(r server.APIRoutes) {
	const res = "vulnerability"
	get := func(pattern string, limit apiscope.Limit, h http.HandlerFunc, cost ...middleware.Cost) {
		r.Handle(http.MethodGet, pattern, res, "get", limit, h, cost...)
	}
	get("/vulnerabilities/summary", apiscope.LimitFilter, a.scopedSummary, middleware.CostHeavy)
	get("/vulnerabilities/cves", apiscope.LimitFilter, a.scopedCVEs, middleware.CostHeavy)
	get("/vulnerabilities/cves/{cveId}", apiscope.LimitFilter, a.scopedCVE)
	get("/vulnerabilities/cves/{cveId}/hosts", apiscope.LimitFilter, a.scopedCVEHosts)
	get("/vulnerabilities/packages", apiscope.LimitFilter, a.scopedPackages, middleware.CostHeavy)
	get("/vulnerabilities/hosts", apiscope.LimitFilter, a.scopedHosts)
	get("/vulnerabilities/findings", apiscope.LimitFilter, a.scopedFindings)
	get("/vulnerabilities/scans", apiscope.LimitFilter, a.scopedScans)
	get("/hosts/{hostId}/vulnerabilities", apiscope.LimitHost, a.scopedHostVulnerabilities)
	r.Handle(http.MethodPost, "/hosts/{hostId}/vulnerabilities/scan", res, "scan", apiscope.LimitHost, a.scopedScan)
}

func (a *api) answer() handler.APIAnswer { return handler.APIAnswer{DB: a.d.DB} }

func (a *api) scopedSummary(w http.ResponseWriter, r *http.Request) {
	marks, err := markHosts(r.Context(), a.q(r))
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load scans")
		return
	}
	a.answer().One(w, r, "", scopedSummary(r.Context(), marks), nil)
}

func (a *api) scopedCVEs(w http.ResponseWriter, r *http.Request) {
	a.answer().List(w, r, "cves", scopedCVEs(r.Context(), r.URL.Query()))
}

func (a *api) scopedCVE(w http.ResponseWriter, r *http.Request) {
	a.answer().One(w, r, "CVE not found", scopedCVE(r.Context(), cveParam(r)), nil)
}

func cveParam(r *http.Request) string { return strings.ToUpper(chi.URLParam(r, "cveId")) }

func (a *api) scopedCVEHosts(w http.ResponseWriter, r *http.Request) {
	id := cveParam(r)
	if !a.answer().Missing(w, r, "CVE not found", scopedCVEExists(r.Context(), id)) {
		a.answer().List(w, r, "hosts", scopedCVEHosts(r.Context(), r.URL.Query(), id))
	}
}

func (a *api) scopedHostVulnerabilities(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "hostId")
	if !a.answer().Missing(w, r, "Host not found", store.APIHostExists(r.Context(), id)) {
		a.answer().List(w, r, "vulnerabilities", scopedHostVulnerabilities(r.Context(), r.URL.Query(), id))
	}
}

func (a *api) scopedPackages(w http.ResponseWriter, r *http.Request) {
	marks, err := markHosts(r.Context(), a.q(r))
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load scans")
		return
	}
	a.answer().List(w, r, "packages", scopedPackages(r.Context(), r.URL.Query(), marks))
}

func (a *api) scopedHosts(w http.ResponseWriter, r *http.Request) {
	marks, err := markHosts(r.Context(), a.q(r))
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load scans")
		return
	}
	a.answer().List(w, r, "hosts", scopedHosts(r.Context(), r.URL.Query(), marks))
}

func (a *api) scopedFindings(w http.ResponseWriter, r *http.Request) {
	a.answer().List(w, r, "findings", scopedFindings(r.Context(), r.URL.Query()))
}

func (a *api) scopedScans(w http.ResponseWriter, r *http.Request) {
	a.answer().List(w, r, "scans", scopedScans(r.Context(), r.URL.Query()))
}

var scopedSkipText = map[string]string{
	"offline":               "The host's agent is not connected",
	"agent_update_required": "The host's agent is too old for a CVE scan",
	"unsupported_os":        "CVE scans do not support this operating system",
	"policy_off":            "CVE scanning is turned off in this host's policy",
	"policy_error":          "The host's policy could not be checked",
	skipHostLimit:           "The licence's limit of hosts with CVE scanning is reached",
	skipDailyLimit:          "The host has had all of today's CVE scans",
}

// scopedScan handles POST /api/v1/api/hosts/{hostId}/vulnerabilities/scan.
func (a *api) scopedScan(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "hostId")
	got, ok := handler.CallWeb(w, r, a.triggerScan, handler.WebCall{Body: map[string]any{"host_ids": []string{id}}})
	if !ok {
		return
	}
	var queued, skipped []struct {
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal(got["queued"], &queued)
	_ = json.Unmarshal(got["skipped"], &skipped)
	switch {
	case len(queued) > 0:
		handler.JSON(w, http.StatusAccepted, map[string]any{"host_id": id, "message": "CVE scan requested"})
	case len(skipped) > 0:
		reason := skipped[0].Reason
		apiscope.Note(r.Context(), "reason", reason)
		text := scopedSkipText[reason]
		if text == "" {
			text = "The CVE scan could not be started"
		}
		handler.JSON(w, http.StatusConflict, map[string]any{"error": text, "reason": reason})
	default:
		handler.Error(w, http.StatusNotFound, "Host not found")
	}
}
