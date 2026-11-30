package queue

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
)

const (
	// autoPatchTolerance is how late an automatic run may start. Past it, after server
	// downtime or while the host is offline, the run is dropped until the next slot.
	autoPatchTolerance = 30 * time.Minute

	autoPatchModule = "patching_policies"

	autoPatchUniqueWindow = 2 * time.Minute
)

// AutoPatchDispatchHandler creates the runs of policies whose scheduled time has come.
type AutoPatchDispatchHandler struct {
	policies    *store.PatchPoliciesStore
	patchRuns   *store.PatchRunsStore
	db          *database.DB
	poolCache   *hostctx.PoolCache
	queueClient *asynq.Client
	log         *slog.Logger
	now         func() time.Time
}

// NewAutoPatchDispatchHandler creates the dispatcher.
func NewAutoPatchDispatchHandler(policies *store.PatchPoliciesStore, patchRuns *store.PatchRunsStore, db *database.DB, poolCache *hostctx.PoolCache, queueClient *asynq.Client, log *slog.Logger) *AutoPatchDispatchHandler {
	return &AutoPatchDispatchHandler{policies: policies, patchRuns: patchRuns, db: db, poolCache: poolCache, queueClient: queueClient, log: log, now: time.Now}
}

// ProcessTask implements asynq.Handler.
func (h *AutoPatchDispatchHandler) ProcessTask(ctx context.Context, _ *asynq.Task) error {
	forEachDB(ctx, h.db, h.poolCache, func(ctx context.Context, d *database.DB, host string) {
		if !h.poolCache.HostHasModule(host, autoPatchModule) {
			return
		}
		if err := h.dispatch(hostctx.WithDB(ctx, d), d, host); err != nil {
			h.log.Error("auto_patch: dispatch failed", "host", host, "error", err)
		}
	})
	return nil
}

func (h *AutoPatchDispatchHandler) dispatch(ctx context.Context, d *database.DB, contextHost string) error {
	policies, err := h.policies.ListAutoPatchEnabled(ctx)
	if err != nil || len(policies) == 0 {
		return err
	}
	settings, err := d.Queries.GetFirstSettings(ctx)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	loc, err := config.LoadScheduleLocation(settings.Timezone)
	if err != nil {
		return err
	}
	for i := range policies {
		p := &policies[i]
		slot, due := store.AutoPatchConfigOf(p).DueSlot(h.now(), loc, autoPatchTolerance)
		if !due || (p.AutoPatchLastSlot.Valid && !p.AutoPatchLastSlot.Time.Before(slot)) {
			continue
		}
		if err := h.startSlot(ctx, p, slot, contextHost); err != nil {
			h.log.Error("auto_patch: policy not started", "policy_id", p.ID, "slot", slot, "error", err)
		}
	}
	return nil
}

func (h *AutoPatchDispatchHandler) startSlot(ctx context.Context, p *db.PatchPolicy, slot time.Time, contextHost string) error {
	// Read everything before claiming: a failed read leaves the slot for the next tick.
	targets, err := h.policies.AutoPatchTargets(ctx, p.ID)
	if err != nil {
		return err
	}
	awaiting, err := h.policies.HostsAwaitingAutoPatch(ctx)
	if err != nil {
		return err
	}
	claimed, err := h.policies.ClaimAutoPatchSlot(ctx, p, slot)
	if err != nil || !claimed {
		return err
	}

	// Offsets count from the actual start, so a late dispatch does not bunch hosts together.
	start := h.now()
	queued := 0
	for _, t := range targets {
		if t.State != store.AutoPatchHostIncluded || awaiting[t.ID] {
			continue
		}
		runAt := start.Add(time.Duration(queued) * time.Duration(p.AutoPatchStaggerMinutes) * time.Minute)
		if err := h.queueRun(ctx, p, t, slot, runAt, contextHost); err != nil {
			h.log.Error("auto_patch: run not queued", "policy_id", p.ID, "host_id", t.ID, "error", err)
			continue
		}
		queued++
	}
	h.log.Info("auto_patch: policy started", "policy_id", p.ID, "slot", slot, "queued", queued, "skipped", len(targets)-queued)
	return nil
}

func (h *AutoPatchDispatchHandler) queueRun(ctx context.Context, p *db.PatchPolicy, t store.AutoPatchTarget, slot, runAt time.Time, contextHost string) error {
	snapshot, err := json.Marshal(map[string]any{
		"name":             p.Name,
		"patch_delay_type": "immediate",
		"auto_patch":       true,
		"auto_reboot":      p.AutoReboot,
		"scheduled_slot":   slot.Format(time.RFC3339),
	})
	if err != nil {
		return err
	}
	runID := uuid.NewString()
	task, err := NewRunPatchTask(RunPatchPayload{
		HostID:            t.ID,
		Host:              contextHost,
		ApiID:             t.ApiID,
		PatchRunID:        runID,
		PatchType:         "patch_all",
		RebootIfRequired:  p.AutoReboot,
		AutoPatchPolicyID: p.ID,
	})
	if err != nil {
		return err
	}
	if _, err := h.patchRuns.CreateRun(ctx, runID, t.ID, "patch-run-"+runID, "patch_all", nil, nil, nil, false, &runAt, &p.ID, &p.Name, snapshot, nil); err != nil {
		return err
	}
	if _, err := h.queueClient.EnqueueContext(ctx, task, asynq.ProcessAt(runAt)); err != nil {
		_, cancelErr := h.patchRuns.CancelUndispatched(context.WithoutCancel(ctx), runID, "Skipped: the automatic run could not be queued")
		return errors.Join(err, cancelErr)
	}
	return nil
}

const (
	autoPatchSkippedPolicy   = "Skipped: the policy no longer patches this host automatically"
	autoPatchSkippedHost     = "Skipped: automatic patching is not allowed on this host"
	autoPatchSkippedLate     = "Skipped: the host was offline or busy, or the server was down, when the run was due"
	autoPatchSkippedWindows  = "Skipped: automatic patching is not available on Windows"
	autoPatchSkippedDisabled = "Skipped: patch policies are not enabled"
)

// checkAutoPatch decides again, at the moment an automatic run would start, whether it
// still should. Hours can pass between scheduling the first host and patching the last.
func (h *RunPatchHandler) checkAutoPatch(ctx context.Context, p *RunPatchPayload) (bool, error) {
	run, err := h.patchRuns.GetByID(ctx, p.PatchRunID)
	if err != nil {
		return false, err
	}
	if run == nil || (run.Status != "scheduled" && run.Status != "queued") {
		return false, nil
	}
	reason, err := h.autoPatchRefusal(ctx, p, run)
	if err != nil {
		return false, err
	}
	if reason == "" {
		return true, nil
	}
	if _, err := h.patchRuns.CancelUndispatched(ctx, p.PatchRunID, reason); err != nil {
		return false, err
	}
	h.log.Info("run_patch: automatic run skipped", "patch_run_id", p.PatchRunID, "host_id", p.HostID, "reason", reason)
	return false, nil
}

func (h *RunPatchHandler) autoPatchRefusal(ctx context.Context, p *RunPatchPayload, run *db.GetPatchRunByIDRow) (string, error) {
	if !run.ScheduledAt.Valid || time.Since(run.ScheduledAt.Time) > autoPatchTolerance {
		return autoPatchSkippedLate, nil
	}
	if !h.poolCache.HostHasModule(p.Host, autoPatchModule) {
		return autoPatchSkippedDisabled, nil
	}
	if run.HostOsType != nil && store.IsWindowsOSType(*run.HostOsType) {
		return autoPatchSkippedWindows, nil
	}
	policy, err := h.policies.ResolveEffectivePolicy(ctx, run.HostID)
	if err != nil {
		return "", err
	}
	if policy == nil || policy.ID != p.AutoPatchPolicyID || !policy.AutoPatchEnabled {
		return autoPatchSkippedPolicy, nil
	}
	excluded, err := h.policies.IsExcluded(ctx, policy.ID, run.HostID)
	if err != nil {
		return "", err
	}
	if excluded {
		return autoPatchSkippedPolicy, nil
	}
	allowed, err := h.policies.IsAutoPatchHostAllowed(ctx, run.HostID)
	if err != nil {
		return "", err
	}
	if !allowed {
		return autoPatchSkippedHost, nil
	}
	// The host still gets patched; only the reboot is withheld.
	p.RebootIfRequired = p.RebootIfRequired && policy.AutoReboot && !h.rebootBlocked[strings.ToLower(run.HostID)]
	return "", nil
}
