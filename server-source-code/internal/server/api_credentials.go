package server

import (
	"context"
	"net/http"

	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
)

// apiModuleReason says why a scope of a licence module cannot be given in the request's context.
func apiModuleReason(lic *license.Service) handler.ModuleReason {
	return func(ctx context.Context, module string, writes bool) string {
		mounted := false
		for _, m := range moduleRoutes {
			mounted = mounted || (m.API != nil && m.APIModule == module)
		}
		if !mounted {
			return "This server does not have this module"
		}
		if lic == nil {
			return ""
		}
		switch lic.Has(ctx, module) {
		case license.ModuleActive:
			return ""
		case license.ModuleReadOnly:
			if !writes {
				return ""
			}
			return "The licence for this module has run out, so it can only be read"
		}
		return "Your licence does not include this module"
	}
}

type apiHandlers struct {
	hosts       *handler.ApiHostsHandler
	reads       *handler.APIReadsHandler
	writes      *handler.APIWritesHandler
	policies    *handler.PoliciesHandler
	workingHost func(http.Handler) http.Handler
}

// mountAPIRoutes adds the routes of the scoped API that need no module.
func mountAPIRoutes(api *middleware.ApiRoutes, h apiHandlers) {
	const (
		host   = apiscope.LimitHost
		filter = apiscope.LimitFilter
		refuse = apiscope.LimitRefuse
		body   = apiscope.LimitBody
	)
	get := func(pattern, resource string, limit apiscope.Limit, f http.HandlerFunc, cost ...middleware.Cost) {
		api.Handle(http.MethodGet, pattern, resource, "get", limit, f, cost...)
	}
	behind := func(gate func(http.Handler) http.Handler, f http.HandlerFunc) http.HandlerFunc {
		return gate(f).ServeHTTP
	}

	get("/hosts", "host", filter, h.hosts.ListHosts)
	get("/hosts/{id}/stats", "host", host, h.hosts.GetHostStats)
	get("/hosts/{id}/info", "host", host, h.hosts.GetHostInfo)
	get("/hosts/{id}/network", "host", host, h.hosts.GetHostNetwork)
	get("/hosts/{id}/system", "host", host, h.hosts.GetHostSystem)
	get("/hosts/{id}/packages", "host", host, h.hosts.GetHostPackages)
	get("/hosts/{id}/package_reports", "host", host, h.hosts.GetHostPackageReports)
	get("/hosts/{id}/agent_queue", "host", host, h.hosts.GetHostAgentQueue)
	get("/hosts/{id}/notes", "host", host, h.hosts.GetHostNotes)
	get("/hosts/{id}/integrations", "host", host, h.hosts.GetHostIntegrations)
	api.Handle(http.MethodDelete, "/hosts/{id}", "host", "delete", host, h.hosts.DeleteHost, middleware.OwnCheck)
	api.Handle(http.MethodPost, "/hosts", "host", "create", filter, h.writes.CreateHost)
	api.Handle(http.MethodPatch, "/hosts/{id}", "host", "edit", host, h.writes.EditHost, middleware.OwnCheck)
	api.Handle(http.MethodPost, "/hosts/{hostId}/report", "host", "report", host, behind(h.workingHost, h.writes.RequestReport))
	api.Handle(http.MethodPost, "/hosts/{hostId}/agent_update", "host", "report", host, behind(h.workingHost, h.writes.UpdateAgent))

	get("/host_groups", "host_group", filter, h.reads.HostGroups)
	get("/host_groups/{groupId}", "host_group", filter, h.reads.HostGroup)
	get("/host_groups/{groupId}/hosts", "host_group", filter, h.reads.HostGroupHosts)
	api.Handle(http.MethodPost, "/host_groups", "host_group", "manage", refuse, h.writes.CreateHostGroup)
	api.Handle(http.MethodPatch, "/host_groups/{groupId}", "host_group", "manage", refuse, h.writes.EditHostGroup)
	api.Handle(http.MethodDelete, "/host_groups/{groupId}", "host_group", "manage", refuse, h.writes.DeleteHostGroup)

	get("/packages", "package", filter, h.reads.Packages, middleware.CostHeavyLimited)
	get("/packages/{packageId}", "package", filter, h.reads.Package)
	get("/packages/{packageId}/hosts", "package", filter, h.reads.PackageHosts)
	get("/repositories", "repository", filter, h.reads.Repositories)
	get("/repositories/{repositoryId}", "repository", filter, h.reads.Repository)
	get("/repositories/{repositoryId}/hosts", "repository", filter, h.reads.RepositoryHosts)

	get("/patching/runs", "patching", filter, h.reads.PatchRuns)
	get("/patching/runs/active", "patching", filter, h.reads.ActivePatchRuns)
	get("/patching/runs/{runId}", "patching", host, h.reads.PatchRun)
	get("/hosts/{hostId}/patching/preview", "patching", host, h.writes.PatchPreview)
	get("/hosts/{hostId}/patching/preflight", "patching", host, h.writes.PatchPreflight)
	get("/reboots", "reboot", filter, h.reads.Reboots)
	job := func(pattern, resource, action string, limit apiscope.Limit, f http.HandlerFunc) {
		api.Handle(http.MethodPost, pattern, resource, action, limit, api.Once(f))
	}
	job("/hosts/{hostId}/patching/dry_run", "patching", "dry_run", host, h.writes.StartDryRun)
	job("/hosts/{hostId}/patching/run", "patching", "run", host, h.writes.StartPatchRun)
	job("/patching/runs", "patching", "run", body, h.writes.StartPatchRuns)
	job("/patching/runs/{runId}/retry", "patching", "run", host, h.writes.RetryPatchRun)
	job("/patching/runs/{runId}/stop", "patching", "stop", host, h.writes.StopPatchRun)
	job("/hosts/{hostId}/reboot", "reboot", "run", host, behind(h.workingHost, h.writes.RebootHost))
	job("/reboots/{rebootId}/cancel", "reboot", "run", host, h.writes.CancelReboot)

	get("/compliance/summary", "compliance", filter, h.reads.ComplianceSummary, middleware.CostHeavy)
	get("/compliance/scans", "compliance", filter, h.reads.ComplianceScans)
	get("/compliance/scans/{scanId}", "compliance", host, h.reads.ComplianceScan)
	get("/compliance/scans/{scanId}/results", "compliance", host, h.reads.ComplianceResults)
	get("/compliance/rules", "compliance", filter, h.reads.ComplianceRules, middleware.CostHeavy)
	get("/compliance/rules/{ruleId}", "compliance", filter, h.reads.ComplianceRule, middleware.CostHeavy)
	get("/hosts/{hostId}/compliance/trends", "compliance", host, h.reads.ComplianceTrends)
	api.Handle(http.MethodPost, "/hosts/{hostId}/compliance/scan", "compliance", "scan", host, behind(h.workingHost, h.writes.StartComplianceScan))
	api.Handle(http.MethodPost, "/hosts/{hostId}/compliance/cancel", "compliance", "scan", host, h.writes.CancelComplianceScan)

	get("/alerts", "alert", filter, h.reads.Alerts, middleware.CostHeavy)
	get("/alerts/counts", "alert", filter, h.reads.AlertCounts)
	get("/alerts/{alertId}", "alert", host, h.reads.Alert)
	get("/alerts/{alertId}/history", "alert", host, h.reads.AlertHistory)
	api.Handle(http.MethodPost, "/alerts/{alertId}/action", "alert", "manage", host, h.writes.ActOnAlert)
	api.Handle(http.MethodPost, "/alerts/{alertId}/assign", "alert", "manage", host, h.writes.AssignAlert)
	api.Handle(http.MethodPost, "/alerts/{alertId}/unassign", "alert", "manage", host, h.writes.UnassignAlert)

	get("/docker/hosts", "docker", filter, h.reads.DockerHosts)
	get("/docker/containers", "docker", filter, h.reads.DockerContainers)
	get("/docker/containers/{containerId}", "docker", filter, h.reads.DockerContainer)
	get("/docker/images", "docker", filter, h.reads.DockerImages)
	get("/docker/images/{imageId}", "docker", filter, h.reads.DockerImage)
	get("/docker/networks", "docker", filter, h.reads.DockerNetworks)
	get("/docker/volumes", "docker", filter, h.reads.DockerVolumes)
	api.Handle(http.MethodPost, "/docker/image_checks", "docker", "check", refuse, behind(api.PerContext("docker-image-checks-run", 6), h.writes.CheckDockerImages))
	api.Handle(http.MethodPost, "/hosts/{hostId}/docker/image_check", "docker", "check", host, behind(api.PerContext("docker-image-check", 6), behind(h.workingHost, h.writes.CheckHostDockerImages)))

	get("/policies", "policy", filter, h.reads.Policies)
	get("/policies/{policyId}", "policy", filter, h.reads.Policy)
	get("/hosts/{hostId}/effective_policy", "policy", host, h.policies.EffectivePolicy)
}
