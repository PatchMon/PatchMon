package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/hibiken/asynq"
)

// DashboardHandler handles dashboard routes.
type DashboardHandler struct {
	clientWindow func(ctx context.Context, hostID string) map[string]interface{}
	dashboard    *store.DashboardStore
	hosts        *store.HostsStore
	packages     *store.PackagesStore
	users        *store.UsersStore
	docker       *store.DockerStore
	activity     *store.AgentActivityStore
	inspector    *asynq.Inspector
	agents       connectedAgents
	reboots      *RebootAvailability
	policies     database.DBProvider
}

// WithPolicies adds the host-down threshold a policy sets to the hosts list and host detail.
func (h *DashboardHandler) WithPolicies(d database.DBProvider) *DashboardHandler {
	h.policies = d
	return h
}

func (h *DashboardHandler) annotateHostDown(ctx context.Context, items ...map[string]interface{}) {
	if h.policies == nil || len(items) == 0 || clientscope.IsClient(ctx) {
		return
	}
	ids := make([]string, 0, len(items))
	for _, m := range items {
		if id, _ := m["id"].(string); id != "" {
			ids = append(ids, id)
		}
	}
	reporting, err := policy.ReportingFor(ctx, h.policies.DB(ctx).Queries, ids)
	if err != nil {
		slog.Warn("hosts: host-down thresholds not read", "error", err)
		return
	}
	for _, m := range items {
		id, _ := m["id"].(string)
		if own := reporting.For(id).HostDownThresholdSeconds; own != nil {
			m["host_down_threshold_seconds"] = *own
		}
	}
}

// WithRebootAvailability adds the caller's reboot availability to the hosts list and host detail.
func (h *DashboardHandler) WithRebootAvailability(a *RebootAvailability) *DashboardHandler {
	h.reboots = a
	return h
}

func annotateRebootItems(v *rebootView, items []map[string]interface{}) {
	for _, m := range items {
		apiID, _ := m["api_id"].(string)
		osType, _ := m["os_type"].(string)
		var perms []byte
		switch p := m["agent_permissions"].(type) {
		case models.JSON:
			perms = p
		case []byte:
			perms = p
		}
		v.annotate(m, apiID, perms, osType)
	}
}

// unknownToClients answers null, not false, for features a client user has no page for.
func unknownToClients(ctx context.Context, items ...map[string]interface{}) {
	if !clientscope.IsClient(ctx) {
		return
	}
	for _, m := range items {
		m["docker_enabled"], m["compliance_enabled"], m["compliance_on_demand_only"] = nil, nil, nil
	}
}

func itemAPIIDs(items []map[string]interface{}) []string {
	ids := make([]string, 0, len(items))
	for _, m := range items {
		if id, _ := m["api_id"].(string); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

type connectedAgents interface {
	GetConnectedApiIDs(scope string) []string
}

type agentConnection interface {
	Get(apiID string) agentregistry.ConnectionInfo
}

func attachConnection(detail map[string]interface{}, agents connectedAgents, scope string) {
	src, ok := agents.(agentConnection)
	if !ok {
		return
	}
	apiID, _ := detail["api_id"].(string)
	if apiID == "" {
		return
	}
	info := src.Get(apiID)
	if info.Scope != scope {
		info = agentregistry.ConnectionInfo{}
	}
	detail["ws_status"] = toWSStatusResponse(info)
}

// WithConnectedAgents sets the source of live agent connections used by the
// Connection and Reporting filters.
func (h *DashboardHandler) WithConnectedAgents(a connectedAgents) *DashboardHandler {
	h.agents = a
	return h
}

func (h *DashboardHandler) attachConnectedAgents(r *http.Request, p *store.HostsListParams, facetColumn string) {
	if p.Connection == "" && p.Reporting == "" && facetColumn != "connection" && facetColumn != "reporting" {
		return
	}
	p.ConnectedAPIIDs = []string{}
	if h.agents != nil {
		p.ConnectedAPIIDs = h.agents.GetConnectedApiIDs(hostctx.TenantHostKey(r.Context()))
	}
}

// WithClientWindow shows client users the maintenance window they keep to on a host.
func (h *DashboardHandler) WithClientWindow(p *PatchingHandler) {
	h.clientWindow = p.ClientWindow
}

// NewDashboardHandler creates a new dashboard handler.
func NewDashboardHandler(dashboard *store.DashboardStore, hosts *store.HostsStore, packages *store.PackagesStore, users *store.UsersStore, docker *store.DockerStore, activity *store.AgentActivityStore, inspector *asynq.Inspector) *DashboardHandler {
	return &DashboardHandler{dashboard: dashboard, hosts: hosts, packages: packages, users: users, docker: docker, activity: activity, inspector: inspector}
}

// Stats handles GET /dashboard/stats.
func (h *DashboardHandler) Stats(w http.ResponseWriter, r *http.Request) {
	stats, err := h.dashboard.GetStats(r.Context())
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load dashboard stats")
		return
	}
	JSON(w, http.StatusOK, stats)
}

// NavigationStats handles GET /dashboard/navigation-stats.
func (h *DashboardHandler) NavigationStats(w http.ResponseWriter, r *http.Request) {
	stats, err := h.dashboard.GetNavigationStats(r.Context())
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load navigation stats")
		return
	}
	JSON(w, http.StatusOK, stats)
}

// HostFilterOptions handles GET /dashboard/host-filter-options.
func (h *DashboardHandler) HostFilterOptions(w http.ResponseWriter, r *http.Request) {
	options, err := h.dashboard.GetHostFilterOptions(r.Context())
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load host filter options")
		return
	}
	JSON(w, http.StatusOK, options)
}

// hostsListAPIPageLimit is the per-page cap enforced on caller-supplied
// `limit` values via the public HTTP API. The store's broader
// HostsListMaxLimit (5000) is only reachable by trusted internal callers
// (the legacy unwrapped path and the notification report renderer).
const hostsListAPIPageLimit = 500

const (
	maxSelectedHostIDsQueryLength = 20000
	maxSelectedHostIDs            = 1000
)

func parseCSVQuery(value string, maxItems int) ([]string, bool) {
	if value == "" {
		return []string{}, false
	}
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			if _, ok := seen[trimmed]; ok {
				continue
			}
			if len(out) >= maxItems {
				return nil, true
			}
			seen[trimmed] = struct{}{}
			out = append(out, trimmed)
		}
	}
	return out, false
}

func validHostsListFilter(filter string) bool {
	switch filter {
	case "", "needsUpdates", "inactive", "upToDate", "awaitingData", "stale", "selected", "offline":
		return true
	default:
		return false
	}
}

// Hosts handles GET /dashboard/hosts.
//
// Supports server-side pagination via `limit` (default 100, max 500),
// `offset` (default 0), `sort` (whitelisted: last_update, friendly_name,
// hostname, os_type, status), `order` (asc|desc). `lastPatch=true` adds
// last_patched_at and last_patch_run to each host.
//
// Backwards compat: when no `limit` param is sent, the response shape
// stays the legacy bare-array form so older frontend builds keep
// working — and we pass HostsListMaxLimit (5000) to the store so the
// "show me everything" use case is preserved at typical fleet sizes.
// Newer callers that pass `limit` get the wrapped shape
// `{items, total, limit, offset}` and can render a pager.
func (h *DashboardHandler) Hosts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limitRaw := q.Get("limit")
	if q.Get("filter") == "offline" && limitRaw != "" {
		Error(w, http.StatusBadRequest, "offline filter is not supported with server-side pagination")
		return
	}
	params, ok := hostsListParamsFromQuery(w, q)
	if !ok {
		return
	}
	h.attachConnectedAgents(r, &params, "")
	params.Offset = clampOffset(parseIntQuery(r, "offset", 0))
	if limitRaw == "" {
		// Legacy "give me everything" path — bare-array response, store
		// uses its broader cap so 1k-host fleets keep working.
		params.Limit = store.HostsListMaxLimit
	} else {
		// Caller asked for a specific page — enforce the smaller API cap
		// to keep payloads honest; default 100 if the value is junk.
		params.Limit = parseIntQuery(r, "limit", 100)
		if params.Limit > hostsListAPIPageLimit {
			params.Limit = hostsListAPIPageLimit
		}
	}
	rows, notes, err := h.dashboard.HostListSize(r.Context(), params.Limit)
	place := placeToRead(w, r, readHostRow*rows+readTextBytes*notes, err)
	if place == nil {
		return
	}
	defer place.done()
	res, err := h.dashboard.GetHostsWithCounts(r.Context(), params)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load hosts")
		return
	}
	if res == nil {
		res = &store.HostsListResult{Items: []map[string]interface{}{}}
	}
	if h.reboots != nil {
		annotateRebootItems(h.reboots.view(r, itemAPIIDs(res.Items)), res.Items)
	}
	h.annotateHostDown(r.Context(), res.Items...)
	unknownToClients(r.Context(), res.Items...)
	if limitRaw == "" {
		// Legacy unwrapped shape — the bare array.
		place.json(res.Items)
		return
	}
	place.json(res)
}

// hostsListParamsFromQuery parses the parameters shared by the hosts list and
// its facets; on a bad parameter it writes the 400 itself and returns false.
func hostsListParamsFromQuery(w http.ResponseWriter, q url.Values) (store.HostsListParams, bool) {
	search := truncateUTF8(q.Get("search"), 200)
	if !utf8.ValidString(search) {
		Error(w, http.StatusBadRequest, "Invalid search text")
		return store.HostsListParams{}, false
	}
	filter := q.Get("filter")
	if !validHostsListFilter(filter) {
		Error(w, http.StatusBadRequest, "Unsupported host filter")
		return store.HostsListParams{}, false
	}
	sortKey := q.Get("sort")
	if _, ok := store.HostsListSortKey(sortKey); !ok {
		Error(w, http.StatusBadRequest, "Unsupported sort field")
		return store.HostsListParams{}, false
	}
	order := strings.ToLower(q.Get("order"))
	if order != "" && order != "asc" && order != "desc" {
		Error(w, http.StatusBadRequest, "Unsupported sort order")
		return store.HostsListParams{}, false
	}
	selectedIDs := []string{}
	if filter == "selected" {
		selectedRaw := q.Get("selected")
		if len(selectedRaw) > maxSelectedHostIDsQueryLength {
			Error(w, http.StatusBadRequest, "selected query is too large")
			return store.HostsListParams{}, false
		}
		ids, tooMany := parseCSVQuery(selectedRaw, maxSelectedHostIDs)
		if tooMany {
			Error(w, http.StatusBadRequest, "too many selected hosts requested")
			return store.HostsListParams{}, false
		}
		selectedIDs = ids
	}
	columns, err := parseHostColumnFilters(q)
	if err != nil {
		Error(w, http.StatusBadRequest, "Unsupported column filter")
		return store.HostsListParams{}, false
	}
	connection, ok := liveFilterValue(q.Get("connection"), "connected", "offline")
	if !ok {
		Error(w, http.StatusBadRequest, "Unsupported connection filter")
		return store.HostsListParams{}, false
	}
	reporting, ok := liveFilterValue(q.Get("reporting"), "reporting", "overdue", "stale", "awaiting")
	if !ok {
		Error(w, http.StatusBadRequest, "Unsupported reporting filter")
		return store.HostsListParams{}, false
	}
	guestKind, ok := liveFilterValue(q.Get("guest_kind"), "vm", "container", "none")
	if !ok {
		Error(w, http.StatusBadRequest, "Unsupported guest kind filter")
		return store.HostsListParams{}, false
	}
	node := q.Get("hypervisor")
	if len(node) > hostColumnFilterMaxValueLen || !utf8.ValidString(node) || strings.ContainsRune(node, 0) {
		Error(w, http.StatusBadRequest, "Unsupported hypervisor filter")
		return store.HostsListParams{}, false
	}
	return store.HostsListParams{
		Search:      search,
		Group:       q.Get("group"),
		Status:      q.Get("status"),
		OS:          q.Get("os"),
		OSVersion:   q.Get("osVersion"),
		Filter:      filter,
		SelectedIDs: selectedIDs,
		RebootOnly:  q.Get("reboot") == "true",
		HideStale:   q.Get("hideStale") == "true",
		LastPatch:   q.Get("lastPatch") == "true",
		Columns:     columns,
		Connection:  connection,
		Reporting:   reporting,
		Hypervisor:  node,
		GuestKind:   guestKind,
		Sort:        sortKey,
		Order:       order,
	}, true
}

func liveFilterValue(v string, allowed ...string) (string, bool) {
	if v == "" || v == "all" {
		return "", true
	}
	for _, a := range allowed {
		if v == a {
			return v, true
		}
	}
	return "", false
}

// HostCounts handles GET /dashboard/host-counts.
//
// Returns cheap counter values for the sidebar / navbar widgets so they
// don't need to download the full host list. Computed off the `hosts`
// table only — sub-millisecond at any realistic fleet size.
func (h *DashboardHandler) HostCounts(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	updateIntervalMinutes := h.dashboard.UpdateIntervalMinutesOrDefault(r.Context())
	staleThreshold := now.Add(-time.Duration(updateIntervalMinutes*2) * time.Minute)
	downThreshold := now.Add(-time.Duration(updateIntervalMinutes*3) * time.Minute)

	counts, err := h.dashboard.GetHostCounts(r.Context(), staleThreshold, downThreshold)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load host counts")
		return
	}
	JSON(w, http.StatusOK, counts)
}

func (h *DashboardHandler) placeForPage(w http.ResponseWriter, r *http.Request, hostID string, withDocker bool) *readPlace {
	n, err := h.hosts.ReadSize(r.Context(), hostID)
	size := readJSONCopies*n.InventoryBytes + readPackageRow*n.Packages
	if withDocker && err == nil {
		docker, dockerErr := h.docker.HostReadSize(r.Context(), hostID)
		size, err = size+dockerDetailSize(docker), dockerErr
	}
	return placeToRead(w, r, size, err)
}

// HostDetail handles GET /dashboard/hosts/:hostId.
func (h *DashboardHandler) HostDetail(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	limit := parseIntQuery(r, "limit", 10)
	if limit > 100 {
		limit = 100
	}
	offset := clampOffset(parseIntQuery(r, "offset", 0))
	include := r.URL.Query().Get("include")

	withDocker := include == "docker" && h.docker != nil && !clientscope.IsClient(r.Context())
	place := h.placeForPage(w, r, hostID, withDocker)
	if place == nil {
		return
	}
	defer place.done()
	detail, err := h.dashboard.GetHostDetail(r.Context(), hostID, limit, offset)
	if err != nil || detail == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	if h.reboots != nil {
		annotateRebootItems(h.reboots.view(r, itemAPIIDs([]map[string]interface{}{detail})), []map[string]interface{}{detail})
	}
	attachConnection(detail, h.agents, hostctx.TenantHostKey(r.Context()))
	h.annotateHostDown(r.Context(), detail)
	unknownToClients(r.Context(), detail)
	if h.clientWindow != nil {
		if window := h.clientWindow(r.Context(), hostID); window != nil {
			detail["maintenance_window"] = window
		}
	}

	// Include Docker data when requested (matches Node dashboard API)
	if withDocker {
		dockerDetail, err := h.docker.GetHostDockerDetail(r.Context(), hostID)
		if err == nil && dockerDetail != nil {
			containers := make([]map[string]interface{}, len(dockerDetail.Containers))
			for i, c := range dockerDetail.Containers {
				containers[i] = map[string]interface{}{
					"id": c.ID, "host_id": c.HostID, "container_id": c.ContainerID,
					"name": c.Name, "image_id": c.ImageID, "image_name": c.ImageName,
					"image_tag": c.ImageTag, "status": c.Status, "state": c.State,
					"ports": c.Ports, "labels": c.Labels,
					"created_at": c.CreatedAt, "started_at": c.StartedAt,
					"updated_at": c.UpdatedAt, "last_checked": c.LastChecked,
					"image_stale": c.ImageStale, "restart_count": c.RestartCount, "image_digest": c.ImageDigest,
					"update_status": c.UpdateStatus,
				}
				if c.ImageTag != "" {
					containers[i]["image"] = c.ImageName + ":" + c.ImageTag
				} else {
					containers[i]["image"] = c.ImageName
				}
			}

			images := make([]map[string]interface{}, len(dockerDetail.Images))
			for i, img := range dockerDetail.Images {
				images[i] = map[string]interface{}{
					"id": img.ID, "repository": img.Repository, "tag": img.Tag,
					"image_id": img.ImageID, "digest": img.Digest, "size_bytes": img.SizeBytes,
					"source": img.Source, "created_at": img.CreatedAt,
					"last_checked": img.LastChecked, "updated_at": img.UpdatedAt,
					"update_status": img.UpdateStatus, "update_check": img.UpdateCheck,
					"hasUpdates": img.HasUpdates, "containers_needing_recreate": img.ContainersNeedingRecreate,
				}
				if img.SizeBytes != nil {
					images[i]["size"] = formatBytes(*img.SizeBytes)
				} else {
					images[i]["size"] = nil
				}
			}

			volumes := make([]map[string]interface{}, len(dockerDetail.Volumes))
			for i, v := range dockerDetail.Volumes {
				volumes[i] = map[string]interface{}{
					"id": v.ID, "host_id": v.HostID, "volume_id": v.VolumeID,
					"name": v.Name, "driver": v.Driver, "mountpoint": v.Mountpoint,
					"renderer": v.Renderer, "scope": v.Scope, "labels": v.Labels,
					"options": v.Options, "size_bytes": v.SizeBytes, "ref_count": v.RefCount,
					"created_at": v.CreatedAt, "updated_at": v.UpdatedAt, "last_checked": v.LastChecked,
				}
			}

			networks := make([]map[string]interface{}, len(dockerDetail.Networks))
			for i, n := range dockerDetail.Networks {
				networks[i] = map[string]interface{}{
					"id": n.ID, "host_id": n.HostID, "network_id": n.NetworkID,
					"name": n.Name, "driver": n.Driver, "scope": n.Scope,
					"ipv6_enabled": n.IPv6Enabled, "internal": n.Internal,
					"attachable": n.Attachable, "ingress": n.Ingress,
					"config_only": n.ConfigOnly, "labels": n.Labels, "ipam": n.IPAM,
					"container_count": n.ContainerCount,
					"created_at":      n.CreatedAt, "updated_at": n.UpdatedAt, "last_checked": n.LastChecked,
				}
			}

			running := 0
			if rc, ok := dockerDetail.Stats["runningContainers"]; ok {
				if n, ok := rc.(int); ok {
					running = n
				}
			}
			detail["docker"] = map[string]interface{}{
				"containers": containers,
				"images":     images,
				"volumes":    volumes,
				"networks":   networks,
				"stats": map[string]interface{}{
					"total_containers":   len(dockerDetail.Containers),
					"running_containers": running,
					"total_images":       len(dockerDetail.Images),
					"total_volumes":      len(dockerDetail.Volumes),
					"total_networks":     len(dockerDetail.Networks),
				},
			}
		}
	}

	place.json(detail)
}

// formatBytes formats bytes as human-readable string (e.g. "1.5 GB").
func formatBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}

// Packages handles GET /dashboard/packages.
func (h *DashboardHandler) Packages(w http.ResponseWriter, r *http.Request) {
	rows, err := h.packages.CountNeedingUpdates(r.Context())
	place := placeToRead(w, r, readListRow*rows, err)
	if place == nil {
		return
	}
	defer place.done()
	pkgs, err := h.dashboard.GetPackagesWithHosts(r.Context())
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load packages")
		return
	}
	place.json(pkgs)
}

// PackageTrends handles GET /dashboard/package-trends.
func (h *DashboardHandler) PackageTrends(w http.ResponseWriter, r *http.Request) {
	days := parseIntQuery(r, "days", 30)
	hostID := r.URL.Query().Get("hostId")
	data, err := h.dashboard.GetPackageTrends(r.Context(), days, hostID)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load package trends")
		return
	}
	JSON(w, http.StatusOK, data)
}

// RecentUsers handles GET /dashboard/recent-users.
func (h *DashboardHandler) RecentUsers(w http.ResponseWriter, r *http.Request) {
	users, err := h.dashboard.GetRecentUsers(r.Context(), 5)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load recent users")
		return
	}
	JSON(w, http.StatusOK, users)
}

// RecentCollection handles GET /dashboard/recent-collection.
func (h *DashboardHandler) RecentCollection(w http.ResponseWriter, r *http.Request) {
	hosts, err := h.dashboard.GetRecentCollection(r.Context(), 5)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load recent collection")
		return
	}
	JSON(w, http.StatusOK, hosts)
}

// HostQueue handles GET /dashboard/hosts/:hostId/queue.
// Returns queue stats and job history for the host (matches Node backend shape for frontend).
func (h *DashboardHandler) HostQueue(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	limit := parseIntQuery(r, "limit", 20)
	if limit > 100 {
		limit = 100
	}

	host, err := h.hosts.GetByID(r.Context(), hostID)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}

	// Build response matching Node: { success: true, data: { hostId, apiId, friendlyName, waiting, active, delayed, failed, jobHistory } }
	data := map[string]interface{}{
		"hostId":       hostID,
		"apiId":        host.ApiID,
		"friendlyName": host.FriendlyName,
		"waiting":      0,
		"active":       0,
		"delayed":      0,
		"failed":       0,
		"jobHistory":   []queue.HostJobRow{},
	}

	if h.inspector != nil {
		queueData, err := queue.GetHostJobs(r.Context(), h.inspector, hostID, host.ApiID, limit)
		if err == nil {
			data["waiting"] = queueData.Waiting
			data["active"] = queueData.Active
			data["delayed"] = queueData.Delayed
			data["failed"] = queueData.Failed
			data["jobHistory"] = queueData.JobHistory
		}
	}

	// Merge with DB job_history (exclude live job IDs already in data)
	dbRows, _ := h.dashboard.GetJobHistoryByApiID(r.Context(), host.ApiID, limit)
	recorded := make(map[string]bool, len(dbRows))
	for _, dbRow := range dbRows {
		recorded[dbRow.JobID] = true
	}
	liveIDs := make(map[string]bool)
	if hist, ok := data["jobHistory"].([]queue.HostJobRow); ok {
		hist = slices.DeleteFunc(hist, func(j queue.HostJobRow) bool { return recorded[j.JobID] && !liveStateCounts(j) })
		data["jobHistory"] = hist
		for _, j := range hist {
			liveIDs[j.JobID] = true
		}
	}
	for _, dbRow := range dbRows {
		if liveIDs[dbRow.JobID] {
			continue
		}
		liveIDs[dbRow.JobID] = true
		createdAt := dbRow.CreatedAt.Time
		updatedAt := dbRow.UpdatedAt.Time
		var completedAt *time.Time
		if dbRow.CompletedAt.Valid {
			t := dbRow.CompletedAt.Time
			completedAt = &t
		}
		var errMsg *string
		if dbRow.ErrorMessage != nil {
			errMsg = dbRow.ErrorMessage
		}
		var output interface{}
		if len(dbRow.Output) > 0 {
			_ = json.Unmarshal(dbRow.Output, &output)
		}
		jobRow := queue.HostJobRow{
			ID:            dbRow.ID,
			JobID:         dbRow.JobID,
			JobName:       dbRow.JobName,
			QueueName:     &dbRow.QueueName,
			Status:        dbRow.Status,
			AttemptNumber: int(dbRow.AttemptNumber),
			ErrorMessage:  errMsg,
			Output:        output,
			CreatedAt:     &createdAt,
			UpdatedAt:     &updatedAt,
			CompletedAt:   completedAt,
		}
		data["jobHistory"] = append(data["jobHistory"].([]queue.HostJobRow), jobRow)
	}

	// Trim to limit
	if hist, ok := data["jobHistory"].([]queue.HostJobRow); ok && len(hist) > limit {
		data["jobHistory"] = hist[:limit]
	}

	JSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"data":    data,
	})
}

// activityItem is the wire shape returned by HostActivity for each merged
// row. Combines Agent Activity (update_history) rows with live asynq jobs
// for a unified per-host timeline.
type activityItem struct {
	Kind               string                `json:"kind"`
	ID                 string                `json:"id"`
	OccurredAt         time.Time             `json:"occurred_at"`
	Type               string                `json:"type"`
	JobID              *string               `json:"job_id,omitempty"`
	JobName            *string               `json:"job_name,omitempty"`
	QueueName          *string               `json:"queue_name,omitempty"`
	SectionsSent       []string              `json:"sections_sent"`
	SectionsUnchanged  []string              `json:"sections_unchanged"`
	PayloadSizeKb      *float64              `json:"payload_size_kb,omitempty"`
	ServerProcessingMs *float64              `json:"server_processing_ms,omitempty"`
	AgentExecutionMs   *int                  `json:"agent_execution_ms,omitempty"`
	AttemptNumber      *int                  `json:"attempt_number,omitempty"`
	Status             string                `json:"status"`
	ErrorMessage       *string               `json:"error_message,omitempty"`
	PackagesCount      *int                  `json:"packages_count,omitempty"`
	SecurityCount      *int                  `json:"security_count,omitempty"`
	CompletedAt        *time.Time            `json:"completed_at,omitempty"`
	Output             *string               `json:"output,omitempty"`
	Reboot             *store.ActivityReboot `json:"reboot,omitempty"`
}

// HostActivity handles GET /dashboard/hosts/:hostId/activity. Returns the
// unified Agent Activity feed plus the four queue stat counts (waiting,
// active, delayed, failed) above the table.
//
// Query params:
//
//	direction: "" (all) | "in" (reports) | "out" (jobs and reboots)
//	type:      comma-separated report-type / job-name filter; "reboot" selects reboots
//	status:    comma-separated status filter
//	since:     RFC3339 timestamp; rows older than this are excluded
//	search:    case-insensitive ILIKE match on error_message and job output
//	limit:     default 50, max 500
//	offset:    default 0
func (h *DashboardHandler) HostActivity(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	limit := parseIntQuery(r, "limit", 50)
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	offset := clampOffset(parseIntQuery(r, "offset", 0))
	direction := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("direction")))
	typesFilter := splitCSV(r.URL.Query().Get("type"))
	statusFilter := splitCSV(r.URL.Query().Get("status"))
	search := strings.TrimSpace(r.URL.Query().Get("search"))
	var sinceTs *time.Time
	if v := strings.TrimSpace(r.URL.Query().Get("since")); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			sinceTs = &t
		}
	}

	host, err := h.hosts.GetByID(r.Context(), hostID)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}

	// Stats block: same data the existing HostQueue endpoint returned, kept
	// verbatim so the migrated UI can re-use the existing stat-card design.
	stats := map[string]int{"waiting": 0, "active": 0, "delayed": 0, "failed": 0}
	var liveJobs []queue.HostJobRow
	if h.inspector != nil {
		queueData, qerr := queue.GetHostJobs(r.Context(), h.inspector, hostID, host.ApiID, limit)
		if qerr == nil && queueData != nil {
			stats["waiting"] = queueData.Waiting
			stats["active"] = queueData.Active
			stats["delayed"] = queueData.Delayed
			stats["failed"] = queueData.Failed
			liveJobs = queueData.JobHistory
		}
	}

	if direction != "in" && direction != "out" {
		direction = ""
	}

	// Capacity is derived from what the queue actually returned, NOT from the
	// caller's `limit`. Two reasons: pre-sizing to `limit` over-allocates
	// whenever fewer rows exist, and sizing an allocation from a request
	// parameter is the shape CodeQL's go/uncontrolled-allocation-size flags.
	// `limit` is already clamped to 1..500 above, so the old line was bounded
	// and not actually exploitable, but sizing from real data is both more
	// accurate and unambiguously safe.
	items := make([]activityItem, 0, len(liveJobs))
	liveByJobID := make(map[string]queue.HostJobRow, len(liveJobs))
	for _, j := range liveJobs {
		if j.JobID != "" {
			liveByJobID[j.JobID] = j
		}
	}

	place := placeToRead(w, r, readActivityRow*int64(limit), nil)
	if place == nil {
		return
	}
	defer place.done()
	rows, total, err := h.activity.List(r.Context(), store.ListAgentActivityParams{
		HostID:    hostID,
		Direction: direction,
		Types:     typesFilter,
		Statuses:  statusFilter,
		Search:    search,
		Since:     sinceTs,
		Limit:     limit,
		Offset:    offset,
	})
	if err != nil {
		slog.Error("agent activity list failed", "host_id", hostID, "error", err)
		Error(w, http.StatusInternalServerError, "Failed to load agent activity")
		return
	}

	for _, row := range rows {
		item := activityItemFromStore(row)
		if row.Kind == "job" && row.JobID != nil {
			if live, ok := liveByJobID[*row.JobID]; ok && liveStateCounts(live) {
				applyLiveJobState(&item, live)
			}
		}
		items = append(items, item)
	}

	place.json(map[string]interface{}{
		"hostId":       hostID,
		"apiId":        host.ApiID,
		"friendlyName": host.FriendlyName,
		"stats":        stats,
		"items":        items,
		"total":        total,
	})
}

func splitCSV(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// liveStateCounts is false for a job the queue has finished with: an install is only sent by then, and its history row
// has the outcome the agent reported.
func liveStateCounts(live queue.HostJobRow) bool { return live.Status != "completed" }

func applyLiveJobState(item *activityItem, live queue.HostJobRow) {
	item.Status = live.Status
	attempt := live.AttemptNumber
	item.AttemptNumber = &attempt
	item.ErrorMessage = live.ErrorMessage
	item.QueueName = live.QueueName
	item.CompletedAt = live.CompletedAt
	if live.Output != nil {
		if s, ok := live.Output.(string); ok {
			item.Output = &s
		}
	}
}

func activityItemFromStore(r store.AgentActivityRow) activityItem {
	return activityItem{
		Kind:               r.Kind,
		ID:                 r.ID,
		OccurredAt:         r.OccurredAt,
		Type:               r.Type,
		JobID:              r.JobID,
		JobName:            r.JobName,
		QueueName:          r.QueueName,
		SectionsSent:       r.SectionsSent,
		SectionsUnchanged:  r.SectionsUnchanged,
		PayloadSizeKb:      r.PayloadSizeKb,
		ServerProcessingMs: r.ServerProcessingMs,
		AgentExecutionMs:   r.AgentExecutionMs,
		AttemptNumber:      r.AttemptNumber,
		Status:             r.Status,
		ErrorMessage:       r.ErrorMessage,
		PackagesCount:      r.PackagesCount,
		SecurityCount:      r.SecurityCount,
		CompletedAt:        r.CompletedAt,
		Output:             r.Output,
		Reboot:             r.Reboot,
	}
}
