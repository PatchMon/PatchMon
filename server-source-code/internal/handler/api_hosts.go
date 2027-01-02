package handler

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// ApiHostsHandler handles GET/DELETE /api/v1/api/hosts (scoped API, Basic Auth).
type ApiHostsHandler struct {
	hosts      *store.HostsStore
	hostGroups *store.HostGroupsStore
	db         database.DBProvider
	dashboard  *store.DashboardStore
	inspector  *asynq.Inspector
	refused    func(w http.ResponseWriter, r *http.Request, resource, action string) bool
}

// WithScopeCheck gives the handler the check for the scope that include=compliance needs. It answers a request that lacks it.
func (h *ApiHostsHandler) WithScopeCheck(refused func(w http.ResponseWriter, r *http.Request, resource, action string) bool) *ApiHostsHandler {
	h.refused = refused
	return h
}

// shownGroups leaves out the groups that a limited credential does not reach.
func shownGroups(ctx context.Context, groups []models.HostGroup) []models.HostGroup {
	allowed := apiscope.Groups(ctx)
	if allowed == nil {
		return groups
	}
	return slices.DeleteFunc(slices.Clone(groups), func(g models.HostGroup) bool { return !slices.Contains(allowed, g.ID) })
}

// hostCompliance is the latest scan of each profile, by host.
func (h *ApiHostsHandler) hostCompliance(r *http.Request, ids []string) (map[string][]map[string]any, error) {
	rows, err := APIAnswer{h.db}.Rows(r, store.APIHostCompliance(r.Context(), ids))
	out := map[string][]map[string]any{}
	for _, row := range rows {
		id, _ := row["host_id"].(string)
		delete(row, "host_id")
		out[id] = append(out[id], row)
	}
	return out, err
}

// NewApiHostsHandler creates a new scoped API hosts handler.
func NewApiHostsHandler(hosts *store.HostsStore, hostGroups *store.HostGroupsStore, db database.DBProvider, dashboard *store.DashboardStore, inspector *asynq.Inspector) *ApiHostsHandler {
	return &ApiHostsHandler{hosts: hosts, hostGroups: hostGroups, db: db, dashboard: dashboard, inspector: inspector}
}

func isUUID(s string) bool {
	_, err := uuid.Parse(strings.TrimSpace(s))
	return err == nil
}

func formatTimestamp(t pgtype.Timestamp) string {
	if t.Valid {
		return t.Time.Format(time.RFC3339)
	}
	return ""
}

// computeReportingState mirrors the SQL CASE used by GetHostsWithCounts:
// "reporting" if last_update >= overdueCutoff, "overdue" if older but
// >= staleCutoff, otherwise "stale". Independent of WS connection state so
// the four-pill UI redesign can render reporting freshness on its own.
func computeReportingState(lastUpdate time.Time, overdueCutoff, staleCutoff time.Time) string {
	if lastUpdate.IsZero() {
		return "stale"
	}
	if !lastUpdate.Before(overdueCutoff) {
		return "reporting"
	}
	if !lastUpdate.Before(staleCutoff) {
		return "overdue"
	}
	return "stale"
}

// computeUpdateState mirrors the SQL CASE used by GetHostsWithCounts:
// "security_required" when any security update is pending, "updates_pending"
// for non-security updates, otherwise "up_to_date".
func computeUpdateState(updatesCount, securityUpdatesCount int) string {
	switch {
	case securityUpdatesCount > 0:
		return "security_required"
	case updatesCount > 0:
		return "updates_pending"
	default:
		return "up_to_date"
	}
}

const maxHostGroupFilter = 100

var errTooManyHostGroups = errors.New("too many host groups")

// resolveHostGroupParam returns group IDs from comma-separated names or UUIDs.
func (h *ApiHostsHandler) resolveHostGroupParam(ctx context.Context, hostgroup string) (ids, filteredBy []string, err error) {
	names := false
	for v := range strings.SplitSeq(hostgroup, ",") {
		if v = strings.TrimSpace(v); v == "" {
			continue
		}
		if filteredBy = append(filteredBy, v); len(filteredBy) > maxHostGroupFilter {
			return nil, nil, errTooManyHostGroups
		}
		names = names || !isUUID(v)
	}
	byName := map[string]string{}
	if names {
		groups, err := h.hostGroups.List(ctx)
		if err != nil {
			return nil, nil, err
		}
		for _, g := range groups {
			if _, known := byName[g.Name]; !known {
				byName[g.Name] = g.ID
			}
		}
	}
	for _, v := range filteredBy {
		if isUUID(v) {
			ids = append(ids, v)
		} else if id := byName[v]; id != "" {
			ids = append(ids, id)
		}
	}
	return ids, filteredBy, nil
}

// ListHosts handles GET /api/v1/api/hosts.
func (h *ApiHostsHandler) ListHosts(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	hostgroup := r.URL.Query().Get("hostgroup")
	include := r.URL.Query().Get("include")
	includeStats, includeCompliance := false, false
	for _, s := range strings.Split(include, ",") {
		switch strings.TrimSpace(strings.ToLower(s)) {
		case "stats":
			includeStats = true
		case "compliance":
			includeCompliance = true
		}
	}
	if includeCompliance && (h.refused == nil || h.refused(w, r, "compliance", "get")) {
		return
	}

	groupIDs, filteredBy, err := h.resolveHostGroupParam(ctx, hostgroup)
	if errors.Is(err, errTooManyHostGroups) {
		Error(w, http.StatusBadRequest, "hostgroup takes at most 100 names or IDs of host groups")
		return
	}
	if err != nil {
		slog.Error("scoped api: could not read the host groups", "error", err)
		Error(w, http.StatusInternalServerError, "Failed to fetch hosts")
		return
	}
	if allowed := apiscope.Groups(ctx); allowed != nil {
		groupIDs = slices.DeleteFunc(groupIDs, func(id string) bool { return !slices.Contains(allowed, id) })
	}
	if len(filteredBy) > 0 && len(groupIDs) == 0 {
		// hostgroup was provided but no valid groups found (Node parity)
		resp := map[string]interface{}{"hosts": []interface{}{}, "total": 0, "filtered_by_groups": filteredBy}
		JSON(w, http.StatusOK, resp)
		return
	}
	hosts, groupsMap, statsMap, err := h.hosts.ListForScopedApi(ctx, groupIDs, apiscope.Groups(ctx), includeStats)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to fetch hosts")
		return
	}

	// Pre-compute reporting-state thresholds once. The host-status pill
	// redesign exposes `reporting_state` independently of WS state so consumers
	// can show "reporting / overdue / stale" without parsing timestamps.
	updateIntervalMinutes := h.dashboard.UpdateIntervalMinutesOrDefault(ctx)
	if updateIntervalMinutes <= 0 {
		updateIntervalMinutes = store.DefaultUpdateIntervalMinutes
	}
	now := time.Now()
	overdueCutoff := now.Add(-time.Duration(updateIntervalMinutes) * time.Minute)
	staleCutoff := store.StaleCutoff(now, updateIntervalMinutes)

	var compliance map[string][]map[string]any
	if includeCompliance {
		ids := make([]string, len(hosts))
		for i := range hosts {
			ids[i] = hosts[i].ID
		}
		if compliance, err = h.hostCompliance(r, ids); err != nil {
			slog.Error("scoped api: could not read the compliance of the hosts", "error", err)
			Error(w, http.StatusInternalServerError, "Failed to fetch hosts")
			return
		}
	}

	out := make([]map[string]interface{}, len(hosts))
	for i, host := range hosts {
		groups := shownGroups(ctx, groupsMap[host.ID])
		if groups == nil {
			groups = []models.HostGroup{}
		}
		hg := make([]map[string]string, len(groups))
		for j, g := range groups {
			hg[j] = map[string]string{"id": g.ID, "name": g.Name}
		}
		ip := ""
		if host.IP != nil {
			ip = *host.IP
		}
		hostname := ""
		if host.Hostname != nil {
			hostname = *host.Hostname
		}
		item := map[string]interface{}{
			"id":            host.ID,
			"friendly_name": host.FriendlyName,
			"hostname":      hostname,
			"ip":            ip,
			"host_groups":   hg,
		}
		if includeStats {
			item["os_type"] = host.OSType
			item["os_version"] = host.OSVersion
			item["last_update"] = host.LastUpdate.Format(time.RFC3339)
			item["status"] = host.Status
			// `status` is the stored provisioning lifecycle value and never
			// becomes "inactive"; `effective_status` is what the UI renders.
			// Both are returned so existing consumers keep the old field.
			item["effective_status"] = store.EffectiveStatus(host.Status, host.LastUpdate, staleCutoff)
			item["needs_reboot"] = host.NeedsReboot != nil && *host.NeedsReboot
			st := statsMap[host.ID]
			item["updates_count"] = st.Outdated
			item["security_updates_count"] = st.Security
			item["total_packages"] = st.Total
			// New host-status pill fields. Additive — existing fields remain
			// byte-identical for back-compat.
			item["reporting_state"] = computeReportingState(host.LastUpdate, overdueCutoff, staleCutoff)
			item["update_state"] = computeUpdateState(st.Outdated, st.Security)
		}
		if includeCompliance {
			scans := compliance[host.ID]
			if scans == nil {
				scans = []map[string]any{}
			}
			item["compliance"] = map[string]any{"enabled": host.ComplianceEnabled, "latest_scans": scans}
		}
		out[i] = item
	}

	resp := map[string]interface{}{
		"hosts": out,
		"total": len(out),
	}
	if len(filteredBy) > 0 {
		resp["filtered_by_groups"] = filteredBy
	}
	JSON(w, http.StatusOK, resp)
}

// GetHostStats handles GET /api/v1/api/hosts/:id/stats.
func (h *ApiHostsHandler) GetHostStats(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	d := h.db.DB(ctx)
	id := chi.URLParam(r, "id")
	if _, err := h.hosts.GetByID(ctx, id); err != nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	stats, err := d.Queries.GetHostPackageStats(ctx, id)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to fetch host statistics")
		return
	}
	repoRows, _ := d.Queries.GetHostRepositoryCountByHostIDs(ctx, []string{id})
	totalRepos := 0
	for _, row := range repoRows {
		if row.HostID == id {
			totalRepos = int(row.Cnt)
			break
		}
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"host_id":                  id,
		"total_installed_packages": stats.Column1,
		"outdated_packages":        stats.Column2,
		"security_updates":         stats.Column3,
		"total_repos":              totalRepos,
	})
}

// GetHostInfo handles GET /api/v1/api/hosts/:id/info.
func (h *ApiHostsHandler) GetHostInfo(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	host, err := h.hosts.GetByID(ctx, id)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	groups, _ := h.hosts.GetHostGroups(ctx, id)
	groups = shownGroups(ctx, groups)
	hg := make([]map[string]string, len(groups))
	for i, g := range groups {
		hg[i] = map[string]string{"id": g.ID, "name": g.Name}
	}
	ip := ""
	if host.IP != nil {
		ip = *host.IP
	}
	hostname := ""
	if host.Hostname != nil {
		hostname = *host.Hostname
	}
	agentVersion := ""
	if host.AgentVersion != nil {
		agentVersion = *host.AgentVersion
	}
	machineID := ""
	if host.MachineID != nil {
		machineID = *host.MachineID
	}
	configVersion := ""
	if host.ConfigVersion != nil {
		configVersion = *host.ConfigVersion
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"id":             host.ID,
		"machine_id":     machineID,
		"friendly_name":  host.FriendlyName,
		"hostname":       hostname,
		"ip":             ip,
		"os_type":        host.OSType,
		"os_version":     host.OSVersion,
		"agent_version":  agentVersion,
		"config_version": configVersion,
		"host_groups":    hg,
	})
}

// GetHostNetwork handles GET /api/v1/api/hosts/:id/network.
func (h *ApiHostsHandler) GetHostNetwork(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	place := placeForHost(w, r, h.hosts, id)
	if place == nil {
		return
	}
	defer place.done()
	host, err := h.hosts.GetWithInventory(ctx, id)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	ip := ""
	if host.IP != nil {
		ip = *host.IP
	}
	gateway := ""
	if host.GatewayIP != nil {
		gateway = *host.GatewayIP
	}
	dnsServers := []interface{}{}
	if len(host.DNSServers) > 0 {
		_ = json.Unmarshal(host.DNSServers, &dnsServers)
	}
	networkInterfaces := store.StoredList(host.NetworkInterfaces)
	if networkInterfaces == nil {
		networkInterfaces = json.RawMessage("[]")
	}
	place.json(map[string]interface{}{
		"id":                 host.ID,
		"ip":                 ip,
		"gateway_ip":         gateway,
		"dns_servers":        dnsServers,
		"network_interfaces": networkInterfaces,
	})
}

// GetHostSystem handles GET /api/v1/api/hosts/:id/system.
func (h *ApiHostsHandler) GetHostSystem(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	place := placeForHost(w, r, h.hosts, id)
	if place == nil {
		return
	}
	defer place.done()
	host, err := h.hosts.GetWithInventory(ctx, id)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	arch := ""
	if host.Architecture != nil {
		arch = *host.Architecture
	}
	kernelVersion := ""
	if host.KernelVersion != nil {
		kernelVersion = *host.KernelVersion
	}
	installedKernel := ""
	if host.InstalledKernelVersion != nil {
		installedKernel = *host.InstalledKernelVersion
	}
	selinux := ""
	if host.SelinuxStatus != nil {
		selinux = *host.SelinuxStatus
	}
	uptime := ""
	if host.SystemUptime != nil {
		uptime = *host.SystemUptime
	}
	cpuModel := ""
	if host.CPUModel != nil {
		cpuModel = *host.CPUModel
	}
	cpuCores := 0
	if host.CPUCores != nil {
		cpuCores = *host.CPUCores
	}
	ram := float64(0)
	if host.RamInstalled != nil {
		ram = *host.RamInstalled
	}
	swap := float64(0)
	if host.SwapSize != nil {
		swap = *host.SwapSize
	}
	loadAvg := map[string]interface{}{}
	if len(host.LoadAverage) > 0 {
		_ = json.Unmarshal(host.LoadAverage, &loadAvg)
	}
	diskDetails := store.StoredList(host.DiskDetails)
	if diskDetails == nil {
		diskDetails = json.RawMessage("[]")
	}
	needsReboot := false
	if host.NeedsReboot != nil {
		needsReboot = *host.NeedsReboot
	}
	rebootReason := ""
	if host.RebootReason != nil {
		rebootReason = *host.RebootReason
	}
	place.json(map[string]interface{}{
		"id":                       host.ID,
		"architecture":             arch,
		"kernel_version":           kernelVersion,
		"installed_kernel_version": installedKernel,
		"selinux_status":           selinux,
		"system_uptime":            uptime,
		"boot_time":                host.BootTime,
		"cpu_model":                cpuModel,
		"cpu_cores":                cpuCores,
		"ram_installed":            ram,
		"swap_size":                swap,
		"load_average":             loadAvg,
		"disk_details":             diskDetails,
		"needs_reboot":             needsReboot,
		"reboot_reason":            rebootReason,
	})
}

// GetHostPackages handles GET /api/v1/api/hosts/:id/packages.
func (h *ApiHostsHandler) GetHostPackages(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	d := h.db.DB(ctx)
	id := chi.URLParam(r, "id")
	updatesOnly := r.URL.Query().Get("updates_only") == "true"

	host, err := h.hosts.GetByID(ctx, id)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	size, err := d.Queries.GetHostPackagesReadSize(ctx, id)
	place := placeToRead(w, r, readListRow*size.RowCount+readTextBytes*size.TextBytes, err)
	if place == nil {
		return
	}
	defer place.done()
	rows, err := d.Queries.GetHostPackagesForScopedApi(ctx, id)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to fetch packages")
		return
	}
	hostname := ""
	if host.Hostname != nil {
		hostname = *host.Hostname
	}
	packages := make([]map[string]interface{}, 0, len(rows))
	for _, row := range rows {
		if updatesOnly && !row.NeedsUpdate {
			continue
		}
		lastChecked := ""
		if row.LastChecked.Valid {
			lastChecked = row.LastChecked.Time.Format(time.RFC3339)
		}
		category := ""
		if row.PkgCategory != nil {
			category = *row.PkgCategory
		}
		packages = append(packages, map[string]interface{}{
			"id":                 row.ID,
			"name":               row.PkgName,
			"description":        row.PkgDescription,
			"category":           category,
			"current_version":    row.CurrentVersion,
			"available_version":  row.AvailableVersion,
			"needs_update":       row.NeedsUpdate,
			"is_security_update": row.IsSecurityUpdate,
			"last_checked":       lastChecked,
		})
	}
	place.json(map[string]interface{}{
		"host": map[string]interface{}{
			"id":            host.ID,
			"hostname":      hostname,
			"friendly_name": host.FriendlyName,
		},
		"packages": packages,
		"total":    len(packages),
	})
}

// GetHostPackageReports handles GET /api/v1/api/hosts/:id/package_reports.
func (h *ApiHostsHandler) GetHostPackageReports(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	d := h.db.DB(ctx)
	id := chi.URLParam(r, "id")
	limit := 10
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil && n > 0 && n <= 100 {
			limit = n
		}
	}

	if _, err := h.hosts.GetByID(ctx, id); err != nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	rows, err := d.Queries.GetUpdateHistory(ctx, db.GetUpdateHistoryParams{
		HostID: id,
		Limit:  int32(limit),
		Offset: 0,
	})
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to fetch package reports")
		return
	}
	reports := make([]map[string]interface{}, len(rows))
	for i, row := range rows {
		totalPkg := 0
		if row.TotalPackages != nil {
			totalPkg = int(*row.TotalPackages)
		}
		execTime := 0.0
		if row.ExecutionTime != nil {
			execTime = *row.ExecutionTime
		}
		payloadKb := 0.0
		if row.PayloadSizeKb != nil {
			payloadKb = *row.PayloadSizeKb
		}
		reports[i] = map[string]interface{}{
			"id":                     row.ID,
			"status":                 row.Status,
			"date":                   formatTimestamp(row.Timestamp),
			"total_packages":         totalPkg,
			"outdated_packages":      row.PackagesCount,
			"security_updates":       row.SecurityCount,
			"payload_kb":             payloadKb,
			"execution_time_seconds": execTime,
			"error_message":          row.ErrorMessage,
		}
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"host_id": id,
		"reports": reports,
		"total":   len(reports),
	})
}

// GetHostAgentQueue handles GET /api/v1/api/hosts/:id/agent_queue.
func (h *ApiHostsHandler) GetHostAgentQueue(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	limit := 10
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil && n > 0 && n <= 100 {
			limit = n
		}
	}

	host, err := h.hosts.GetByID(ctx, id)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	queueStatus := map[string]int{"waiting": 0, "active": 0, "delayed": 0, "failed": 0}
	if h.inspector != nil {
		data, err := queue.GetHostJobs(ctx, h.inspector, id, host.ApiID, limit)
		if err == nil {
			queueStatus["waiting"] = data.Waiting
			queueStatus["active"] = data.Active
			queueStatus["delayed"] = data.Delayed
			queueStatus["failed"] = data.Failed
		}
	}
	dbRows, _ := h.dashboard.GetJobHistoryByApiID(ctx, host.ApiID, limit)
	jobHistory := make([]map[string]interface{}, len(dbRows))
	for i, row := range dbRows {
		createdAt := ""
		if row.CreatedAt.Valid {
			createdAt = row.CreatedAt.Time.Format(time.RFC3339)
		}
		completedAt := interface{}(nil)
		if row.CompletedAt.Valid {
			completedAt = row.CompletedAt.Time.Format(time.RFC3339)
		}
		jobHistory[i] = map[string]interface{}{
			"id":            row.ID,
			"job_id":        row.JobID,
			"job_name":      row.JobName,
			"status":        row.Status,
			"attempt":       row.AttemptNumber,
			"created_at":    createdAt,
			"completed_at":  completedAt,
			"error_message": row.ErrorMessage,
			"output":        nil,
		}
		if len(row.Output) > 0 {
			var out interface{}
			_ = json.Unmarshal(row.Output, &out)
			jobHistory[i]["output"] = out
		}
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"host_id":      id,
		"queue_status": queueStatus,
		"job_history":  jobHistory,
		"total_jobs":   len(jobHistory),
	})
}

// GetHostNotes handles GET /api/v1/api/hosts/:id/notes.
func (h *ApiHostsHandler) GetHostNotes(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	host, err := h.hosts.GetByID(ctx, id)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	notes := ""
	if host.Notes != nil {
		notes = *host.Notes
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"host_id": id,
		"notes":   notes,
	})
}

// GetHostIntegrations handles GET /api/v1/api/hosts/:id/integrations.
func (h *ApiHostsHandler) GetHostIntegrations(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	host, err := h.hosts.GetByID(ctx, id)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	dockerDesc := "Monitor Docker containers, images, volumes, and networks. Collects real-time container status events."
	dockerInfo := map[string]interface{}{
		"enabled":     host.DockerEnabled,
		"description": dockerDesc,
	}
	if host.DockerEnabled {
		d := h.db.DB(ctx)
		containers, _ := d.Queries.CountContainers(ctx, db.CountContainersParams{HostID: &id})
		volumes, _ := d.Queries.CountVolumesByHostID(ctx, id)
		networks, _ := d.Queries.CountNetworksByHostID(ctx, id)
		dockerInfo["containers_count"] = containers
		dockerInfo["volumes_count"] = volumes
		dockerInfo["networks_count"] = networks
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"host_id":      id,
		"integrations": map[string]interface{}{"docker": dockerInfo},
	})
}

// DeleteHost handles DELETE /api/v1/api/hosts/:id.
func (h *ApiHostsHandler) DeleteHost(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	if !isUUID(id) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid host ID format"})
		return
	}
	host, err := h.hosts.GetByID(ctx, id)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	hostname := ""
	if host.Hostname != nil {
		hostname = *host.Hostname
	}
	err = h.hosts.DeleteWithin(ctx, id, apiscope.Groups(ctx))
	if errors.Is(err, store.ErrOutsideHostGroups) || errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to delete host")
		return
	}

	JSON(w, http.StatusOK, map[string]interface{}{
		"message": "Host deleted successfully",
		"deleted": map[string]interface{}{
			"id":            host.ID,
			"friendly_name": host.FriendlyName,
			"hostname":      hostname,
		},
	})
}
