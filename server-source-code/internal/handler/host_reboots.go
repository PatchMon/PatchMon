package handler

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	maxBulkRebootHosts        = 500
	patchRunRebootDelay       = 60
	rebootNotPermittedMessage = "Reboot is disabled on this host by policy.yaml. Set allow_reboot: true in /etc/patchmon/policy.yaml or re-run the installer with PATCHMON_ALLOW_REBOOT=1"
	activeRebootMessage       = "This host already has a reboot queued or in progress"
	agentUpdateRequiredMsg    = "Update the agent on this host to use reboots"
	maxRebootScheduleAhead    = 30 * 24 * time.Hour
)

type rebootAgentSender interface {
	IsConnected(apiID string) bool
	Get(apiID string) agentregistry.ConnectionInfo
	SendMessageScoped(apiID, scope string, messageType int, data []byte) error
}

type rebootEnqueuer interface {
	Enqueue(task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error)
}

// HostRebootsHandler serves the reboot endpoints and tracks reboots to completion.
type HostRebootsHandler struct {
	reboots *store.HostRebootsStore
	hosts   *store.HostsStore
	queue   rebootEnqueuer
	agents  rebootAgentSender
	notify  *notifications.Emitter
	log     *slog.Logger
	enabled func(context.Context) bool
	tasks   rebootTaskRemover
	onEnd   func(ctx context.Context, hostID, apiID string)
	window  func(ctx context.Context, hostID string) (*time.Time, *runRequestError)
}

// WithClientWindow holds the reboots of client users to the host's maintenance window.
func (h *HostRebootsHandler) WithClientWindow(p *PatchingHandler) *HostRebootsHandler {
	h.window = p.ClientWindowEnd
	return h
}

// WithRebootEndHook runs fn once a reboot has ended without a restart of the host; it must not block.
func (h *HostRebootsHandler) WithRebootEndHook(fn func(ctx context.Context, hostID, apiID string)) *HostRebootsHandler {
	h.onEnd = fn
	return h
}

// rebootTaskRemover finds, runs and deletes queued reboot tasks; *asynq.Inspector satisfies it.
type rebootTaskRemover interface {
	DeleteTask(queue, id string) error
	RunTask(queue, id string) error
	ListScheduledTasks(queue string, opts ...asynq.ListOption) ([]*asynq.TaskInfo, error)
	ListRetryTasks(queue string, opts ...asynq.ListOption) ([]*asynq.TaskInfo, error)
}

// WithTaskInspector lets a cancelled queued reboot remove its scheduled task.
func (h *HostRebootsHandler) WithTaskInspector(i rebootTaskRemover) *HostRebootsHandler {
	h.tasks = i
	return h
}

const (
	rebootTaskScanPages    = 10
	rebootTaskScanPageSize = 500
	rebootTaskScanTimeout  = 30 * time.Second
)

// removeQueuedTasks deletes a cancelled reboot's waiting task, best effort: the worker ignores it anyway.
// A held or retried task is looked for in the background.
func (h *HostRebootsHandler) removeQueuedTasks(ctx context.Context, rebootID string) {
	if h.tasks == nil {
		return
	}
	first := queue.RebootHostTaskID(rebootID, 0, 0)
	err := h.tasks.DeleteTask(queue.QueuePatching, first)
	if err == nil {
		return
	}
	if !errors.Is(err, asynq.ErrTaskNotFound) {
		h.log.Warn("reboot: could not delete the cancelled reboot's task", "reboot_id", rebootID, "error", err)
	}
	scanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rebootTaskScanTimeout)
	go func() {
		defer cancel()
		defer func() {
			if r := recover(); r != nil {
				h.log.Error("reboot: recovered from a panic removing a cancelled reboot's task", "reboot_id", rebootID, "panic", r, "stack", string(debug.Stack()))
			}
		}()
		h.scanQueuedTasks(scanCtx, rebootID, first+"-", func(t *asynq.TaskInfo) {
			if err := h.tasks.DeleteTask(queue.QueuePatching, t.ID); err != nil && !errors.Is(err, asynq.ErrTaskNotFound) {
				h.log.Warn("reboot: could not delete the cancelled reboot's task", "reboot_id", rebootID, "task_id", t.ID, "error", err)
			}
		})
	}()
}

// DeliverOnReconnect is the agent connect callback that runs a due queued reboot's offline retry at once,
// instead of when its retry delay ends. A retry held back by the disruption gate keeps its wait.
func (h *HostRebootsHandler) DeliverOnReconnect(ctx context.Context, apiID string) {
	if h.tasks == nil || h.hosts == nil || h.reboots == nil {
		return
	}
	host, err := h.hosts.GetByApiID(ctx, apiID)
	if err != nil || host == nil {
		return
	}
	rebootID, err := h.reboots.QueuedID(ctx, host.ID)
	if err != nil {
		h.log.Warn("reboot: could not look up a queued reboot on reconnect", "host_id", host.ID, "error", err)
		return
	}
	if rebootID == "" {
		return
	}
	scanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rebootTaskScanTimeout)
	go func() {
		defer cancel()
		defer func() {
			if r := recover(); r != nil {
				h.log.Error("reboot: recovered from a panic running a reconnected host's reboot", "reboot_id", rebootID, "panic", r, "stack", string(debug.Stack()))
			}
		}()
		h.scanQueuedTasks(scanCtx, rebootID, queue.RebootHostTaskID(rebootID, 0, 0)+"-retry-", func(t *asynq.TaskInfo) {
			var p queue.RebootHostPayload
			if json.Unmarshal(t.Payload, &p) != nil || p.Held {
				return
			}
			if err := h.tasks.RunTask(queue.QueuePatching, t.ID); err != nil && !errors.Is(err, asynq.ErrTaskNotFound) {
				h.log.Warn("reboot: could not run a reconnected host's reboot", "reboot_id", rebootID, "task_id", t.ID, "error", err)
				return
			}
			h.log.Info("reboot: agent reconnected, dispatching its queued reboot now", "reboot_id", rebootID, "host_id", host.ID)
		})
	}()
}

func (h *HostRebootsHandler) scanQueuedTasks(ctx context.Context, rebootID, prefix string, act func(*asynq.TaskInfo)) {
	for _, list := range []func(string, ...asynq.ListOption) ([]*asynq.TaskInfo, error){h.tasks.ListScheduledTasks, h.tasks.ListRetryTasks} {
		for page := 1; page <= rebootTaskScanPages && ctx.Err() == nil; page++ {
			infos, err := list(queue.QueuePatching, asynq.Page(page), asynq.PageSize(rebootTaskScanPageSize))
			if err != nil {
				h.log.Warn("reboot: could not list queued reboot tasks", "reboot_id", rebootID, "error", err)
				break
			}
			for _, t := range infos {
				if strings.HasPrefix(t.ID, prefix) {
					act(t)
				}
			}
			if len(infos) < rebootTaskScanPageSize {
				break
			}
		}
	}
}

// WithRebootsEnabled makes every reboot path honour REBOOTS_ENABLED for the request's context.
func (h *HostRebootsHandler) WithRebootsEnabled(f func(context.Context) bool) *HostRebootsHandler {
	h.enabled = f
	return h
}

func (h *HostRebootsHandler) rebootsEnabled(ctx context.Context) bool {
	return h.enabled == nil || h.enabled(ctx)
}

// WithAgents lets Cancel reach an agent that is counting down a sent reboot.
func (h *HostRebootsHandler) WithAgents(a rebootAgentSender) *HostRebootsHandler {
	h.agents = a
	return h
}

// NewHostRebootsHandler creates a host reboots handler.
func NewHostRebootsHandler(reboots *store.HostRebootsStore, hosts *store.HostsStore, queueClient *asynq.Client, notify *notifications.Emitter, log *slog.Logger) *HostRebootsHandler {
	if log == nil {
		log = slog.Default()
	}
	h := &HostRebootsHandler{reboots: reboots, hosts: hosts, notify: notify, log: log}
	if queueClient != nil {
		h.queue = queueClient
	}
	return h
}

// rebootRefusedByHost reports whether the host's last reported policy forbids reboots.
func rebootRefusedByHost(host *models.Host) bool {
	if host == nil || len(host.AgentPermissions) == 0 {
		return false
	}
	var p struct {
		AllowReboot *bool `json:"allow_reboot"`
	}
	if err := json.Unmarshal(host.AgentPermissions, &p); err != nil {
		return false
	}
	return p.AllowReboot != nil && !*p.AllowReboot
}

type rebootRequest struct {
	contextHost string
	source      string
	patchRunID  *string
	requestedBy *string
	delay       int
	scheduledAt *time.Time
	processIn   time.Duration
	reason      *string
}

func rebootConflict(msg string) *runRequestError {
	return &runRequestError{Status: http.StatusConflict, Body: map[string]interface{}{"error": msg, "code": "active_reboot"}}
}

// schedule records a reboot for host and queues its dispatch.
func (h *HostRebootsHandler) schedule(ctx context.Context, host *models.Host, req rebootRequest) (*db.HostReboot, *runRequestError) {
	if !h.rebootsEnabled(ctx) {
		return nil, &runRequestError{Status: http.StatusUnprocessableEntity, Body: map[string]interface{}{
			"error":                     store.RebootsDisabledMessage,
			"code":                      "reboots_disabled",
			"reboot_unavailable_reason": RebootUnavailableDisabled,
			"reboot_unavailable_fix":    rebootsDisabledFix(config.EnvRebootsEnabled()),
		}}
	}
	if len(host.AgentPermissions) == 0 {
		return nil, &runRequestError{Status: http.StatusUnprocessableEntity, Body: map[string]interface{}{
			"error":                     agentUpdateRequiredMsg,
			"code":                      "agent_update_required",
			"reboot_unavailable_reason": RebootUnavailableAgentUpdate,
			"reboot_unavailable_fix":    agentUpdateFix,
		}}
	}
	if rebootRefusedByHost(host) {
		return nil, &runRequestError{Status: http.StatusUnprocessableEntity, Body: map[string]interface{}{
			"error":                     rebootNotPermittedMessage,
			"code":                      "reboot_not_permitted",
			"reboot_unavailable_reason": RebootUnavailablePolicyForbids,
			"reboot_unavailable_fix":    policyYAMLFix(host.OSType),
		}}
	}
	if req.source != store.RebootSourcePatchRun {
		hold, err := h.reboots.PatchRunHold(ctx, host.ID)
		if err != nil {
			h.log.Error("reboot: active patch run lookup failed", "host_id", host.ID, "error", err)
			return nil, &runRequestError{Status: http.StatusInternalServerError, Body: map[string]interface{}{"error": "Failed to check the host's patch runs"}}
		}
		if hold != nil {
			return nil, &runRequestError{Status: http.StatusConflict, Body: map[string]interface{}{"error": hold.Message(), "code": activeRunCode, "held_by": runHoldToResponse(hold)}}
		}
	}
	credentialID, credentialName := apiscope.CredentialOf(ctx)
	row, err := h.reboots.Create(ctx, store.NewHostReboot{
		HostID:         host.ID,
		Source:         req.source,
		PatchRunID:     req.patchRunID,
		RequestedBy:    req.requestedBy,
		DelaySeconds:   req.delay,
		ScheduledAt:    req.scheduledAt,
		BootTimeBefore: host.BootTime,
		Reason:         req.reason,

		APICredentialID: credentialID, APICredentialName: credentialName,
	})
	if errors.Is(err, store.ErrOutsideHostGroups) || errors.Is(err, store.ErrPatchRunHostNotFound) {
		return nil, &runRequestError{Status: http.StatusNotFound, Body: map[string]interface{}{"error": "Host not found"}}
	}
	if errors.Is(err, store.ErrHostHasActiveReboot) {
		return nil, rebootConflict(activeRebootMessage)
	}
	if errors.Is(err, clientscope.ErrAccessChanged) {
		return nil, accessChanged()
	}
	if err != nil {
		h.log.Error("reboot: create failed", "host_id", host.ID, "error", err)
		return nil, &runRequestError{Status: http.StatusInternalServerError, Body: map[string]interface{}{"error": "Failed to record the reboot"}}
	}
	wait := req.processIn
	var dueAt time.Time
	if req.scheduledAt != nil {
		wait += time.Until(*req.scheduledAt)
	} else if wait > 0 {
		dueAt = row.CreatedAt.Time.Add(wait)
	}
	if err := h.enqueue(row, host, req.contextHost, wait, dueAt); err != nil {
		h.log.Error("reboot: enqueue failed", "reboot_id", row.ID, "error", err)
		if _, endErr := h.reboots.End(ctx, row.ID, host.ID, store.RebootStatusFailed, "The reboot could not be queued"); endErr != nil {
			h.log.Error("reboot: failed to mark unqueued reboot failed", "reboot_id", row.ID, "error", endErr)
		}
		return nil, &runRequestError{Status: http.StatusInternalServerError, Body: map[string]interface{}{"error": "Reboot queue is not available"}}
	}
	return row, nil
}

func (h *HostRebootsHandler) enqueue(row *db.HostReboot, host *models.Host, contextHost string, wait time.Duration, dueAt time.Time) error {
	if h.queue == nil {
		return errors.New("queue client not configured")
	}
	p := queue.RebootHostPayload{Host: contextHost, HostID: host.ID, ApiID: host.ApiID, RebootID: row.ID}
	if !dueAt.IsZero() {
		p.DueAt = dueAt.Unix()
	}
	task, err := queue.NewRebootHostTask(p)
	if err != nil {
		return err
	}
	var opts []asynq.Option
	if wait > 0 {
		opts = append(opts, asynq.ProcessIn(wait))
	}
	_, err = h.queue.Enqueue(task, opts...)
	return err
}

func parseRebootDelay(v *int, field string) (int, *runRequestError) {
	if v == nil {
		return 0, nil
	}
	if *v < 0 || *v > store.MaxRebootDelaySeconds {
		return 0, badRunRequest(field + " must be between 0 and 3600")
	}
	return *v, nil
}

func cleanRebootReason(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == unicode.ReplacementChar || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	return strings.TrimSpace(s)
}

func parseRebootReason(v *string) (*string, *runRequestError) {
	if v == nil {
		return nil, nil
	}
	s := cleanRebootReason(*v)
	if utf8.RuneCountInString(s) > store.MaxRebootReasonRunes {
		return nil, badRunRequest("reason must be 500 characters or fewer")
	}
	if s == "" {
		return nil, nil
	}
	return &s, nil
}

func capRebootReason(s string) *string {
	s = cleanRebootReason(s)
	if s == "" {
		return nil
	}
	if r := []rune(s); len(r) > store.MaxRebootReasonRunes {
		s = string(r[:store.MaxRebootReasonRunes])
	}
	return &s
}

// patchRunRebootReason is "policy <name>: <reboot_policy>" for a run a policy created, "reboot_policy: always"
// when the host did not need a restart, else the host's own reboot reason.
func patchRunRebootReason(host *models.Host, snapshot []byte, rebootPolicy string, rebootRequired bool) *string {
	var snap struct {
		Source string `json:"source"`
		Name   string `json:"name"`
	}
	if len(snapshot) > 0 && json.Unmarshal(snapshot, &snap) == nil && snap.Source == "policy" {
		if strings.TrimSpace(snap.Name) == "" {
			return capRebootReason("policy: " + rebootPolicy)
		}
		return capRebootReason("policy " + snap.Name + ": " + rebootPolicy)
	}
	if rebootPolicy == store.RebootPolicyAlways && !rebootRequired {
		return capRebootReason("reboot_policy: " + rebootPolicy)
	}
	if host != nil && host.RebootReason != nil {
		return capRebootReason(*host.RebootReason)
	}
	return nil
}

func requestUserID(r *http.Request) *string {
	if id, _ := r.Context().Value(middleware.UserIDKey).(string); id != "" {
		return &id
	}
	return nil
}

// Reboot handles POST /hosts/{hostId}/reboot.
func (h *HostRebootsHandler) Reboot(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DelaySeconds *int    `json:"delay_seconds"`
		ScheduledAt  *string `json:"scheduled_at"`
		Reason       *string `json:"reason"`
	}
	if err := decodeJSON(r, &body); err != nil {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid JSON"})
		return
	}
	delay, reqErr := parseRebootDelay(body.DelaySeconds, "delay_seconds")
	if reqErr != nil {
		writeRunRequestError(w, reqErr)
		return
	}
	reason, reqErr := parseRebootReason(body.Reason)
	if reqErr != nil {
		writeRunRequestError(w, reqErr)
		return
	}
	scheduledAt, ok := parseRebootSchedule(w, body.ScheduledAt)
	if !ok {
		return
	}
	if scheduledAt != nil && clientscope.IsClient(r.Context()) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "A reboot cannot be planned for later from this account", "code": "schedule_not_available"})
		return
	}
	host, ok := loadHost(w, r, h.hosts, chi.URLParam(r, "hostId"))
	if !ok {
		return
	}
	if h.window != nil {
		end, e := h.window(r.Context(), host.ID)
		if e == nil && end != nil && time.Now().Add(time.Duration(delay)*time.Second).After(*end) {
			e = windowEndsFirst(*end)
		}
		if e != nil {
			writeRunRequestError(w, e)
			return
		}
	}
	row, reqErr := h.schedule(r.Context(), host, rebootRequest{
		contextHost: hostFromRequest(r),
		source:      store.RebootSourceManual,
		requestedBy: requestUserID(r),
		delay:       delay,
		scheduledAt: scheduledAt,
		reason:      reason,
	})
	if reqErr != nil {
		writeRunRequestError(w, reqErr)
		return
	}
	JSON(w, http.StatusAccepted, map[string]interface{}{"reboot": rebootToResponse(row)})
}

// parseRebootSchedule reads an optional scheduled_at, which must be in the next 30 days; it writes the 400 itself.
func parseRebootSchedule(w http.ResponseWriter, raw *string) (*time.Time, bool) {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil, true
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(*raw))
	if err != nil {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "scheduled_at must be an RFC 3339 timestamp"})
		return nil, false
	}
	if t.After(time.Now().Add(maxRebootScheduleAhead)) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "scheduled_at must be within 30 days"})
		return nil, false
	}
	if !t.After(time.Now()) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "scheduled_at must be in the future; leave it out to reboot now", "code": "scheduled_at_in_past"})
		return nil, false
	}
	t = t.UTC()
	return &t, true
}

// BulkReboot handles POST /hosts/bulk/reboot.
func (h *HostRebootsHandler) BulkReboot(w http.ResponseWriter, r *http.Request) {
	var body struct {
		HostIDs        []string `json:"host_ids"`
		DelaySeconds   *int     `json:"delay_seconds"`
		StaggerSeconds *int     `json:"stagger_seconds"`
		Reason         *string  `json:"reason"`
		ScheduledAt    *string  `json:"scheduled_at"`
	}
	if err := decodeJSON(r, &body); err != nil {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid JSON"})
		return
	}
	ids, reqErr := uniqueHostIDs(body.HostIDs, maxBulkRebootHosts)
	if reqErr != nil {
		writeRunRequestError(w, reqErr)
		return
	}
	delay, reqErr := parseRebootDelay(body.DelaySeconds, "delay_seconds")
	if reqErr != nil {
		writeRunRequestError(w, reqErr)
		return
	}
	stagger, reqErr := parseRebootDelay(body.StaggerSeconds, "stagger_seconds")
	if reqErr != nil {
		writeRunRequestError(w, reqErr)
		return
	}
	reason, reqErr := parseRebootReason(body.Reason)
	if reqErr != nil {
		writeRunRequestError(w, reqErr)
		return
	}
	scheduledAt, ok := parseRebootSchedule(w, body.ScheduledAt)
	if !ok {
		return
	}
	if scheduledAt != nil && scheduledAt.Add(time.Duration((len(ids)-1)*stagger)*time.Second).After(time.Now().Add(maxRebootScheduleAhead)) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "scheduled_at plus the stagger for every host must be within 30 days", "code": "scheduled_at_too_far"})
		return
	}
	hosts, err := h.hosts.GetByIDs(r.Context(), ids)
	if err != nil {
		h.log.Error("bulk reboot: host lookup failed", "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to load hosts"})
		return
	}
	byID := make(map[string]*models.Host, len(hosts))
	for i := range hosts {
		byID[hosts[i].ID] = &hosts[i]
	}
	created := []map[string]string{}
	skipped := []map[string]string{}
	userID := requestUserID(r)
	contextHost := hostFromRequest(r)
	for _, id := range ids {
		host := byID[id]
		if host == nil {
			skipped = append(skipped, map[string]string{"host_id": id, "reason": "Host not found"})
			continue
		}
		offset := time.Duration(len(created)*stagger) * time.Second
		req := rebootRequest{contextHost: contextHost, source: store.RebootSourceManual, requestedBy: userID, delay: delay, processIn: offset, reason: reason}
		if scheduledAt != nil {
			at := scheduledAt.Add(offset)
			req.scheduledAt, req.processIn = &at, 0
		}
		row, reqErr := h.schedule(r.Context(), host, req)
		if reqErr != nil {
			skipped = append(skipped, rebootSkip(id, reqErr))
			continue
		}
		created = append(created, map[string]string{"host_id": id, "reboot_id": row.ID})
	}
	JSON(w, http.StatusOK, map[string]interface{}{"created": created, "skipped": skipped})
}

// List handles GET /hosts/{hostId}/reboots.
func (h *HostRebootsHandler) List(w http.ResponseWriter, r *http.Request) {
	host, ok := loadHost(w, r, h.hosts, chi.URLParam(r, "hostId"))
	if !ok {
		return
	}
	limit := 20
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 200 {
			JSON(w, http.StatusBadRequest, map[string]string{"error": "limit must be between 1 and 200"})
			return
		}
		limit = n
	}
	rows, err := h.reboots.ListForHost(r.Context(), host.ID, limit)
	if err != nil {
		h.log.Error("reboot: list failed", "host_id", host.ID, "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to list reboots"})
		return
	}
	var hold *store.RunHold
	if slices.ContainsFunc(rows, func(row db.ListHostRebootsRow) bool { return rebootWaits(row.Status, row.ScheduledAt) }) {
		if hold, err = h.reboots.PatchRunHold(r.Context(), host.ID); err != nil {
			h.log.Warn("reboot: could not look up the patch run a queued reboot waits for", "host_id", host.ID, "error", err)
		}
	}
	out := make([]map[string]interface{}, len(rows))
	for i := range rows {
		row := db.HostReboot{
			ID: rows[i].ID, HostID: rows[i].HostID, Status: rows[i].Status, Source: rows[i].Source,
			PatchRunID: rows[i].PatchRunID, RequestedByUserID: rows[i].RequestedByUserID, DelaySeconds: rows[i].DelaySeconds,
			ScheduledAt: rows[i].ScheduledAt, SentAt: rows[i].SentAt, CompletedAt: rows[i].CompletedAt,
			BootTimeBefore: rows[i].BootTimeBefore, BootTimeAfter: rows[i].BootTimeAfter, ErrorMessage: rows[i].ErrorMessage,
			CreatedAt: rows[i].CreatedAt, UpdatedAt: rows[i].UpdatedAt, Reason: rows[i].Reason, CancelRequestedAt: rows[i].CancelRequestedAt,
			ApiCredentialID: rows[i].ApiCredentialID, ApiCredentialName: rows[i].ApiCredentialName,
		}
		out[i] = rebootToResponse(&row)
		out[i]["requested_by_username"] = rows[i].RequestedByUsername
		if hold != nil && rebootWaits(rows[i].Status, rows[i].ScheduledAt) {
			out[i]["held_by"] = runHoldToResponse(hold)
		}
	}
	JSON(w, http.StatusOK, map[string]interface{}{"reboots": out})
}

// Cancel handles POST /hosts/reboots/{rebootId}/cancel.
func (h *HostRebootsHandler) Cancel(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "rebootId")
	if !isValidPatchUUID(id) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid reboot ID"})
		return
	}
	row, err := h.reboots.Get(r.Context(), id)
	if err != nil {
		h.log.Error("reboot: lookup failed", "reboot_id", id, "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to load the reboot"})
		return
	}
	if row == nil {
		JSON(w, http.StatusNotFound, map[string]string{"error": "Reboot not found"})
		return
	}
	switch row.Status {
	case store.RebootStatusQueued:
		cancelled, err := h.reboots.Cancel(r.Context(), id)
		if err != nil {
			h.log.Error("reboot: cancel failed", "reboot_id", id, "error", err)
			JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to cancel the reboot"})
			return
		}
		if cancelled {
			h.removeQueuedTasks(r.Context(), id)
			row.Status = store.RebootStatusCancelled
			if host, err := h.hosts.GetByID(r.Context(), row.HostID); err == nil && host != nil && h.onEnd != nil {
				h.onEnd(r.Context(), host.ID, host.ApiID)
			}
			JSON(w, http.StatusOK, map[string]interface{}{"reboot": rebootToResponse(row)})
			return
		}
		if row, err = h.reboots.Get(r.Context(), id); err != nil || row == nil {
			JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to load the reboot"})
			return
		}
		if row.Status == store.RebootStatusSent || row.Status == store.RebootStatusRebooting {
			h.requestAgentCancel(w, r, row)
			return
		}
	case store.RebootStatusSent, store.RebootStatusRebooting:
		h.requestAgentCancel(w, r, row)
		return
	}
	JSON(w, http.StatusConflict, map[string]string{"error": "This reboot has already finished"})
}

// requestAgentCancel asks the agent to abort its countdown; the agent reports cancelled when it has.
func (h *HostRebootsHandler) requestAgentCancel(w http.ResponseWriter, r *http.Request, row *db.HostReboot) {
	host, err := h.hosts.GetByID(r.Context(), row.HostID)
	if err != nil || host == nil {
		JSON(w, http.StatusNotFound, map[string]string{"error": "Host not found"})
		return
	}
	if h.agents == nil || !h.agents.IsConnected(host.ApiID) || h.agents.Get(host.ApiID).Scope != hostctx.TenantHostKey(r.Context()) {
		JSON(w, http.StatusConflict, map[string]string{"error": "The agent is not connected, so the reboot cannot be cancelled"})
		return
	}
	msg, err := json.Marshal(map[string]string{"type": "reboot_cancel", "reboot_id": row.ID})
	if err == nil {
		err = h.agents.SendMessageScoped(host.ApiID, hostctx.TenantHostKey(r.Context()), websocket.TextMessage, msg)
	}
	if err != nil {
		h.log.Warn("reboot: cancel send failed", "reboot_id", row.ID, "error", err)
		JSON(w, http.StatusBadGateway, map[string]string{"error": "Could not reach the agent to cancel the reboot"})
		return
	}
	if err := h.reboots.MarkCancelRequested(r.Context(), row.ID); err != nil {
		h.log.Warn("reboot: could not record the cancel request", "reboot_id", row.ID, "error", err)
	} else if fresh, err := h.reboots.Get(r.Context(), row.ID); err == nil && fresh != nil {
		row = fresh
	}
	JSON(w, http.StatusAccepted, map[string]interface{}{"reboot": rebootToResponse(row), "cancel_requested": true})
}

// AgentStatus handles POST /hosts/reboots/{rebootId}/status (agent-facing, API key auth).
func (h *HostRebootsHandler) AgentStatus(w http.ResponseWriter, r *http.Request) {
	apiID, apiKey := r.Header.Get("X-API-ID"), r.Header.Get("X-API-KEY")
	if apiID == "" || apiKey == "" {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "API ID and Key required"})
		return
	}
	host := AuthenticateAgentKey(r.Context(), w, h.hosts, apiID, apiKey)
	if host == nil {
		return
	}
	id := chi.URLParam(r, "rebootId")
	if !isValidPatchUUID(id) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid reboot ID"})
		return
	}
	var body struct {
		Status   string     `json:"status"`
		Error    string     `json:"error"`
		BootTime *time.Time `json:"boot_time"`
	}
	if err := decodeJSON(r, &body); err != nil {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid JSON"})
		return
	}
	msg := truncateRebootError(body.Error)
	var changed bool
	var err error
	switch body.Status {
	case store.RebootStatusRebooting:
		changed, err = h.reboots.MarkRebooting(r.Context(), id, host.ID, body.BootTime)
	case store.RebootStatusRefused, store.RebootStatusFailed, store.RebootStatusCancelled:
		changed, err = h.reboots.End(r.Context(), id, host.ID, body.Status, msg)
	default:
		JSON(w, http.StatusBadRequest, map[string]string{"error": "status must be rebooting, refused, failed or cancelled"})
		return
	}
	if err != nil {
		h.log.Error("reboot: agent status update failed", "reboot_id", id, "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to record the reboot status"})
		return
	}
	if !changed {
		JSON(w, http.StatusConflict, map[string]string{"error": "Reboot not found for this host or no longer active"})
		return
	}
	if body.Status == store.RebootStatusRefused || body.Status == store.RebootStatusFailed {
		queue.EmitRebootEvent(r.Context(), h.notify, hostctx.DBFromContext(r.Context()), hostctx.TenantHostKey(r.Context()), host, id, body.Status, msg)
	}
	if h.onEnd != nil && body.Status != store.RebootStatusRebooting {
		h.onEnd(r.Context(), host.ID, host.ApiID)
	}
	JSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ObserveBoot completes the host's sent or rebooting reboots once a check-in shows a new boot time.
func (h *HostRebootsHandler) ObserveBoot(ctx context.Context, host *models.Host, bootTime *time.Time) {
	if h == nil || host == nil || bootTime == nil {
		return
	}
	done, err := h.reboots.CompleteAfterBoot(ctx, host.ID, *bootTime)
	if err != nil {
		h.log.Warn("reboot: completion check failed", "host_id", host.ID, "error", err)
		return
	}
	for _, r := range done {
		h.log.Info("reboot completed", "reboot_id", r.ID, "host_id", host.ID)
		queue.EmitRebootEvent(ctx, h.notify, hostctx.DBFromContext(ctx), hostctx.TenantHostKey(ctx), host, r.ID, store.RebootStatusCompleted, "")
	}
}

// RebootsEnabledCheck reads REBOOTS_ENABLED for the context whose database ctx carries, returning the
// settings read error so a caller can retry. The environment can only block; the context's setting adds to it.
func RebootsEnabledCheck(settings *store.SettingsStore) func(context.Context) (bool, error) {
	return func(ctx context.Context) (bool, error) {
		if !config.EnvRebootsEnabled() {
			return false, nil
		}
		if settings == nil {
			return true, nil
		}
		s, err := settings.GetFirst(ctx)
		if err != nil {
			return false, err
		}
		return s == nil || s.RebootsEnabled == nil || *s.RebootsEnabled, nil
	}
}

// RebootsEnabledFunc is RebootsEnabledCheck that treats a read error as reboots turned off.
func RebootsEnabledFunc(settings *store.SettingsStore) func(context.Context) bool {
	check := RebootsEnabledCheck(settings)
	return func(ctx context.Context) bool {
		ok, err := check(ctx)
		if err != nil {
			slog.Warn("reboots: could not read REBOOTS_ENABLED; treating reboots as turned off", "error", err)
		}
		return ok
	}
}

// AfterPatchRun queues the reboot a successful run's reboot_policy asks for; snapshot is the run's policy_snapshot.
func (h *HostRebootsHandler) AfterPatchRun(ctx context.Context, contextHost string, host *models.Host, runID, policy string, rebootRequired bool, snapshot []byte) {
	if h == nil || host == nil {
		return
	}
	if policy != store.RebootPolicyAlways && (policy != store.RebootPolicyIfRequired || !rebootRequired) {
		return
	}
	reason := patchRunRebootReason(host, snapshot, policy, rebootRequired)
	refusal := ""
	switch {
	case !h.rebootsEnabled(ctx):
		refusal = store.RebootsDisabledMessage
	case len(host.AgentPermissions) == 0:
		refusal = agentUpdateRequiredMsg
	case rebootRefusedByHost(host):
		refusal = rebootNotPermittedMessage
	}
	if refusal != "" {
		msg := refusal
		if _, err := h.reboots.Create(ctx, store.NewHostReboot{
			HostID: host.ID, Status: store.RebootStatusRefused, Source: store.RebootSourcePatchRun,
			PatchRunID: &runID, DelaySeconds: patchRunRebootDelay, ErrorMessage: &msg, Reason: reason,
		}); err != nil {
			h.log.Warn("reboot: failed to record refused post-patch reboot", "patch_run_id", runID, "error", err)
		}
		return
	}
	if _, reqErr := h.schedule(ctx, host, rebootRequest{
		contextHost: contextHost,
		source:      store.RebootSourcePatchRun,
		patchRunID:  &runID,
		delay:       patchRunRebootDelay,
		reason:      reason,
	}); reqErr != nil {
		h.log.Warn("reboot: post-patch reboot not queued", "patch_run_id", runID, "host_id", host.ID, "reason", runRequestErrorMessage(reqErr))
	}
}

func truncateRebootError(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 1000 {
		s = s[:1000]
	}
	return s
}

// rebootSkip is a bulk reboot's skipped entry, with the refusal's code, reason and fix when it has them.
func rebootSkip(hostID string, e *runRequestError) map[string]string {
	out := map[string]string{"host_id": hostID, "reason": runRequestErrorMessage(e)}
	for _, k := range []string{"code", "reboot_unavailable_reason", "reboot_unavailable_fix"} {
		if v, ok := e.Body[k].(string); ok && v != "" {
			out[k] = v
		}
	}
	return out
}

func runRequestErrorMessage(e *runRequestError) string {
	if e == nil {
		return ""
	}
	if msg, ok := e.Body["error"].(string); ok {
		return msg
	}
	return http.StatusText(e.Status)
}

func uniqueHostIDs(in []string, limit int) ([]string, *runRequestError) {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, id := range in {
		id = strings.TrimSpace(id)
		if !isValidPatchUUID(id) {
			return nil, badRunRequest("Every host_ids entry must be a valid host ID")
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		return nil, badRunRequest("host_ids is required")
	}
	if len(out) > limit {
		return nil, badRunRequest("host_ids is limited to " + strconv.Itoa(limit) + " hosts")
	}
	return out, nil
}

// rebootWaits reports whether a reboot is queued and due, so that a patch run on the host can hold it back.
func rebootWaits(status string, scheduledAt pgtype.Timestamp) bool {
	return status == store.RebootStatusQueued && (!scheduledAt.Valid || !scheduledAt.Time.After(time.Now()))
}

func runHoldToResponse(hold *store.RunHold) map[string]interface{} {
	return map[string]interface{}{"patch_run_id": hold.RunID, "status": hold.Status, "started_at": hold.StartedAt, "until": hold.Until}
}

func rebootToResponse(r *db.HostReboot) map[string]interface{} {
	return map[string]interface{}{
		"id":               r.ID,
		"host_id":          r.HostID,
		"status":           r.Status,
		"source":           r.Source,
		"patch_run_id":     r.PatchRunID,
		"delay_seconds":    r.DelaySeconds,
		"scheduled_at":     pgTimeToISOPtr(r.ScheduledAt),
		"sent_at":          pgTimeToISOPtr(r.SentAt),
		"completed_at":     pgTimeToISOPtr(r.CompletedAt),
		"boot_time_before": pgtime.PtrTz(r.BootTimeBefore),
		"boot_time_after":  pgtime.PtrTz(r.BootTimeAfter),
		"error_message":    r.ErrorMessage,
		"reason":           r.Reason,

		"api_credential_id":   r.ApiCredentialID,
		"api_credential_name": r.ApiCredentialName,

		"cancel_requested": r.CancelRequestedAt.Valid && (r.Status == store.RebootStatusSent || r.Status == store.RebootStatusRebooting),
		"created_at":       pgTimeToISOPtr(r.CreatedAt),
		"updated_at":       pgTimeToISOPtr(r.UpdatedAt),
	}
}
