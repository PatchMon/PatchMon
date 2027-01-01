package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/gorilla/websocket"
	"github.com/hibiken/asynq"
)

// TypeRebootHost asks a host's agent to restart the host.
const TypeRebootHost = "reboot_host"

const (
	maxRebootDispatchAttempts = 12
	rebootOfflineRetryDelay   = 5 * time.Minute
	rebootSentTimeout         = 30 * time.Minute
	rebootUndispatchedExpiry  = 24 * time.Hour
)

// RebootHostPayload is the payload for reboot_host.
type RebootHostPayload struct {
	Host     string `json:"host,omitempty"`
	HostID   string `json:"host_id"`
	ApiID    string `json:"api_id"`
	RebootID string `json:"reboot_id"`
	Attempt  int    `json:"attempt,omitempty"`
	// Wait counts holds by the disruption gate; it only keeps retry task IDs unique.
	Wait int `json:"wait,omitempty"`
	// CoordSince (Unix seconds) is when coordination rules first held the reboot.
	CoordSince int64 `json:"coord_since,omitempty"`
	// CoordHolds counts coordination holds, for their back-off.
	CoordHolds int `json:"coord_holds,omitempty"`
	// DueAt (Unix seconds) is a staggered reboot's own due time when it has no scheduled_at.
	DueAt int64 `json:"due_at,omitempty"`
	// Held is set when the disruption gate last re-queued the task, and cleared by an offline retry.
	Held bool `json:"held,omitempty"`
}

// RebootHostTaskID is the asynq task ID for a reboot's dispatch attempt.
func RebootHostTaskID(rebootID string, attempt, wait int) string {
	id := "host-reboot-" + rebootID
	if attempt > 0 {
		id += fmt.Sprintf("-retry-%d", attempt)
	}
	if wait > 0 {
		id += fmt.Sprintf("-wait-%d", wait)
	}
	return id
}

// NewRebootHostTask creates a reboot_host task.
func NewRebootHostTask(p RebootHostPayload) (*asynq.Task, error) {
	payload, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeRebootHost, payload,
		asynq.Queue(QueuePatching),
		asynq.MaxRetry(3),
		asynq.TaskID(RebootHostTaskID(p.RebootID, p.Attempt, p.Wait)),
	), nil
}

// RebootReason is the human-readable reason sent to the agent for a reboot source.
func RebootReason(source string) string {
	switch source {
	case store.RebootSourcePatchRun:
		return "Reboot after a PatchMon patch run"
	case store.RebootSourcePolicy:
		return "Reboot scheduled by a PatchMon host policy"
	}
	return "Reboot requested from PatchMon"
}

type disrupter interface {
	Disrupt(ctx context.Context, hostID string, fn func(store.DisruptionTx) error) error
}

type rebootDispatchStore interface {
	Get(ctx context.Context, id string) (*db.HostReboot, error)
	UndoSent(ctx context.Context, id string) error
	End(ctx context.Context, id, hostID, status, message string) (bool, error)
}

type rebootHostLookup interface {
	GetByID(ctx context.Context, id string) (*models.Host, error)
}

type agentSender = taskMessageSender

type taskEnqueuer interface {
	Enqueue(task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error)
}

// RebootHostHandler dispatches reboot_host tasks to connected agents.
type RebootHostHandler struct {
	closed    ClosedWindowFunc
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	registry  agentSender
	reboots   rebootDispatchStore
	gate      disrupter
	hosts     rebootHostLookup
	queue     taskEnqueuer
	emit      *notifications.Emitter
	log       *slog.Logger
	enabled   func(context.Context) (bool, error)
	// credentialClosed cancels a reboot whose API credential was disabled or deleted, and reports whether it did.
	credentialClosed func(ctx context.Context, rebootID string) (bool, error)
}

// WithClosedWindow holds the reboots of client users to the host's maintenance window.
func (h *RebootHostHandler) WithClosedWindow(f ClosedWindowFunc) *RebootHostHandler {
	h.closed = f
	return h
}

// NewRebootHostHandler creates a reboot_host handler.
func NewRebootHostHandler(registry *agentregistry.Registry, defaultDB *database.DB, poolCache *hostctx.PoolCache, queueClient *asynq.Client, emit *notifications.Emitter, log *slog.Logger) *RebootHostHandler {
	resolver := &hostctx.DBResolver{Default: defaultDB}
	h := &RebootHostHandler{
		defaultDB: defaultDB,
		poolCache: poolCache,
		reboots:   store.NewHostRebootsStore(resolver),
		gate:      store.NewPatchRunsStore(resolver),
		hosts:     store.NewHostsStore(resolver),
		emit:      emit,
		log:       log,
	}
	h.credentialClosed = store.NewHostRebootsStore(resolver).CancelOfClosedCredential
	if registry != nil {
		h.registry = registry
	}
	if queueClient != nil {
		h.queue = queueClient
	}
	return h
}

// ProcessTask implements asynq.Handler.
func (h *RebootHostHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	var p RebootHostPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return fmt.Errorf("%w: %w", err, asynq.SkipRetry)
	}
	ctx, d, err := resolveDBForHost(ctx, p.Host, h.defaultDB, h.poolCache)
	if err != nil {
		return err
	}
	if d != nil {
		ctx = hostctx.WithDB(ctx, d)
	}
	return h.dispatch(ctx, d, p)
}

func (h *RebootHostHandler) dispatch(ctx context.Context, d *database.DB, p RebootHostPayload) error {
	r, err := h.reboots.Get(ctx, p.RebootID)
	if err != nil {
		return err
	}
	if r == nil || r.Status != store.RebootStatusQueued {
		return nil
	}
	host, err := h.hosts.GetByID(ctx, r.HostID)
	if err != nil {
		return err
	}
	if host == nil {
		_, err := h.reboots.End(ctx, r.ID, r.HostID, store.RebootStatusFailed, "Host not found")
		return err
	}
	if hook := clientscope.Installed(); hook != nil && d != nil {
		reason, err := hook.RebootRefusal(ctx, d.RawQueryRow, r.ID)
		if err == nil && reason == "" {
			reason, err = outsideWindow(ctx, h.closed, d.RawQueryRow, "", r.ID, time.Duration(r.DelaySeconds)*time.Second)
		}
		if err != nil {
			return err
		}
		if reason != "" {
			return h.fail(ctx, d, p, r, host, reason)
		}
	}
	if h.credentialClosed != nil {
		cancelled, err := h.credentialClosed(ctx, r.ID)
		if err != nil {
			return fmt.Errorf("check the reboot's API credential: %w", err)
		}
		if cancelled {
			h.log.Info("reboot_host: the reboot's API credential was disabled or deleted", "reboot_id", r.ID, "host_id", host.ID)
			return nil
		}
	}
	if h.enabled != nil {
		ok, err := h.enabled(ctx)
		if err != nil {
			return fmt.Errorf("read REBOOTS_ENABLED: %w", err)
		}
		if !ok {
			return h.fail(ctx, d, p, r, host, store.RebootsDisabledMessage)
		}
	}
	if h.registry == nil || !agentInTaskScope(h.registry, host.ApiID, p.Host) {
		if r.Source == store.RebootSourceManual && !r.ScheduledAt.Valid {
			return h.fail(ctx, d, p, r, host, "Host offline: the agent was not connected")
		}
		return h.retryOrFail(ctx, d, p, r, host, rebootOfflineRetryDelay, "Host offline: the agent did not connect in time")
	}
	var held string
	var hold *store.CoordinationHold
	sent := false
	due := r.CreatedAt.Time
	switch {
	case r.ScheduledAt.Valid:
		due = r.ScheduledAt.Time
	case p.DueAt > 0:
		due = time.Unix(p.DueAt, 0)
	}
	err = h.gate.Disrupt(ctx, host.ID, func(tx store.DisruptionTx) error {
		ok, why, coord, err := canDisrupt(ctx, tx, disruption{hostID: host.ID, kind: DisruptReboot, dueAt: due})
		if err != nil || !ok {
			held, hold = why, coord
			return err
		}
		sent, err = tx.MarkRebootSent(ctx, r.ID, host.BootTime)
		return err
	})
	if err != nil {
		if sent {
			h.undoSent(ctx, r.ID)
		}
		return err
	}
	if hold != nil {
		now := time.Now()
		if p.CoordSince == 0 {
			p.CoordSince = now.Unix()
		}
		if !now.Before(coordinationDeadline(hold, time.Unix(p.CoordSince, 0), nil)) {
			return h.fail(ctx, d, p, r, host, coordinationFailure(hold))
		}
	}
	if held != "" {
		return h.holdBack(p, held, hold != nil)
	}
	if !sent {
		return nil
	}
	msg, err := json.Marshal(map[string]any{
		"type":          "reboot_host",
		"reboot_id":     r.ID,
		"delay_seconds": r.DelaySeconds,
		"reason":        RebootReason(r.Source),
	})
	if err != nil {
		return err
	}
	if err := sendMessageInTaskScope(h.registry, host.ApiID, p.Host, websocket.TextMessage, msg); err != nil {
		h.log.Warn("reboot_host: send failed", "reboot_id", r.ID, "host_id", host.ID, "error", err)
		ctx, cancel := detached(ctx)
		defer cancel()
		return h.fail(ctx, d, p, r, host, "Could not send the reboot to the agent")
	}
	h.log.Info("reboot_host sent", "reboot_id", r.ID, "host_id", host.ID, "delay_seconds", r.DelaySeconds)
	return nil
}

// undoSent queues a reboot again that was not sent, also when the outcome of its claim is unknown.
func (h *RebootHostHandler) undoSent(ctx context.Context, rebootID string) {
	ctx, cancel := detached(ctx)
	defer cancel()
	if err := h.reboots.UndoSent(ctx, rebootID); err != nil {
		h.log.Warn("reboot_host: failed to return the reboot to the queue", "reboot_id", rebootID, "error", err)
	}
}

func (h *RebootHostHandler) retryOrFail(ctx context.Context, d *database.DB, p RebootHostPayload, r *db.HostReboot, host *models.Host, delay time.Duration, reason string) error {
	if p.Attempt+1 >= maxRebootDispatchAttempts || h.queue == nil {
		return h.fail(ctx, d, p, r, host, reason)
	}
	next := p
	next.Attempt++
	next.Held = false
	task, err := NewRebootHostTask(next)
	if err != nil {
		return err
	}
	_, err = h.queue.Enqueue(task, asynq.ProcessIn(delay))
	if errors.Is(err, asynq.ErrTaskIDConflict) {
		return nil
	}
	if err != nil {
		return err
	}
	h.log.Info("reboot_host: re-queued", "reboot_id", r.ID, "attempt", next.Attempt, "reason", reason)
	return nil
}

func (h *RebootHostHandler) holdBack(p RebootHostPayload, reason string, coordination bool) error {
	if h.queue == nil {
		return nil
	}
	next := p
	next.Wait++
	next.Held = true
	wait := DisruptionWait
	if coordination {
		wait = batchHoldDelay(p.CoordHolds)
		next.CoordHolds++
	}
	task, err := NewRebootHostTask(next)
	if err != nil {
		return err
	}
	_, err = h.queue.Enqueue(task, asynq.ProcessIn(wait))
	if err != nil && !errors.Is(err, asynq.ErrTaskIDConflict) {
		return err
	}
	h.log.Info("reboot_host: held back", "reboot_id", p.RebootID, "retry_in", wait, "reason", reason)
	return nil
}

func (h *RebootHostHandler) fail(ctx context.Context, d *database.DB, p RebootHostPayload, r *db.HostReboot, host *models.Host, reason string) error {
	ended, err := h.reboots.End(ctx, r.ID, r.HostID, store.RebootStatusFailed, reason)
	if err != nil || !ended {
		return err
	}
	EmitRebootEvent(ctx, h.emit, d, p.Host, host, r.ID, store.RebootStatusFailed, reason)
	return nil
}

// EmitRebootEvent sends host_reboot_completed or host_reboot_failed for a finished reboot.
func EmitRebootEvent(ctx context.Context, emit *notifications.Emitter, d *database.DB, contextHost string, host *models.Host, rebootID, status, reason string) {
	if emit == nil || d == nil || host == nil {
		return
	}
	name := host.FriendlyName
	if name == "" && host.Hostname != nil {
		name = *host.Hostname
	}
	ev := notifications.Event{
		Type:          "host_reboot_completed",
		Severity:      "informational",
		Title:         "Host Rebooted - " + name,
		Message:       fmt.Sprintf("Host %q rebooted and reported back.", name),
		ReferenceType: "host",
		ReferenceID:   host.ID,
		Metadata: map[string]interface{}{
			"host_id":   host.ID,
			"host_name": name,
			"reboot_id": rebootID,
			"status":    status,
		},
	}
	if status != store.RebootStatusCompleted {
		ev.Type = "host_reboot_failed"
		ev.Severity = "warning"
		ev.Title = "Reboot Failed - " + name
		ev.Message = fmt.Sprintf("Reboot of host %q did not complete (%s).", name, status)
		if reason != "" {
			ev.Message += " " + reason
			ev.Metadata["error_message"] = reason
		}
	}
	emit.EmitEvent(ctx, d, contextHost, ev)
}

const (
	rebootNotReceivedMsg = "The agent never received the reboot, so the host was not rebooted"
	rebootNoBootMsg      = "The agent accepted the reboot, but the host did not report a new boot within 30 minutes"
)

func (h *PatchRunCleanupHandler) cleanupReboots(ctx context.Context, d *database.DB, contextHost string) error {
	now := time.Now()
	rows, err := d.Queries.MarkHostRebootsTimedOut(ctx, db.MarkHostRebootsTimedOutParams{
		NoBootMessage:      rebootNoBootMsg,
		NotReceivedMessage: rebootNotReceivedMsg,
		SentBefore:         pgtime.From(now.Add(-rebootSentTimeout)),
		DueBefore:          pgtime.From(now.Add(-rebootUndispatchedExpiry)),
	})
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	ctx = hostctx.WithDB(ctx, d)
	hosts := store.NewHostsStore(&hostctx.DBResolver{Default: d})
	for _, r := range rows {
		attrs := []any{"reboot_id", r.ID, "host_id", r.HostID}
		if contextHost != "" {
			attrs = append(attrs, "context", contextHost)
		}
		h.log.Info("patch run cleanup: reboot timed out", attrs...)
		if h.emit == nil {
			continue
		}
		host, err := hosts.GetByID(ctx, r.HostID)
		if err == nil {
			msg := ""
			if r.ErrorMessage != nil {
				msg = *r.ErrorMessage
			}
			EmitRebootEvent(ctx, h.emit, d, contextHost, host, r.ID, store.RebootStatusTimedOut, msg)
		}
	}
	return nil
}
