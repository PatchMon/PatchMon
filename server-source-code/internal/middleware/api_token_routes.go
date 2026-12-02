package middleware

import (
	"maps"
	"slices"
)

// apiTokenRoutes lists every route a user API token may call. Anything absent is
// refused, so a new route stays closed to tokens until it is added here. Each
// entry still enforces its own permission, which the token's scopes must cover.
//
// Left out on purpose even though a grantable permission guards them:
//   - /hosts/create and /hosts/{hostId}/regenerate-credentials return agent credentials
//   - /hosts/{hostId}/connection decides where a later SSH or RDP login is sent
//   - /hosts/{hostId}/reboot and /hosts/bulk/reboot take hosts down, so a person must ask
//   - /search returns other users' names and email addresses
//   - /ai/* spends money with, and sends data to, an outside provider
var apiTokenRoutes = routeSet(
	// No permission check on these two; they expose only version numbers.
	"GET /version/current",
	"GET /agent/version",

	"GET /ws/status/summary",
	"GET /ws/status",
	"GET /ws/status/{apiId}",
	"GET /hosts",
	"GET /hosts/options",
	"GET /hosts/admin/list",
	"GET /hosts/{hostId}/integrations",
	"GET /hosts/{hostId}/integrations/{integrationName}/status",
	"POST /hosts/{hostId}/integrations/compliance/request-status",
	"POST /hosts/{hostId}/integrations/compliance/mode",
	"POST /hosts/{hostId}/integrations/compliance/scanners",
	"POST /hosts/{hostId}/integrations/compliance/default-profile",
	"POST /hosts/{hostId}/integrations/apply-pending-config",
	"POST /hosts/{hostId}/integrations/{integrationName}/toggle",
	"GET /hosts/{hostId}",
	"PUT /hosts/{hostId}/groups",
	"PUT /hosts/bulk/groups",
	"PATCH /hosts/{hostId}/friendly-name",
	"PATCH /hosts/{hostId}/notes",
	"PATCH /hosts/{hostId}/primary-interface",
	"PATCH /hosts/{hostId}/auto-update",
	"PATCH /hosts/{hostId}/host-down-alerts",
	"POST /hosts/{hostId}/identity-conflict/dismiss",
	"POST /hosts/bulk/fetch-report",
	"POST /hosts/{hostId}/fetch-report",
	"POST /hosts/{hostId}/refresh-integration-status",
	"POST /hosts/{hostId}/refresh-docker",
	"POST /hosts/{hostId}/docker-image-check",
	"POST /hosts/{hostId}/force-agent-update",
	"DELETE /hosts/{hostId}",
	"DELETE /hosts/bulk",
	"GET /packages/categories/list",
	"GET /packages",
	"GET /packages/{packageId}",
	"GET /packages/{packageId}/activity",
	"GET /packages/{packageId}/hosts",
	"GET /repositories",
	"GET /repositories/stats/summary",
	"GET /repositories/host/{hostId}",
	"PATCH /repositories/host/{hostId}/repository/{repositoryId}",
	"DELETE /repositories/cleanup/orphaned",
	"GET /repositories/{repositoryId}",
	"PUT /repositories/{repositoryId}",
	"DELETE /repositories/{repositoryId}",
	"GET /dashboard/stats",
	"GET /dashboard/navigation-stats",
	"GET /dashboard/host-filter-options",
	"GET /dashboard/hosts",
	"GET /dashboard/host-counts",
	"GET /dashboard/hosts/{hostId}",
	"GET /dashboard/hosts/{hostId}/queue",
	"GET /dashboard/hosts/{hostId}/activity",
	"GET /dashboard/packages",
	"GET /dashboard/package-trends",
	"GET /dashboard/recent-collection",
	"GET /automation/overview",
	"GET /automation/stats",
	"GET /automation/jobs/{queueName}",
	"POST /automation/trigger/{jobType}",
	"GET /compliance/profiles",
	"GET /compliance/dashboard",
	"GET /compliance/scans/active",
	"GET /compliance/scan-progress/{hostId}",
	"GET /compliance/scans/history",
	"GET /compliance/scans/stalled",
	"GET /compliance/scans/{hostId}",
	"GET /compliance/scans/{hostId}/latest",
	"GET /compliance/scans/{hostId}/latest-by-type",
	"GET /compliance/results/{scanId}",
	"GET /compliance/rules",
	"GET /compliance/rules/{ruleId}",
	"GET /compliance/trends/{hostId}",
	"POST /compliance/trigger/{hostId}",
	"POST /compliance/trigger/bulk",
	"POST /compliance/docker-image-scan/{hostId}",
	"POST /compliance/cancel/{hostId}",
	"POST /compliance/install-scanner/{hostId}",
	"POST /compliance/install-scanner/{hostId}/cancel",
	"GET /compliance/install-job/{hostId}",
	"POST /compliance/upgrade-ssg/{hostId}",
	"GET /compliance/ssg-upgrade-job/{hostId}",
	"GET /compliance/ssg-info",
	"POST /compliance/remediate/{hostId}",
	"POST /compliance/scans/cleanup",
	"GET /patching/dashboard",
	"GET /patching/preview-run",
	"GET /patching/runs/active",
	"GET /patching/runs",
	"GET /patching/runs/{id}",
	"GET /patching/runs/{id}/stream",
	"POST /patching/runs/{id}/approve",
	"POST /patching/runs/{id}/retry-validation",
	"POST /patching/runs/{id}/stop",
	"DELETE /patching/runs/{id}",
	"POST /patching/trigger",
	"GET /patching/policies",
	"POST /patching/policies",
	"GET /patching/policies/{id}",
	"PUT /patching/policies/{id}",
	"DELETE /patching/policies/{id}",
	"GET /patching/policies/{id}/assignments",
	"POST /patching/policies/{id}/assignments",
	"DELETE /patching/policies/{id}/assignments/{assignmentId}",
	"POST /patching/policies/{id}/exclusions",
	"DELETE /patching/policies/{id}/exclusions/{hostId}",
	"GET /patching/windows-updates/{hostId}",
	"GET /host-groups",
	"GET /host-groups/{id}",
	"GET /host-groups/{id}/hosts",
	"POST /host-groups",
	"PUT /host-groups/{id}",
	"DELETE /host-groups/{id}",
	"GET /alerts",
	"GET /alerts/stats",
	"GET /alerts/actions",
	"GET /alerts/types",
	"POST /alerts/bulk-delete",
	"POST /alerts/bulk-action",
	"GET /alerts/config/{alertType}",
	"GET /alerts/{id}",
	"GET /alerts/{id}/history",
	"POST /alerts/{id}/action",
	"POST /alerts/{id}/assign",
	"POST /alerts/{id}/unassign",
	"DELETE /alerts/{id}",
	"GET /notifications/delivery-log",
	"GET /docker/dashboard",
	"GET /docker/containers",
	"GET /docker/containers/{id}",
	"DELETE /docker/containers/{id}",
	"GET /docker/images",
	"GET /docker/images/{id}",
	"DELETE /docker/images/{id}",
	"GET /docker/hosts",
	"GET /docker/hosts/{id}",
	"GET /docker/volumes",
	"GET /docker/volumes/{id}",
	"DELETE /docker/volumes/{id}",
	"GET /docker/networks",
	"GET /docker/networks/{id}",
	"DELETE /docker/networks/{id}",
	"POST /docker/image-checks/run",
)

func routeSet(routes ...string) map[string]bool {
	set := make(map[string]bool, len(routes))
	for _, r := range routes {
		set[r] = true
	}
	return set
}

// ApiTokenRouteAllowed reports whether a token may call method on the route
// pattern, given without the /api/v1 prefix.
func ApiTokenRouteAllowed(method, pattern string) bool {
	return apiTokenRoutes[method+" "+pattern]
}

// ApiTokenRouteList returns every allowed "METHOD pattern".
func ApiTokenRouteList() []string {
	return slices.Collect(maps.Keys(apiTokenRoutes))
}
