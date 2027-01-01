package handler

import (
	"net/http"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// APIReadsHandler answers the reads of the scoped API.
type APIReadsHandler struct{ APIAnswer }

// NewAPIReadsHandler creates the handler for the reads of the scoped API.
func NewAPIReadsHandler(d database.DBProvider) *APIReadsHandler {
	return &APIReadsHandler{APIAnswer{d}}
}

// HostGroups lists host groups.
func (h *APIReadsHandler) HostGroups(w http.ResponseWriter, r *http.Request) {
	h.List(w, r, "host_groups", store.APIHostGroups(r.Context(), r.URL.Query()))
}

// Packages lists packages.
func (h *APIReadsHandler) Packages(w http.ResponseWriter, r *http.Request) {
	h.List(w, r, "packages", store.APIPackages(r.Context(), r.URL.Query()))
}

// Repositories lists repositories.
func (h *APIReadsHandler) Repositories(w http.ResponseWriter, r *http.Request) {
	h.List(w, r, "repositories", store.APIRepositories(r.Context(), r.URL.Query()))
}

// PatchRuns lists patch runs.
func (h *APIReadsHandler) PatchRuns(w http.ResponseWriter, r *http.Request) {
	h.List(w, r, "runs", store.APIPatchRuns(r.Context(), r.URL.Query()))
}

// ActivePatchRuns lists active patch runs.
func (h *APIReadsHandler) ActivePatchRuns(w http.ResponseWriter, r *http.Request) {
	h.List(w, r, "runs", store.APIActivePatchRuns(r.Context(), r.URL.Query()))
}

// Reboots lists reboots.
func (h *APIReadsHandler) Reboots(w http.ResponseWriter, r *http.Request) {
	h.List(w, r, "reboots", store.APIReboots(r.Context(), r.URL.Query()))
}

// ComplianceScans lists compliance scans.
func (h *APIReadsHandler) ComplianceScans(w http.ResponseWriter, r *http.Request) {
	h.List(w, r, "scans", store.APIComplianceScans(r.Context(), r.URL.Query()))
}

// ComplianceRules lists compliance rules.
func (h *APIReadsHandler) ComplianceRules(w http.ResponseWriter, r *http.Request) {
	h.List(w, r, "rules", store.APIComplianceRules(r.Context(), r.URL.Query()))
}

// Alerts lists alerts.
func (h *APIReadsHandler) Alerts(w http.ResponseWriter, r *http.Request) {
	h.List(w, r, "alerts", store.APIAlerts(r.Context(), r.URL.Query()))
}

// DockerHosts lists docker hosts.
func (h *APIReadsHandler) DockerHosts(w http.ResponseWriter, r *http.Request) {
	h.List(w, r, "hosts", store.APIDockerHosts(r.Context(), r.URL.Query()))
}

// DockerContainers lists docker containers.
func (h *APIReadsHandler) DockerContainers(w http.ResponseWriter, r *http.Request) {
	h.List(w, r, "containers", store.APIDockerContainers(r.Context(), r.URL.Query()))
}

// DockerImages lists docker images.
func (h *APIReadsHandler) DockerImages(w http.ResponseWriter, r *http.Request) {
	h.List(w, r, "images", store.APIDockerImages(r.Context(), r.URL.Query()))
}

// DockerNetworks lists docker networks.
func (h *APIReadsHandler) DockerNetworks(w http.ResponseWriter, r *http.Request) {
	h.List(w, r, "networks", store.APIDockerNetworks(r.Context(), r.URL.Query()))
}

// DockerVolumes lists docker volumes.
func (h *APIReadsHandler) DockerVolumes(w http.ResponseWriter, r *http.Request) {
	h.List(w, r, "volumes", store.APIDockerVolumes(r.Context(), r.URL.Query()))
}

// Policies lists policies.
func (h *APIReadsHandler) Policies(w http.ResponseWriter, r *http.Request) {
	h.List(w, r, "policies", store.APIPolicies(r.Context(), r.URL.Query()))
}

// HostGroup shows one host group.
func (h *APIReadsHandler) HostGroup(w http.ResponseWriter, r *http.Request) {
	h.One(w, r, "Host group not found", store.APIHostGroup(r.Context(), decodedURLParam(r, "groupId")), nil)
}

// Package shows one package.
func (h *APIReadsHandler) Package(w http.ResponseWriter, r *http.Request) {
	h.One(w, r, "Package not found", store.APIPackage(r.Context(), decodedURLParam(r, "packageId")), nil)
}

// Repository shows one repository.
func (h *APIReadsHandler) Repository(w http.ResponseWriter, r *http.Request) {
	h.One(w, r, "Repository not found", store.APIRepository(r.Context(), decodedURLParam(r, "repositoryId")), nil)
}

// ComplianceScan shows one compliance scan.
func (h *APIReadsHandler) ComplianceScan(w http.ResponseWriter, r *http.Request) {
	h.One(w, r, "Scan not found", store.APIComplianceScan(r.Context(), decodedURLParam(r, "scanId")), nil)
}

// ComplianceRule shows one compliance rule.
func (h *APIReadsHandler) ComplianceRule(w http.ResponseWriter, r *http.Request) {
	h.One(w, r, "Rule not found", store.APIComplianceRule(r.Context(), decodedURLParam(r, "ruleId")), nil)
}

// Alert shows one alert.
func (h *APIReadsHandler) Alert(w http.ResponseWriter, r *http.Request) {
	h.One(w, r, "Alert not found", store.APIAlert(r.Context(), decodedURLParam(r, "alertId")), nil)
}

// DockerContainer shows one docker container.
func (h *APIReadsHandler) DockerContainer(w http.ResponseWriter, r *http.Request) {
	h.One(w, r, "Container not found", store.APIDockerContainer(r.Context(), decodedURLParam(r, "containerId")), nil)
}

// Policy shows one policy.
func (h *APIReadsHandler) Policy(w http.ResponseWriter, r *http.Request) {
	h.One(w, r, "Policy not found", store.APIPolicy(r.Context(), decodedURLParam(r, "policyId")), nil)
}

// HostGroupHosts lists host group hosts.
func (h *APIReadsHandler) HostGroupHosts(w http.ResponseWriter, r *http.Request) {
	id := decodedURLParam(r, "groupId")
	if !h.Missing(w, r, "Host group not found", store.APIHostGroup(r.Context(), id)) {
		h.List(w, r, "hosts", store.APIHostGroupHosts(r.Context(), r.URL.Query(), id))
	}
}

// PackageHosts lists package hosts.
func (h *APIReadsHandler) PackageHosts(w http.ResponseWriter, r *http.Request) {
	id := decodedURLParam(r, "packageId")
	if !h.Missing(w, r, "Package not found", store.APIPackageExists(r.Context(), id)) {
		h.List(w, r, "hosts", store.APIPackageHosts(r.Context(), r.URL.Query(), id))
	}
}

// RepositoryHosts lists repository hosts.
func (h *APIReadsHandler) RepositoryHosts(w http.ResponseWriter, r *http.Request) {
	id := decodedURLParam(r, "repositoryId")
	if !h.Missing(w, r, "Repository not found", store.APIRepository(r.Context(), id)) {
		h.List(w, r, "hosts", store.APIRepositoryHosts(r.Context(), r.URL.Query(), id))
	}
}

// ComplianceResults lists compliance results.
func (h *APIReadsHandler) ComplianceResults(w http.ResponseWriter, r *http.Request) {
	id := decodedURLParam(r, "scanId")
	if !h.Missing(w, r, "Scan not found", store.APIComplianceScan(r.Context(), id)) {
		h.List(w, r, "results", store.APIComplianceResults(r.Context(), r.URL.Query(), id))
	}
}

// AlertHistory lists alert history.
func (h *APIReadsHandler) AlertHistory(w http.ResponseWriter, r *http.Request) {
	id := decodedURLParam(r, "alertId")
	if !h.Missing(w, r, "Alert not found", store.APIAlertExists(r.Context(), id)) {
		h.List(w, r, "history", store.APIAlertHistory(r.Context(), r.URL.Query(), id))
	}
}

// ComplianceTrends lists compliance trends.
func (h *APIReadsHandler) ComplianceTrends(w http.ResponseWriter, r *http.Request) {
	id := decodedURLParam(r, "hostId")
	if !h.Missing(w, r, "Host not found", store.APIHostExists(r.Context(), id)) {
		h.List(w, r, "trends", store.APIComplianceTrends(r.Context(), r.URL.Query(), id))
	}
}

// PatchRun shows a patch run with its output and items.
func (h *APIReadsHandler) PatchRun(w http.ResponseWriter, r *http.Request) {
	id := decodedURLParam(r, "runId")
	h.One(w, r, "Patch run not found", store.APIPatchRun(r.Context(), id), func(row map[string]any) (err error) {
		row["items"], err = h.Rows(r, store.APIPatchRunItems(r.Context(), id))
		return err
	})
}

// DockerImage shows an image with its update check on each host.
func (h *APIReadsHandler) DockerImage(w http.ResponseWriter, r *http.Request) {
	id := decodedURLParam(r, "imageId")
	h.One(w, r, "Image not found", store.APIDockerImage(r.Context(), id), func(row map[string]any) (err error) {
		row["update_checks"], err = h.Rows(r, store.APIDockerImageChecks(r.Context(), id))
		return err
	})
}

// ComplianceSummary adds up the latest scans.
func (h *APIReadsHandler) ComplianceSummary(w http.ResponseWriter, r *http.Request) {
	h.One(w, r, "", store.APIComplianceSummary(r.Context()), func(row map[string]any) (err error) {
		row["profiles"], err = h.Rows(r, store.APIComplianceProfiles(r.Context()))
		return err
	})
}

// AlertCounts counts alerts.
func (h *APIReadsHandler) AlertCounts(w http.ResponseWriter, r *http.Request) {
	h.One(w, r, "", store.APIAlertCounts(r.Context()), func(row map[string]any) (err error) {
		row["active_by_type"], err = h.Rows(r, store.APIAlertTypes(r.Context()))
		return err
	})
}
