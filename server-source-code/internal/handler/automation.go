package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/hibiken/asynq"
	"github.com/robfig/cron/v3"
)

// AutomationHandler handles automation routes.
type AutomationHandler struct {
	inspector   *asynq.Inspector
	queueClient *asynq.Client
	registry    *agentregistry.Registry
	settings    *store.SettingsStore
	alertConfig *store.AlertConfigStore
	cfg         *config.Config
}

// WithConfig wires the process config.
func (h *AutomationHandler) WithConfig(cfg *config.Config) *AutomationHandler {
	h.cfg = cfg
	return h
}

// adminModeGuard returns true (and writes a 403) under ADMIN_MODE and in a workspace.
// Queue totals are process-wide, so they are not shown per context.
func (h *AutomationHandler) adminModeGuard(w http.ResponseWriter, r *http.Request) bool {
	if h.cfg != nil && h.cfg.AdminMode || inWorkspace(r.Context()) {
		Error(w, http.StatusForbidden, "Automation is not available in managed mode")
		return true
	}
	return false
}

// NewAutomationHandler creates a new automation handler.
func NewAutomationHandler(
	inspector *asynq.Inspector,
	queueClient *asynq.Client,
	registry *agentregistry.Registry,
	settings *store.SettingsStore,
	alertConfig *store.AlertConfigStore,
) *AutomationHandler {
	return &AutomationHandler{
		inspector:   inspector,
		queueClient: queueClient,
		registry:    registry,
		settings:    settings,
		alertConfig: alertConfig,
	}
}

// QueueStats matches frontend expected shape.
type QueueStats struct {
	Waiting   int `json:"waiting"`
	Active    int `json:"active"`
	Delayed   int `json:"delayed"`
	Failed    int `json:"failed"`
	Completed int `json:"completed"`
}

// getQueueStats returns stats for a queue; returns zero stats if queue doesn't exist.
func (h *AutomationHandler) getQueueStats(queueName string) QueueStats {
	if h.inspector == nil {
		return QueueStats{}
	}
	info, err := h.inspector.GetQueueInfo(queueName)
	if err != nil {
		return QueueStats{}
	}
	return QueueStats{
		Waiting:   info.Pending,
		Active:    info.Active,
		Delayed:   info.Scheduled,
		Failed:    info.Retry,
		Completed: info.Completed,
	}
}

// completedPageSize bounds the single page read to find the newest completion.
const completedPageSize = 100

// latestCompletedTask returns the most recently completed task on a queue, or
// nil if there are none.
//
// Asynq keeps completed tasks in a sorted set scored by retention expiry and
// ListCompletedTasks returns them in ascending score order, so the first page
// holds the OLDEST retained completion, not the newest. Reading page one made
// "Last Run" freeze at whatever completed first and stay there until retention
// evicted it, while the total-runs counter kept climbing.
func (h *AutomationHandler) latestCompletedTask(queueName string) *asynq.TaskInfo {
	info, err := h.inspector.GetQueueInfo(queueName)
	if err != nil || info.Completed == 0 {
		return nil
	}

	lastPage := lastCompletedPage(info.Completed, completedPageSize)
	tasks, err := h.inspector.ListCompletedTasks(queueName,
		asynq.PageSize(completedPageSize), asynq.Page(lastPage))
	if err != nil {
		return nil
	}
	if len(tasks) == 0 && lastPage > 1 {
		// The set shrank between the count and the read; fall back to page one
		// rather than reporting "never run".
		tasks, err = h.inspector.ListCompletedTasks(queueName, asynq.PageSize(completedPageSize))
		if err != nil {
			return nil
		}
	}
	if len(tasks) == 0 {
		return nil
	}

	return newestByCompletedAt(tasks)
}

// lastCompletedPage returns the 1-based page holding the highest-scored
// entries for a set of the given size.
func lastCompletedPage(completed, pageSize int) int {
	if completed <= 0 || pageSize <= 0 {
		return 1
	}
	return (completed + pageSize - 1) / pageSize
}

// newestByCompletedAt picks the latest completion from a page. The set is
// scored by expiry rather than completion time, so tasks carrying different
// retentions can interleave and position alone is not enough.
func newestByCompletedAt(tasks []*asynq.TaskInfo) *asynq.TaskInfo {
	var newest *asynq.TaskInfo
	for _, t := range tasks {
		if t == nil {
			continue
		}
		if newest == nil || t.CompletedAt.After(newest.CompletedAt) {
			newest = t
		}
	}
	return newest
}

// getQueueLastRunInfo returns lastRun, lastRunTs, and status from Asynq/Redis for a queue.
// Checks completed, active, retry, and archived tasks to reflect exact queue state.
func (h *AutomationHandler) getQueueLastRunInfo(queueName string) (lastRun string, lastRunTs int64, status string) {
	if h.inspector == nil {
		return "Never", 0, "Never run"
	}

	// 1. Completed tasks - only present when Retention is set
	if t := h.latestCompletedTask(queueName); t != nil {
		lastRunTs = t.CompletedAt.UnixMilli()
		lastRun = t.CompletedAt.UTC().Format("1/2/2006, 3:04:05 PM UTC")
		if t.LastErr != "" && !queue.IsRetryLaterError(t.LastErr) {
			status = "Failed"
		} else {
			status = "Success"
		}
		return lastRun, lastRunTs, status
	}

	// 2. Active tasks (currently running)
	if tasks, err := h.inspector.ListActiveTasks(queueName); err == nil && len(tasks) > 0 {
		status = "Running"
		lastRun = "Running now"
		lastRunTs = time.Now().UnixMilli()
		return lastRun, lastRunTs, status
	}

	// 3. Retry tasks (failed, awaiting retry)
	if tasks, err := h.inspector.ListRetryTasks(queueName); err == nil && len(tasks) > 0 {
		t := tasks[0] // most recent
		status = "Retrying"
		if t.LastFailedAt.After(time.Time{}) {
			lastRunTs = t.LastFailedAt.UnixMilli()
			lastRun = t.LastFailedAt.UTC().Format("1/2/2006, 3:04:05 PM UTC")
		} else {
			lastRun = "Last run failed (retrying)"
		}
		return lastRun, lastRunTs, status
	}

	// 4. Archived tasks (exhausted retries)
	if tasks, err := h.inspector.ListArchivedTasks(queueName, asynq.PageSize(1)); err == nil && len(tasks) > 0 {
		t := tasks[0]
		status = "Archived"
		if t.LastFailedAt.After(time.Time{}) {
			lastRunTs = t.LastFailedAt.UnixMilli()
			lastRun = t.LastFailedAt.UTC().Format("1/2/2006, 3:04:05 PM UTC")
		} else {
			lastRun = "Last run failed"
		}
		return lastRun, lastRunTs, status
	}

	return "Never", 0, "Never run"
}

// cronSpecs returns the schedule of each queue as the running scheduler registered it.
func (h *AutomationHandler) cronSpecs() map[string]string {
	specs := make(map[string]string)
	if h.inspector == nil {
		return specs
	}
	entries, err := h.inspector.SchedulerEntries()
	if err != nil {
		slog.Warn("automation: the schedules could not be read", "error", err)
	}
	for _, e := range entries {
		for _, o := range e.Opts {
			if q, ok := o.Value().(string); ok && o.Type() == asynq.QueueOpt {
				specs[q] = e.Spec
			}
		}
	}
	return specs
}

// nextRunTs is when the schedule runs next, in Unix milliseconds, or 0 when it is not known. The scheduler runs on UTC.
func nextRunTs(spec string, now time.Time) int64 {
	schedule, err := cron.ParseStandard(spec)
	if err != nil {
		return 0
	}
	return schedule.Next(now.UTC()).UnixMilli()
}

// scheduleText names an interval that can be set, such as the host status check; the rest keep their text.
func scheduleText(spec, text string) string {
	var n int
	if _, err := fmt.Sscanf(spec, "*/%d * * * *", &n); err == nil {
		if n == 1 {
			return "Every minute"
		}
		return fmt.Sprintf("Every %d minutes", n)
	}
	if _, err := fmt.Sscanf(spec, "0 */%d * * *", &n); err == nil {
		switch n {
		case 1:
			return "Every hour"
		case 24:
			return "Daily at midnight UTC"
		}
		return fmt.Sprintf("Every %d hours", n)
	}
	return text
}

// Overview handles GET /automation/overview.
func (h *AutomationHandler) Overview(w http.ResponseWriter, r *http.Request) {
	if h.adminModeGuard(w, r) {
		return
	}
	queues := []string{
		queue.QueueVersionUpdateCheck,
		queue.QueueSessionCleanup,
		queue.QueueOrphanedRepoCleanup,
		queue.QueueOrphanedPkgCleanup,
		queue.QueueDockerInvCleanup,
		queue.QueueAgentCommands,
		queue.QueueSystemStatistics,
		queue.QueueAlertCleanup,
		queue.QueueHostStatus,
		queue.QueueComplianceScanCleanup,
		queue.QueueSSGUpdateCheck,
	}

	stats := make(map[string]QueueStats)
	var scheduledTasks, runningTasks, failedTasks, totalAutomations int

	for _, q := range queues {
		s := h.getQueueStats(q)
		stats[q] = s
		scheduledTasks += s.Delayed
		runningTasks += s.Active
		failedTasks += s.Failed
		totalAutomations += s.Waiting + s.Active + s.Delayed + s.Failed + s.Completed
	}

	alertsEnabled := true
	if settings, _ := h.settings.GetFirst(r.Context()); settings != nil {
		alertsEnabled = settings.AlertsEnabled
	}
	updateInterval := 60
	if settings, _ := h.settings.GetFirst(r.Context()); settings != nil && settings.UpdateInterval > 0 {
		updateInterval = settings.UpdateInterval
	}

	automationDefs := []struct {
		name        string
		queue       string
		description string
		schedule    string
	}{
		{"Version Update Check", queue.QueueVersionUpdateCheck, "Checks for new PatchMon server and agent releases via DNS", "Daily at midnight UTC"},
		{"Session Cleanup", queue.QueueSessionCleanup, "Cleans up expired user sessions", "Every hour"},
		{"Orphaned Repo Cleanup", queue.QueueOrphanedRepoCleanup, "Removes repositories with no associated hosts", "Daily at 2 AM UTC"},
		{"Orphaned Package Cleanup", queue.QueueOrphanedPkgCleanup, "Removes packages with no associated hosts", "Daily at 3 AM UTC"},
		{"Docker Inventory Cleanup", queue.QueueDockerInvCleanup, "Removes Docker containers and images for non-existent hosts", "Daily at 4 AM UTC"},
		{"Collect Host Statistics", queue.QueueAgentCommands, "Collects package statistics from connected agents only", fmt.Sprintf("Every %d minutes (Agent-driven)", updateInterval)},
		{"System Statistics Collection", queue.QueueSystemStatistics, "Collects aggregated system-wide package statistics", "Every 30 minutes"},
		{"Alert Cleanup", queue.QueueAlertCleanup, "Cleans up old alerts based on retention policies and auto-resolves expired alerts", "Daily at 3 AM UTC"},
		{"Host Status Monitor", queue.QueueHostStatus, "Monitors host status and creates alerts when hosts go offline", "Every 5 minutes"},
		{"Compliance Scan Cleanup", queue.QueueComplianceScanCleanup, "Automatically terminates compliance scans running over 3 hours", "Every hour"},
		{"Patch Run Cleanup", queue.QueuePatchRunCleanup, "Marks patch runs stuck in running state for over PATCH_RUN_STALL_TIMEOUT_MIN minutes, or not dispatched within 24 hours of becoming due, as timed_out, and stores the likely cause of earlier failed runs that have none", "Every 10 minutes"},
		{"Agent Reports Cleanup", queue.QueueAgentReportsCleanup, "Deletes Agent Activity rows older than AGENT_REPORTS_RETENTION_DAYS", "Daily at 2 AM UTC"},
		{"SSG Content Update Check", queue.QueueSSGUpdateCheck, "Checks for outdated SSG compliance content on hosts and queues upgrades", "Daily at 5 AM UTC"},
	}

	specs := h.cronSpecs()
	now := time.Now()
	automations := make([]map[string]interface{}, 0, len(automationDefs))
	for _, def := range automationDefs {
		lastRun, lastRunTs, status := h.getQueueLastRunInfo(def.queue)

		if (def.queue == queue.QueueAlertCleanup || def.queue == queue.QueueHostStatus) && !alertsEnabled {
			status = "Skipped (Disabled)"
		}

		automations = append(automations, map[string]interface{}{
			"name":             def.name,
			"queue":            def.queue,
			"description":      def.description,
			"schedule":         scheduleText(specs[def.queue], def.schedule),
			"nextRunTimestamp": nextRunTs(specs[def.queue], now),
			"lastRun":          lastRun,
			"lastRunTimestamp": lastRunTs,
			"status":           status,
			"stats":            stats[def.queue],
		})
	}

	JSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"data": map[string]interface{}{
			"scheduledTasks":   scheduledTasks,
			"runningTasks":     runningTasks,
			"failedTasks":      failedTasks,
			"totalAutomations": totalAutomations,
			"automations":      automations,
		},
	})
}

// Stats handles GET /automation/stats.
func (h *AutomationHandler) Stats(w http.ResponseWriter, r *http.Request) {
	if h.adminModeGuard(w, r) {
		return
	}
	queues := []string{
		queue.QueueVersionUpdateCheck,
		queue.QueueSessionCleanup,
		queue.QueueOrphanedRepoCleanup,
		queue.QueueOrphanedPkgCleanup,
		queue.QueueDockerInvCleanup,
		queue.QueueAgentCommands,
		queue.QueueSystemStatistics,
		queue.QueueAlertCleanup,
		queue.QueueHostStatus,
		queue.QueueComplianceScanCleanup,
		queue.QueuePatchRunCleanup,
		queue.QueueAgentReportsCleanup,
		queue.QueueSSGUpdateCheck,
	}

	stats := make(map[string]QueueStats)
	for _, q := range queues {
		stats[q] = h.getQueueStats(q)
	}

	JSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"data":    stats,
	})
}

// Jobs handles GET /automation/jobs/:queueName.
func (h *AutomationHandler) Jobs(w http.ResponseWriter, r *http.Request) {
	if h.adminModeGuard(w, r) {
		return
	}
	queueName := chi.URLParam(r, "queueName")
	limit := parseIntQuery(r, "limit", 10)
	if limit > 50 {
		limit = 50
	}

	validQueues := map[string]bool{
		queue.QueueVersionUpdateCheck:    true,
		queue.QueueSessionCleanup:        true,
		queue.QueueOrphanedRepoCleanup:   true,
		queue.QueueOrphanedPkgCleanup:    true,
		queue.QueueDockerInvCleanup:      true,
		queue.QueueAgentCommands:         true,
		queue.QueueSystemStatistics:      true,
		queue.QueueAlertCleanup:          true,
		queue.QueueHostStatus:            true,
		queue.QueueComplianceScanCleanup: true,
		queue.QueuePatchRunCleanup:       true,
		queue.QueueAgentReportsCleanup:   true,
		queue.QueueSSGUpdateCheck:        true,
	}
	if !validQueues[queueName] {
		Error(w, http.StatusBadRequest, "Invalid queue name")
		return
	}

	if h.inspector == nil {
		JSON(w, http.StatusOK, map[string]interface{}{"success": true, "data": []interface{}{}})
		return
	}

	tasks, err := h.inspector.ListCompletedTasks(queueName, asynq.PageSize(limit))
	// A queue exists from its first task on.
	if err != nil && !errors.Is(err, asynq.ErrQueueNotFound) {
		Error(w, http.StatusInternalServerError, "Failed to fetch jobs")
		return
	}

	// Queues are shared across contexts; only list this one's tasks.
	callerHost := hostctx.TenantHostKey(r.Context())
	formatted := make([]map[string]interface{}, 0, len(tasks))
	for _, t := range tasks {
		if !taskBelongsToContext(t.Payload, callerHost) {
			continue
		}
		status := "completed"
		if t.LastErr != "" && !queue.IsRetryLaterError(t.LastErr) {
			status = "failed"
		}
		formatted = append(formatted, map[string]interface{}{
			"id":           t.ID,
			"name":         t.Type,
			"status":       status,
			"data":         nil,
			"failedReason": queue.DisplayTaskError(t.LastErr),
			"finishedOn":   t.CompletedAt.UnixMilli(),
			"createdAt":    t.CompletedAt.UnixMilli(),
			"attemptsMade": t.Retried,
		})
	}

	JSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"data":    formatted,
	})
}

// Trigger handles POST /automation/trigger/:jobType.
func (h *AutomationHandler) Trigger(w http.ResponseWriter, r *http.Request) {
	jobType := chi.URLParam(r, "jobType")

	if h.queueClient == nil {
		Error(w, http.StatusServiceUnavailable, "Queue service unavailable")
		return
	}

	var info *asynq.TaskInfo
	var err error

	host := hostFromRequest(r)
	switch jobType {
	case "version-update":
		var t *asynq.Task
		t, err = queue.NewVersionUpdateCheckTask(host)
		if err == nil {
			info, err = h.queueClient.Enqueue(t)
		}
	case "session-cleanup":
		var t *asynq.Task
		t, err = queue.NewSessionCleanupTask(host)
		if err == nil {
			info, err = h.queueClient.Enqueue(t)
		}
	case "orphaned-repo-cleanup":
		var t *asynq.Task
		t, err = queue.NewOrphanedRepoCleanupTask(host)
		if err == nil {
			info, err = h.queueClient.Enqueue(t)
		}
	case "orphaned-package-cleanup":
		var t *asynq.Task
		t, err = queue.NewOrphanedPkgCleanupTask(host)
		if err == nil {
			info, err = h.queueClient.Enqueue(t)
		}
	case "docker-inventory-cleanup":
		var t *asynq.Task
		t, err = queue.NewDockerInvCleanupTask(host)
		if err == nil {
			info, err = h.queueClient.Enqueue(t)
		}
	case "agent-collection":
		// Scoped to the caller's context: an unscoped fan-out would trigger a
		// collection across every other context's agents on this process.
		apiIds := h.registry.GetConnectedApiIDs(hostctx.TenantHostKey(r.Context()))
		if len(apiIds) == 0 {
			JSON(w, http.StatusOK, map[string]interface{}{
				"success": true,
				"data":    map[string]interface{}{"enqueued": 0},
			})
			return
		}
		enqueued := 0
		for _, apiID := range apiIds {
			t, e := queue.NewReportNowTask(apiID, host)
			if e != nil {
				continue
			}
			if _, e := h.queueClient.Enqueue(t); e == nil || errors.Is(e, asynq.ErrDuplicateTask) {
				enqueued++
			}
		}
		JSON(w, http.StatusOK, map[string]interface{}{
			"success": true,
			"data":    map[string]interface{}{"enqueued": enqueued},
		})
		return
	case "system-statistics":
		var t *asynq.Task
		t, err = queue.NewSystemStatisticsTask(host)
		if err == nil {
			info, err = h.queueClient.Enqueue(t)
		}
	case "alert-cleanup":
		var t *asynq.Task
		t, err = queue.NewAlertCleanupTask(host)
		if err == nil {
			info, err = h.queueClient.Enqueue(t)
		}
	case "host-status-monitor":
		var t *asynq.Task
		t, err = queue.NewHostStatusMonitorTask(host)
		if err == nil {
			info, err = h.queueClient.Enqueue(t)
		}
	case "compliance-scan-cleanup":
		var t *asynq.Task
		t, err = queue.NewComplianceScanCleanupTask(host)
		if err == nil {
			info, err = h.queueClient.Enqueue(t)
		}
	case "patch-run-cleanup":
		var t *asynq.Task
		t, err = queue.NewPatchRunCleanupTask(host)
		if err == nil {
			info, err = h.queueClient.Enqueue(t)
		}
	case "agent-reports-cleanup":
		var t *asynq.Task
		t, err = queue.NewAgentReportsCleanupTask(host)
		if err == nil {
			info, err = h.queueClient.Enqueue(t)
		}
	case "ssg-update-check":
		var t *asynq.Task
		t, err = queue.NewSSGUpdateCheckTask(host)
		if err == nil {
			info, err = h.queueClient.Enqueue(t)
		}
	default:
		Error(w, http.StatusBadRequest, "Invalid job type")
		return
	}

	if err != nil && !errors.Is(err, asynq.ErrDuplicateTask) {
		Error(w, http.StatusInternalServerError, "Failed to trigger job: "+err.Error())
		return
	}

	jobID, message := "", "This job is already waiting or running"
	if info != nil {
		jobID, message = info.ID, "Job triggered successfully"
	}

	JSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"data": map[string]interface{}{
			"jobId":   jobID,
			"message": message,
		},
	})
}

// ComplianceScanCleanup handles POST /compliance/scans/cleanup (manual trigger).
func (h *AutomationHandler) ComplianceScanCleanup(w http.ResponseWriter, r *http.Request) {
	if h.queueClient == nil {
		Error(w, http.StatusServiceUnavailable, "Queue service unavailable")
		return
	}
	t, err := queue.NewComplianceScanCleanupTask(hostFromRequest(r))
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to create task")
		return
	}
	info, err := h.queueClient.Enqueue(t)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to trigger compliance scan cleanup")
		return
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"data": map[string]interface{}{
			"jobId":   info.ID,
			"message": "Compliance scan cleanup triggered successfully",
		},
	})
}

// taskBelongsToContext reports whether a task was raised by the given context.
// A payload with no host predates multi-context routing and belongs to default.
func taskBelongsToContext(payload []byte, callerHost string) bool {
	if len(payload) == 0 {
		return callerHost == ""
	}
	var p struct {
		Host string `json:"host"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return callerHost == ""
	}
	return strings.EqualFold(strings.TrimSpace(p.Host), strings.TrimSpace(callerHost))
}
