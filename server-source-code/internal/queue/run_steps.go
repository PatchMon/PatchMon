package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/alerts"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/hypervisor"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// TypeAdvanceRunSteps moves runs with actions on, sends guest jobs and removes snapshots that are due.
const TypeAdvanceRunSteps = "advance_run_steps"

const (
	snapshotUnknownLimit = 30 * time.Minute
	guestOfflineLimit    = 15 * time.Minute
	guestMoveLimit       = 20 * time.Minute
	nodeAwayLimit        = 2 * time.Minute
	healthLimit          = 30 * time.Minute
	runStepsUniqueWindow = 5 * time.Minute
	maxStepsPerAdvance   = 12
	guestProofTTLSeconds = 120

	storageHighPercent  = 90
	storageClearPercent = 88
	storagesPerNode     = 50
	maxStorages         = 1000

	alertSnapshotOverdue = "guest_snapshot_overdue"
	alertStorageHigh     = "guest_storage_high"
	alertSnapshotStuck   = "guest_snapshot_stuck"

	alertOncePer      = 24 * time.Hour
	alertStuckOncePer = time.Hour

	stuckGuideURL = "https://patchmon.net/docs/patchmon-admin-guide#if-a-snapshot-task-was-interrupted"
)

// RunStepsPayload names a context and, when set, one run in it.
type RunStepsPayload struct {
	Host  string `json:"host,omitempty"`
	RunID string `json:"run_id,omitempty"`
}

// EnqueueRunSteps queues work on a run's steps, or on every open step and job of the context when runID is empty.
func EnqueueRunSteps(q taskEnqueuer, contextHost, runID string) error {
	b, err := json.Marshal(RunStepsPayload{Host: contextHost, RunID: runID})
	if err != nil {
		return err
	}
	_, err = q.Enqueue(asynq.NewTask(TypeAdvanceRunSteps, b, asynq.Queue(QueueContextWork), asynq.MaxRetry(2)))
	return err
}

type runStepAgents interface {
	taskJSONSender
}

// RunStepsHandler runs the steps around a patch run. Every step is one transaction that holds the run's row and
// changes it only from the state it was read in, so running it twice, or after a restart, is harmless.
type RunStepsHandler struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	agents    runStepAgents
	patch     *RunPatchHandler
	emit      *notifications.Emitter
	log       *slog.Logger
	now       func() time.Time
}

// NewRunStepsHandler creates the handler. patch sends the run to the guest once its steps are done.
func NewRunStepsHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, registry *agentregistry.Registry, patch *RunPatchHandler, emit *notifications.Emitter, log *slog.Logger) *RunStepsHandler {
	if log == nil {
		log = slog.Default()
	}
	h := &RunStepsHandler{defaultDB: defaultDB, poolCache: poolCache, patch: patch, emit: emit, log: log, now: func() time.Time { return time.Now().UTC() }}
	if registry != nil {
		h.agents = registry
	}
	return h
}

// ProcessTask implements asynq.Handler. Without a payload it sweeps every context.
func (h *RunStepsHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	if h.agents == nil {
		return nil
	}
	if len(t.Payload()) == 0 {
		sweepContexts(ctx, TypeAdvanceRunSteps, h.defaultDB, h.poolCache, h.log, func(ctx context.Context, d *database.DB, host string) {
			if err := h.Sweep(hostctx.WithDB(ctx, d), d, host); err != nil {
				h.log.Warn("run steps: sweep failed", "context", host, "error", err)
			}
		})
		return nil
	}
	var p RunStepsPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return fmt.Errorf("run steps payload: %v: %w", err, asynq.SkipRetry)
	}
	ctx, d, err := resolveDBForHost(ctx, p.Host, h.defaultDB, h.poolCache)
	if err != nil {
		return err
	}
	ctx = hostctx.WithDB(ctx, d)
	if p.RunID == "" {
		return h.Sweep(ctx, d, p.Host)
	}
	return errors.Join(h.advance(ctx, d, p.Host, p.RunID), h.sendJobs(ctx, d, p.Host))
}

func (h *RunStepsHandler) jobs(d *database.DB) *store.GuestSnapshotsStore {
	return store.NewGuestSnapshotsStore(d)
}

// Sweep does everything that is due in one context.
func (h *RunStepsHandler) Sweep(ctx context.Context, d *database.DB, contextHost string) error {
	jobs := h.jobs(d)
	var errs []error
	errs = append(errs, jobs.Expire(ctx, h.now()), jobs.Settle(ctx, h.now()))
	runs, err := d.Queries.ListRunsWithOpenSteps(ctx)
	errs = append(errs, err)
	for _, id := range runs {
		if err := h.advance(ctx, d, contextHost, id); err != nil {
			errs = append(errs, fmt.Errorf("run %s: %w", id, err))
		}
	}
	errs = append(errs, h.sendJobs(ctx, d, contextHost), h.snapshotAlerts(ctx, d, contextHost))
	return errors.Join(errs...)
}

type contextAgents struct {
	reg         taskAgents
	contextHost string
}

func (a contextAgents) Online(apiID string) bool {
	return apiID != "" && agentInTaskScope(a.reg, apiID, a.contextHost)
}

func (a contextAgents) HasCapability(apiID, capability string) bool {
	return a.Online(apiID) && a.reg.Get(apiID).HasCapability(capability)
}

func (h *RunStepsHandler) agentsIn(contextHost string) contextAgents {
	return contextAgents{reg: h.agents, contextHost: contextHost}
}

// sendJobs sends each waiting job whose node is connected. A job is claimed first, so two servers never both send
// it, and a node is never asked to make or remove two snapshots at once. The jobs a node has no place for yet stay queued.
func (h *RunStepsHandler) sendJobs(ctx context.Context, d *database.DB, contextHost string) error {
	jobs := h.jobs(d)
	queued, err := jobs.Queued(ctx, h.now())
	if err != nil {
		return err
	}
	if len(queued) == 0 {
		return nil
	}
	reads, err := jobs.ReadsUnderWay(ctx)
	if err != nil {
		return err
	}
	in := h.agentsIn(contextHost)
	var full []string
	for _, j := range queued {
		if !in.HasCapability(j.NodeApiID, hypervisor.CapabilityGuestJobs) {
			continue
		}
		if j.Op == store.GuestJobReadProof && !in.HasCapability(j.HostApiID, hypervisor.CapabilityGuestProof) {
			continue
		}
		read := store.IsGuestRead(j.Op)
		if read && reads[j.NodeHostID] >= store.MaxGuestReads {
			full = append(full, j.ID)
			continue
		}
		job, err := jobs.Claim(ctx, j.ID, j.Op, h.now())
		if err != nil {
			return err
		}
		if job == nil {
			if read {
				full = append(full, j.ID)
			}
			continue
		}
		if read {
			reads[j.NodeHostID]++
		}
		if j.Op == store.GuestJobReadProof && job.Proof != nil {
			err = sendJSONInTaskScope(h.agents, j.HostApiID, contextHost, map[string]any{"type": "guest_proof", "proof": *job.Proof, "ttl_seconds": guestProofTTLSeconds})
		}
		if err == nil {
			err = sendJSONInTaskScope(h.agents, j.NodeApiID, contextHost, json.RawMessage(job.Request))
		}
		if err != nil {
			h.log.Warn("run steps: could not send a guest job; it stays queued", "job_id", j.ID, "op", j.Op, "error", err)
			if err := jobs.Unclaim(ctx, j.ID); err != nil {
				return err
			}
			if read {
				reads[j.NodeHostID]--
			}
		}
	}
	return jobs.KeepQueued(ctx, full, h.now())
}

// stepRun is one run held in a transaction.
type stepRun struct {
	db.LockPatchRunForStepsRow
	h           *RunStepsHandler
	q           *db.Queries
	d           *database.DB
	contextHost string
	now         time.Time
	action      hypervisor.Action
	steps       map[string]db.PatchRunStep
	after       []func(context.Context)
	patchNow    bool
}

func (h *RunStepsHandler) advance(ctx context.Context, d *database.DB, contextHost, runID string) error {
	for range maxStepsPerAdvance {
		var r *stepRun
		moved := false
		err := h.jobs(d).Tx(ctx, func(q *db.Queries) error {
			row, err := q.LockPatchRunForSteps(ctx, runID)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			r = &stepRun{LockPatchRunForStepsRow: row, h: h, q: q, d: d, contextHost: contextHost, now: h.now(), steps: map[string]db.PatchRunStep{}}
			moved, err = r.move(ctx)
			return err
		})
		if err != nil || r == nil {
			return err
		}
		for _, f := range r.after {
			f(ctx)
		}
		if r.patchNow {
			if moved, err = h.startPatch(ctx, d, contextHost, r); err != nil {
				return err
			}
		}
		if !moved {
			return nil
		}
	}
	return nil
}

func open(s db.PatchRunStep) bool { return s.Status == "pending" || s.Status == "running" }

func (r *stepRun) move(ctx context.Context) (bool, error) {
	steps, err := r.q.ListPatchRunSteps(ctx, r.ID)
	if err != nil {
		return false, err
	}
	anyOpen := false
	for _, s := range steps {
		r.steps[s.Kind] = s
		anyOpen = anyOpen || open(s)
	}
	if !anyOpen || r.Phase == nil {
		return false, nil
	}
	actions, err := hypervisor.ParseActions(r.Actions)
	action := hypervisor.SnapshotAction(actions)
	if (err != nil || action == nil) && *r.Phase == "pre" && r.Status == "running" {
		why, err := r.reason(ctx, hypervisor.SnapshotFailed)
		if err != nil {
			return false, err
		}
		return false, r.end(ctx, "failed", why, "The actions stored with this run hold no snapshot, so nothing was patched.")
	}
	if err != nil || action == nil {
		return false, r.q.SkipOpenPatchRunSteps(ctx, db.SkipOpenPatchRunStepsParams{PatchRunID: r.ID, Now: tz(r.now)})
	}
	r.action = *action
	switch *r.Phase {
	case "pre":
		if r.Status != "running" {
			return false, r.leavePre(ctx)
		}
		if r.DispatchDeadline.Valid && r.DispatchDeadline.Time.Before(r.now) {
			why, err := r.reason(ctx, hypervisor.WindowClosed)
			if err != nil {
				return false, err
			}
			return false, r.end(ctx, "timed_out", why, store.WindowClosedMessage)
		}
		if stuck, err := store.StuckSnapshotOf(ctx, r.q, r.HostID); err != nil {
			return false, err
		} else if stuck != nil {
			if follows, err := r.followsGuest(ctx, *stuck); err != nil {
				return false, err
			} else if follows {
				return r.guestCheck(ctx, r.steps[store.StepGuestCheck])
			}
			return false, r.end(ctx, "failed", stuckReason(*stuck), stuckText(*stuck))
		}
		if s := r.steps[store.StepGuestCheck]; open(s) {
			return r.guestCheck(ctx, s)
		}
		if s := r.steps[store.StepGuestSnapshot]; open(s) {
			return r.guestSnapshot(ctx, s)
		}
		r.patchNow = true
		return false, nil
	case "patch":
		if r.Status == "running" {
			return false, nil
		}
		n, err := r.q.StartPostPhase(ctx, r.ID)
		return n > 0, err
	case "post":
		return false, r.health(ctx, r.steps[store.StepHealthCheck])
	}
	return false, nil
}

// followsGuest reports whether the run is about to prove the guest on another node than the one that reported it stuck.
func (r *stepRun) followsGuest(ctx context.Context, s db.GuestSnapshot) (bool, error) {
	if !open(r.steps[store.StepGuestCheck]) {
		return false, nil
	}
	g, err := hypervisor.VerifiedGuest(ctx, r.q, r.HostID)
	if errors.Is(err, hypervisor.ErrNotVerified) {
		return false, nil
	}
	return err == nil && g.ByProof() && g.NodeID() != deref(s.NodeHostID), err
}

func stuckReason(s db.GuestSnapshot) hypervisor.Reason {
	why := hypervisor.Reason{Code: deref(s.StuckCode), HostID: deref(s.HostID), HostName: s.HostName, NodeID: deref(s.NodeHostID), NodeName: s.NodeName, IDLabel: s.IDLabel, ExternalID: s.ExternalID}
	switch why.Code {
	case hypervisor.GuestLocked:
		why.Code = hypervisor.GuestLeftLocked
	case hypervisor.GuestPaused:
		why.Code = hypervisor.GuestLeftPaused
	case hypervisor.TaskHanging:
		since := s.StuckAt.Time.UTC()
		why.Since = &since
	}
	return why
}

func stuckText(s db.GuestSnapshot) string {
	guest, left := fmt.Sprintf("%s (%s %s on %s)", s.HostName, s.IDLabel, s.ExternalID, s.NodeName), "locked"
	switch deref(s.StuckCode) {
	case hypervisor.TaskHanging:
		return fmt.Sprintf("A snapshot task for %s has been running since %s and does not end. The guest may be frozen. PatchMon does not stop the task and patches nothing on this host until it has ended.",
			guest, s.StuckAt.Time.UTC().Format("2 Jan 2006, 15:04 UTC"))
	case hypervisor.GuestFrozen:
		return "After a snapshot, the file systems of " + guest + " may still be frozen, so programs in it cannot write. PatchMon does not repair this and patches nothing on this host until they are thawed."
	case hypervisor.GuestPaused:
		left = "paused"
	}
	return "An interrupted snapshot left " + guest + " " + left + ". PatchMon does not repair this itself and will not patch the host until someone has."
}

func tz(t time.Time) pgtype.Timestamptz { return pgtime.FromPtrTz(&t) }

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (r *stepRun) reason(ctx context.Context, code string) (hypervisor.Reason, error) {
	return hypervisor.Describe(ctx, r.q, r.HostID, code)
}

func (r *stepRun) failCode(ctx context.Context, s db.PatchRunStep, code string, detail *string, certain bool) (bool, error) {
	why, err := r.reason(ctx, code)
	if err != nil {
		return false, err
	}
	return r.fail(ctx, s, why, detail, certain)
}

// What a run says when it ends before patching. People who may not see hypervisors can read a run, so these never name
// a node, storage or guest; the step's detail does.
const (
	noSnapshotMessage   = "The snapshot before patching could not be taken."
	guestOfflineMessage = "The host's agent was offline when patching should have started."
)

func runMessage(code string) string {
	switch code {
	case hypervisor.WindowClosed:
		return store.WindowClosedMessage
	case hypervisor.GuestOffline:
		return guestOfflineMessage
	}
	return noSnapshotMessage
}

// leavePre ends the steps of a run that will not patch. Its snapshot, if one is made after all, is removed.
func (r *stepRun) leavePre(ctx context.Context) error {
	if err := r.q.SkipOpenPatchRunSteps(ctx, db.SkipOpenPatchRunStepsParams{PatchRunID: r.ID, Now: tz(r.now)}); err != nil {
		return err
	}
	if _, err := store.WithdrawRunJobs(ctx, r.q, r.ID, hypervisor.WindowClosed, r.now); err != nil {
		return err
	}
	_, err := r.q.ReleaseUnusedRunSnapshot(ctx, db.ReleaseUnusedRunSnapshotParams{PatchRunID: &r.ID, Now: tz(r.now)})
	return err
}

// end finishes a run that never reached the guest.
func (r *stepRun) end(ctx context.Context, status string, why hypervisor.Reason, detail string) error {
	code, noted := why.Code, false
	for _, kind := range []string{store.StepGuestCheck, store.StepGuestSnapshot} {
		if s := r.steps[kind]; open(s) {
			if _, err := r.q.FinishPatchRunStep(ctx, db.FinishPatchRunStepParams{ID: s.ID, Status: "failed", Code: &code, Detail: &detail, Params: stepParams(why), Now: tz(r.now)}); err != nil {
				return err
			}
			noted = true
			break
		}
	}
	n, err := r.q.EndPatchRunBeforePatch(ctx, db.EndPatchRunBeforePatchParams{ID: r.ID, Status: status, ErrorMessage: runMessage(code)})
	if err != nil {
		return err
	}
	if n > 0 {
		r.after = append(r.after, func(ctx context.Context) {
			EmitPatchRunFailed(ctx, r.h.emit, r.d, r.contextHost, r.ID, r.HostID, r.HostName, r.PolicyName, status, detail)
		})
	}
	if err := r.leavePre(ctx); err != nil || noted {
		return err
	}
	// Both pre steps had already ended, so the reason goes on the one that was left.
	_, err = r.q.SetSkippedStepReason(ctx, db.SetSkippedStepReasonParams{PatchRunID: r.ID, Code: &code, Detail: &detail, Params: stepParams(why)})
	return err
}

// fail applies the policy's failure rule. With certain false nobody knows whether the guest is being snapshotted, so
// the run ends whatever the policy says.
func (r *stepRun) fail(ctx context.Context, s db.PatchRunStep, why hypervisor.Reason, detail *string, certain bool) (bool, error) {
	message := why.Message(true)
	if detail != nil && *detail != "" {
		message += " " + *detail
	}
	if r.action.OnFailure != hypervisor.OnFailureContinue || !certain {
		return false, r.end(ctx, "failed", why, message)
	}
	n, err := r.q.FinishPatchRunStep(ctx, db.FinishPatchRunStepParams{ID: s.ID, Status: "warned", Code: &why.Code, Detail: &message, Params: stepParams(why), Now: tz(r.now)})
	if err != nil || n == 0 {
		return false, err
	}
	if snap := r.steps[store.StepGuestSnapshot]; s.Kind == store.StepGuestCheck && open(snap) {
		_, err = r.q.FinishPatchRunStep(ctx, db.FinishPatchRunStepParams{ID: snap.ID, Status: "skipped", Code: &why.Code, Now: tz(r.now)})
	}
	return true, err
}

func stepParams(why hypervisor.Reason) []byte {
	b, _ := json.Marshal(why.Params(true))
	return b
}

func (r *stepRun) setJob(ctx context.Context, s db.PatchRunStep, jobID, snapshotID *string) error {
	n, err := r.q.SetPatchRunStepJob(ctx, db.SetPatchRunStepJobParams{ID: s.ID, JobID: jobID, SnapshotID: snapshotID, FromJobID: s.JobID})
	if err == nil && n == 0 {
		err = fmt.Errorf("step %s changed while it was held", s.ID)
	}
	return err
}

func (r *stepRun) start(ctx context.Context, s *db.PatchRunStep, deadline pgtype.Timestamptz) error {
	if s.Status == "running" {
		return nil
	}
	at := tz(r.now)
	if s.Kind == store.StepGuestCheck && s.StartedAt.Valid {
		at = s.StartedAt
	}
	_, err := r.q.StartPatchRunStep(ctx, db.StartPatchRunStepParams{ID: s.ID, Now: at, DeadlineAt: deadline})
	s.Status, s.StartedAt = "running", at
	return err
}

func (r *stepRun) guest(ctx context.Context) (hypervisor.ActionGuest, *hypervisor.Reason, error) {
	g, err := hypervisor.VerifiedGuest(ctx, r.q, r.HostID)
	if !errors.Is(err, hypervisor.ErrNotVerified) {
		return g, nil, err
	}
	why, err := hypervisor.Readiness(ctx, r.q, r.h.agentsIn(r.contextHost), r.now, []string{r.HostID})
	if err != nil {
		return g, nil, err
	}
	lost, known := why[r.HostID]
	if !known {
		lost, err = r.reason(ctx, hypervisor.LinkChanged)
	}
	return g, &lost, err
}

func guestLeft(code string) bool {
	return code == hypervisor.GuestGone || code == hypervisor.GuestNotHere
}

func (r *stepRun) mayStillMove(ctx context.Context) (bool, error) {
	s := r.steps[store.StepGuestCheck]
	if !s.DeadlineAt.Valid {
		_, err := r.q.SetPatchRunStepDeadline(ctx, db.SetPatchRunStepDeadlineParams{ID: s.ID, DeadlineAt: tz(r.now.Add(guestMoveLimit))})
		return true, err
	}
	return r.now.Before(s.DeadlineAt.Time), nil
}

func (r *stepRun) awaitMove(ctx context.Context, s db.PatchRunStep) (bool, error) {
	if ok, err := r.mayStillMove(ctx); err != nil || ok {
		return false, err
	}
	return r.failCode(ctx, s, hypervisor.GuestGone, nil, true)
}

func (r *stepRun) proveAgain(ctx context.Context, s db.PatchRunStep) (bool, error) {
	if ok, err := r.mayStillMove(ctx); err != nil {
		return false, err
	} else if !ok {
		return r.failCode(ctx, s, hypervisor.LinkChanged, nil, true)
	}
	return true, r.q.RestartGuestSteps(ctx, r.ID)
}

// awaitNode keeps the first step waiting while its node is not connected, until nodeAwayLimit after since. A node that
// has just come back has the rest of that time to send its guest list.
func (r *stepRun) awaitNode(ctx context.Context, s db.PatchRunStep, why hypervisor.Reason, since time.Time) (bool, error) {
	until := since.Add(nodeAwayLimit)
	held := s.Status == "pending" && s.DeadlineAt.Valid
	if held {
		until = s.DeadlineAt.Time
	}
	if why.Code != hypervisor.NodeOffline && (!held || why.Code != hypervisor.InventoryStale) || !r.now.Before(until) {
		return false, nil
	}
	if held && deref(s.Code) == why.Code {
		return true, nil
	}
	detail := why.Message(true) + " PatchMon waits up to 2 minutes for it."
	n, err := r.q.HoldPatchRunStep(ctx, db.HoldPatchRunStepParams{ID: s.ID, Code: &why.Code, Detail: &detail, Params: stepParams(why), DeadlineAt: tz(until), FromJobID: s.JobID})
	return n > 0, err
}

// neverSent handles a job of the first step that was not sent in time, because an agent was away for a moment. It waits
// for the node, or asks again when the agents are back. handled is false when the job failed for another reason.
func (r *stepRun) neverSent(ctx context.Context, s db.PatchRunStep, job *db.GuestJob) (handled, moved bool, err error) {
	if job.Status != "timed_out" || job.SentAt.Valid {
		return false, false, nil
	}
	// Agents that keep leaving do not hold the run for ever, so the step keeps its first start.
	inTime := r.now.Sub(s.StartedAt.Time) < guestMoveLimit
	in := r.h.agentsIn(r.contextHost)
	why, err := hypervisor.Readiness(ctx, r.q, in, r.now, []string{r.HostID})
	if err != nil {
		return false, false, err
	}
	w, notReady := why[r.HostID]
	switch {
	case w.Code == hypervisor.NodeOffline:
		if inTime {
			if waits, err := r.awaitNode(ctx, s, w, job.CreatedAt.Time); err != nil || waits {
				return true, false, err
			}
		}
		moved, err = r.fail(ctx, s, w, nil, true)
		return true, moved, err
	case !notReady && inTime && in.Online(r.ApiID):
		return true, true, r.q.RestartGuestSteps(ctx, r.ID)
	}
	return false, false, nil
}

func (r *stepRun) ask(ctx context.Context, s db.PatchRunStep, g hypervisor.ActionGuest) error {
	var id string
	var err error
	if g.ByProof() {
		if open, err := store.ProofUnderWay(ctx, r.q, r.HostID); err != nil || open != "" {
			return err
		}
		id, err = store.StartProof(ctx, r.q, r.now, g.ForProof(), store.ProofFor{RunID: &r.ID})
	} else {
		id, err = store.StartCheck(ctx, r.q, r.now, g, r.ID)
	}
	if err != nil || id == "" {
		return err
	}
	return r.setJob(ctx, s, &id, nil)
}

func (r *stepRun) jobFailed(ctx context.Context, s db.PatchRunStep, job *db.GuestJob) (bool, error) {
	code := hypervisor.ProofFailed
	if job.Code != nil {
		code = *job.Code
	}
	switch {
	case job.Op == store.GuestJobReadProof && !r.h.agentsIn(r.contextHost).Online(r.ApiID):
		code = hypervisor.GuestOffline
	case code == hypervisor.SnapshotTimeout:
		code = hypervisor.NodeNoAnswer
	case code == hypervisor.SnapshotFailed:
		code = hypervisor.CheckFailed
	case code == hypervisor.IdentityChanged:
		code = hypervisor.LinkChanged
	}
	return r.failCode(ctx, s, code, job.Error, code == hypervisor.GuestLocked || !hypervisor.LeavesStuck(code))
}

func (r *stepRun) guestCheck(ctx context.Context, s db.PatchRunStep) (bool, error) {
	if s.Status == "pending" {
		why, err := hypervisor.Readiness(ctx, r.q, r.h.agentsIn(r.contextHost), r.now, []string{r.HostID})
		if err != nil {
			return false, err
		}
		if w, notReady := why[r.HostID]; notReady {
			if waits, err := r.awaitNode(ctx, s, w, r.now); err != nil || waits {
				return false, err
			}
			return r.fail(ctx, s, w, nil, true)
		}
		node, err := r.q.GetLinkedNodeID(ctx, r.HostID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return false, err
		}
		if err == nil {
			if busy, err := r.q.HostIsPatchingOrRebooting(ctx, node); err != nil {
				return false, err
			} else if busy {
				return r.failCode(ctx, s, hypervisor.NodeBusy, nil, true)
			}
		}
		if err := r.start(ctx, &s, pgtype.Timestamptz{}); err != nil {
			return false, err
		}
	}
	var job *db.GuestJob
	if s.JobID != nil {
		var err error
		if job, err = r.job(ctx, s); err != nil || job == nil {
			return false, err
		}
		if handled, moved, err := r.neverSent(ctx, s, job); err != nil || handled {
			return moved, err
		}
	}
	g, lost, err := r.guest(ctx)
	if err != nil {
		return false, err
	}
	code := ""
	if job != nil && job.Status != "succeeded" {
		code = deref(job.Code)
	}
	switch {
	case lost == nil && job == nil:
		return false, r.ask(ctx, s, g)
	case lost == nil && deref(job.GuestID) != g.GuestID():
		return r.proveAgain(ctx, s)
	case guestLeft(code):
		return r.awaitMove(ctx, s)
	case job != nil && job.Status != "succeeded":
		return r.jobFailed(ctx, s, job)
	case lost != nil && lost.Code == hypervisor.GuestGone:
		return r.awaitMove(ctx, s)
	case lost != nil:
		return r.fail(ctx, s, *lost, nil, true)
	case job.Op == store.GuestJobReadProof:
		id, err := store.StartCheck(ctx, r.q, r.now, g, r.ID)
		if err != nil {
			return false, err
		}
		return false, r.setJob(ctx, s, &id, nil)
	}
	n, err := r.q.FinishPatchRunStep(ctx, db.FinishPatchRunStepParams{ID: s.ID, Status: "succeeded", Now: tz(r.now)})
	return n > 0, err
}

// job returns the step's job once it has ended.
func (r *stepRun) job(ctx context.Context, s db.PatchRunStep) (*db.GuestJob, error) {
	if s.JobID == nil {
		return nil, nil
	}
	j, err := r.q.GetGuestJob(ctx, *s.JobID)
	if errors.Is(err, pgx.ErrNoRows) {
		// A job goes with its node when that is removed from PatchMon.
		return &db.GuestJob{Status: "failed", Code: strPtr(hypervisor.NodeOffline)}, nil
	}
	if err != nil {
		return nil, err
	}
	switch j.Status {
	case "succeeded", "failed", "timed_out":
		return &j, nil
	}
	return nil, nil
}

func (r *stepRun) keepUntil() time.Time {
	days := r.action.KeepDays
	if days < 1 || days > hypervisor.MaxKeepDays {
		days = hypervisor.DefaultKeepDays
	}
	return r.now.Add(time.Duration(days) * 24 * time.Hour)
}

func (r *stepRun) provedGuest(ctx context.Context) (string, error) {
	id := r.steps[store.StepGuestCheck].JobID
	if id == nil {
		return "", nil
	}
	job, err := r.q.GetGuestJob(ctx, *id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return deref(job.GuestID), err
}

// canFreeze is what the check of this run said about freezing g, or nil when it said nothing.
func (r *stepRun) canFreeze(ctx context.Context, g hypervisor.ActionGuest) (*bool, error) {
	id := r.steps[store.StepGuestCheck].JobID
	if id == nil {
		return nil, nil
	}
	job, err := r.q.GetGuestJob(ctx, *id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (job.Op != store.GuestJobCheck || job.Result == nil || deref(job.PatchRunID) != r.ID || deref(job.GuestID) != g.GuestID() || job.NodeHostID != g.NodeID())) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var res store.GuestCheckResult
	err = json.Unmarshal(job.Result, &res)
	return res.CanFreeze, err
}

func (r *stepRun) guestSnapshot(ctx context.Context, s db.PatchRunStep) (bool, error) {
	g, lost, err := r.guest(ctx)
	if err != nil {
		return false, err
	}
	proved, err := r.provedGuest(ctx)
	if err != nil {
		return false, err
	}
	moved := lost == nil && proved != g.GuestID()
	left := lost != nil && lost.Code == hypervisor.GuestGone
	if s.Status == "running" && s.SnapshotID != nil {
		snap, err := r.q.GetGuestSnapshot(ctx, *s.SnapshotID)
		if err != nil {
			return false, err
		}
		ours := snap.RunID == r.ID
		code := hypervisor.SnapshotFailed
		if snap.LastCode != nil {
			code = *snap.LastCode
		}
		if snap.NodeHostID == nil && snap.State != "present" && snap.State != "failed" {
			return r.failCode(ctx, s, hypervisor.NodeOffline, nil, false)
		}
		switch snap.State {
		case "creating":
			if ours && (moved || lost != nil) {
				why := hypervisor.LinkChanged
				if lost != nil {
					why = lost.Code
				}
				if n, err := store.WithdrawRunJobs(ctx, r.q, r.ID, why, r.now); err != nil || n > 0 {
					return n > 0, err
				}
			}
			return r.waitForSnapshot(ctx, s, snap)
		case "deleting":
			return r.waitForSnapshot(ctx, s, snap)
		case "present":
			switch {
			case ours:
				return r.haveSnapshot(ctx, s, snap)
			case s.JobID != nil:
				return r.reuse(ctx, s, snap, moved, left)
			case snap.AskAt.Valid || snap.StuckCode != nil || snap.ThawNeeded:
				return r.waitForSnapshot(ctx, s, snap)
			case snap.NextAttemptAt.Valid && code == hypervisor.ProviderBusy && r.now.Sub(s.StartedAt.Time) < store.SnapshotBusyLimit:
				if r.now.Before(snap.NextAttemptAt.Time) {
					return false, nil
				}
			case snap.NextAttemptAt.Valid && moved:
				return r.proveAgain(ctx, s)
			case snap.NextAttemptAt.Valid && (guestLeft(code) || left):
				return r.awaitMove(ctx, s)
			case snap.NextAttemptAt.Valid:
				detail := notRemovedText(snap)
				if snap.LastError != nil {
					detail += " " + *snap.LastError
				}
				return r.failCode(ctx, s, hypervisor.OldSnapshotKept, &detail, true)
			}
		case "failed":
			switch {
			case !ours:
			case moved:
				return r.proveAgain(ctx, s)
			case guestLeft(code) || left:
				return r.awaitMove(ctx, s)
			case code == hypervisor.IdentityChanged:
				return r.failCode(ctx, s, hypervisor.LinkChanged, snap.LastError, true)
			default:
				return r.failCode(ctx, s, code, snap.LastError, true)
			}
		}
	}
	switch {
	case moved:
		return r.proveAgain(ctx, s)
	case left:
		return r.awaitMove(ctx, s)
	case lost != nil:
		return r.fail(ctx, s, *lost, nil, true)
	}
	if err := r.start(ctx, &s, pgtype.Timestamptz{}); err != nil {
		return false, err
	}
	live, err := r.q.ListLiveGuestSnapshotsForHost(ctx, &r.HostID)
	if err != nil {
		return false, err
	}
	for _, snap := range live {
		if !store.SnapshotIsOf(snap, g) {
			continue
		}
		// A person or the clean-up may be removing it right now, and has checked already that no run uses it.
		if snap, err = r.q.LockGuestSnapshot(ctx, snap.ID); err != nil {
			return false, err
		}
		if !slices.Contains([]string{"creating", "present", "deleting"}, snap.State) || (snap.NodeHostID == nil && snap.State != "present") {
			continue
		}
		if snap.State == "present" && deref(snap.NodeHostID) != g.NodeID() {
			if !g.ByProof() {
				continue
			}
			if here, err := store.MoveSnapshot(ctx, r.q, &snap, g, r.now); err != nil {
				return false, err
			} else if !here {
				continue
			}
		}
		switch {
		case snap.State != "present":
			return false, r.setJob(ctx, s, nil, &snap.ID)
		case snap.Healthy != nil && *snap.Healthy:
			if err := store.DeleteSnapshot(ctx, r.q, snap, r.now); err != nil {
				return false, err
			}
			return false, r.setJob(ctx, s, nil, &snap.ID)
		}
		jobID, err := store.AskAboutSnapshot(ctx, r.q, r.now, snap, r.ID)
		if err != nil {
			return false, err
		}
		return false, r.setJob(ctx, s, &jobID, &snap.ID)
	}
	canFreeze, err := r.canFreeze(ctx, g)
	if err != nil {
		return false, err
	}
	queueUntil := r.now.Add(store.SnapshotQueueWait)
	if r.DispatchDeadline.Valid && r.DispatchDeadline.Time.Before(queueUntil) {
		queueUntil = r.DispatchDeadline.Time
	}
	snapshotID, jobID, ok, err := store.StartSnapshot(ctx, r.q, r.now, g, r.ID, r.keepUntil(), queueUntil, canFreeze)
	if err != nil {
		return false, err
	}
	if !ok {
		older, err := r.q.GetLiveSnapshotOfGuest(ctx, db.GetLiveSnapshotOfGuestParams{NodeHostID: g.NodeID(), ExternalID: g.Identity().ExternalID})
		if err == nil {
			err = r.setJob(ctx, s, nil, &older.ID)
		}
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return false, err
		}
		return r.failCode(ctx, s, hypervisor.SnapshotExists, nil, true)
	}
	return false, r.setJob(ctx, s, &jobID, &snapshotID)
}

// reuse keeps the snapshot of an earlier run that did not end well, because it holds the last good state, once its node says
// that it is still there.
func (r *stepRun) reuse(ctx context.Context, s db.PatchRunStep, snap db.GuestSnapshot, moved, left bool) (bool, error) {
	job, err := r.job(ctx, s)
	if err != nil || job == nil {
		return false, err
	}
	code := deref(job.Code)
	var res struct {
		State string `json:"state"`
	}
	if job.Status == "succeeded" {
		if err := json.Unmarshal(job.Result, &res); err != nil {
			return false, err
		}
	}
	switch {
	case moved:
		return r.proveAgain(ctx, s)
	case guestLeft(code) || left:
		return r.awaitMove(ctx, s)
	case job.Status != "succeeded":
		return r.jobFailed(ctx, s, job)
	case res.State == "failed":
		return r.failCode(ctx, s, hypervisor.SnapshotFailed, nil, true)
	case res.State != "ready":
		return r.failCode(ctx, s, hypervisor.GuestLocked, nil, true)
	}
	if _, err := r.q.ExtendSnapshot(ctx, db.ExtendSnapshotParams{ID: snap.ID, DeleteAfter: tz(r.keepUntil())}); err != nil {
		return false, err
	}
	return r.haveSnapshot(ctx, s, snap)
}

// waitForSnapshot gives up once nobody has known the snapshot's state for snapshotUnknownLimit.
func (r *stepRun) waitForSnapshot(ctx context.Context, s db.PatchRunStep, snap db.GuestSnapshot) (bool, error) {
	unknown := snap.State == "creating" && snap.LastCode != nil && *snap.LastCode != hypervisor.ProviderBusy
	switch {
	case !s.DeadlineAt.Valid && (unknown || snap.RunID != r.ID):
		_, err := r.q.SetPatchRunStepJob(ctx, db.SetPatchRunStepJobParams{ID: s.ID, JobID: s.JobID, FromJobID: s.JobID, DeadlineAt: tz(r.now.Add(snapshotUnknownLimit))})
		return false, err
	case s.DeadlineAt.Valid && !r.now.Before(s.DeadlineAt.Time):
		return r.failCode(ctx, s, hypervisor.SnapshotTimeout, nil, false)
	}
	return false, nil
}

func (r *stepRun) haveSnapshot(ctx context.Context, s db.PatchRunStep, snap db.GuestSnapshot) (bool, error) {
	n, err := r.q.FinishPatchRunStep(ctx, db.FinishPatchRunStepParams{ID: s.ID, Status: "succeeded", SnapshotID: &snap.ID, Now: tz(r.now)})
	return n > 0, err
}

// startPatch sends the run to the guest. The state change repeats every condition, so nothing that happened since the
// steps ended can let a patch start while a snapshot is being made or its state is unknown.
func (h *RunStepsHandler) startPatch(ctx context.Context, d *database.DB, contextHost string, r *stepRun) (bool, error) {
	if h.patch == nil {
		return false, nil
	}
	if h.patch.guard != nil {
		if reason := h.patch.guard(ctx, r.HostID); reason != "" {
			_, err := h.patch.patchRuns.Cancel(ctx, r.ID, reason)
			return err == nil, err
		}
	}
	if refused, err := h.patch.clientRefused(ctx, r.ID); err != nil || refused {
		return refused, err
	}
	if cancelled, err := h.patch.credentialClosed(ctx, r.ID); err != nil || cancelled {
		return cancelled, err
	}
	ready := r.now
	for _, kind := range []string{store.StepGuestCheck, store.StepGuestSnapshot} {
		if s := r.steps[kind]; s.FinishedAt.Valid {
			ready = s.FinishedAt.Time
		}
	}
	if !h.agentsIn(contextHost).Online(r.ApiID) {
		if r.now.Sub(ready) < guestOfflineLimit {
			return false, nil
		}
		return false, h.endBeforePatch(ctx, d, contextHost, r.ID, "failed", hypervisor.GuestOffline)
	}
	run, err := h.patch.patchRuns.GetByID(ctx, r.ID)
	if err != nil || run == nil {
		return false, err
	}
	p := RunPatchPayload{HostID: run.HostID, Host: contextHost, ApiID: r.ApiID, PatchRunID: run.ID, PatchType: run.PatchType, PackageName: run.PackageName}
	if len(run.PackageNames) > 0 {
		if err := json.Unmarshal(run.PackageNames, &p.PackageNames); err != nil {
			return false, err
		}
	}
	m, err := h.patch.prepare(ctx, p, run)
	if err != nil {
		return false, err
	}
	if m == nil {
		return true, nil
	}
	started := false
	without := false
	if err := h.jobs(d).Tx(ctx, func(q *db.Queries) error {
		if _, err := q.LockPatchRunForSteps(ctx, r.ID); err != nil {
			return err
		}
		n, err := q.StartPatchPhase(ctx, r.ID)
		started = n > 0
		return err
	}); err != nil {
		return false, err
	}
	if !started {
		// An older snapshot of the host may be in a state nobody knows, so waiting for it needs an end too.
		if r.now.Sub(ready) >= snapshotUnknownLimit {
			return false, h.endBeforePatch(ctx, d, contextHost, r.ID, "failed", hypervisor.SnapshotTimeout)
		}
		return false, nil
	}
	if err := h.patch.send(ctx, p, m); err != nil {
		if _, uerr := d.Queries.UndoPatchPhase(ctx, r.ID); uerr != nil {
			h.log.Warn("run steps: could not return a run to its steps", "patch_run_id", r.ID, "error", uerr)
		}
		return false, nil
	}
	for _, kind := range []string{store.StepGuestCheck, store.StepGuestSnapshot} {
		without = without || r.steps[kind].Status == "warned"
	}
	if without {
		meta := map[string]any{"host_id": r.HostID, "host_name": r.HostName, "patch_run_id": r.ID}
		for _, kind := range []string{store.StepGuestCheck, store.StepGuestSnapshot} {
			if s := r.steps[kind]; s.Status == "warned" && s.Code != nil {
				meta["code"] = *s.Code
			}
		}
		if err := store.NewAuditLogsStore(d).Record(ctx, store.AuditEntry{Event: store.AuditPatchedWithoutSnapshot, Success: true, Metadata: meta}); err != nil {
			h.log.Warn("run steps: audit write failed", "patch_run_id", r.ID, "error", err)
		}
	}
	return false, nil
}

func (h *RunStepsHandler) endBeforePatch(ctx context.Context, d *database.DB, contextHost, runID, status, code string) error {
	var r *stepRun
	err := h.jobs(d).Tx(ctx, func(q *db.Queries) error {
		row, err := q.LockPatchRunForSteps(ctx, runID)
		if err != nil {
			return err
		}
		if row.Status != "running" || row.Phase == nil || *row.Phase != "pre" {
			return nil
		}
		r = &stepRun{LockPatchRunForStepsRow: row, h: h, q: q, d: d, contextHost: contextHost, now: h.now()}
		why, err := r.reason(ctx, code)
		if err != nil {
			return err
		}
		return r.end(ctx, status, why, why.Message(true))
	})
	if err != nil || r == nil {
		return err
	}
	for _, f := range r.after {
		f(ctx)
	}
	return nil
}

// health decides whether the host came back well, which decides how long its snapshot is kept.
func (r *stepRun) health(ctx context.Context, s db.PatchRunStep) error {
	if !open(s) {
		return nil
	}
	if err := r.start(ctx, &s, pgtype.Timestamptz{}); err != nil {
		return err
	}
	since := r.CompletedAt.Time
	waiting := ""
	code := ""
	switch r.Status {
	case "completed":
		reboot, err := r.q.GetRunReboot(ctx, &r.ID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		needed := r.RebootPolicy == store.RebootPolicyAlways || (r.RebootPolicy == store.RebootPolicyIfRequired && r.RebootRequired != nil && *r.RebootRequired)
		switch {
		case r.RebootPolicy == store.RebootPolicyIfRequired && r.RebootRequired == nil:
			waiting = "PatchMon does not know yet whether the host needs a reboot."
		case needed && (reboot.Status == store.RebootStatusQueued || reboot.Status == store.RebootStatusSent || reboot.Status == store.RebootStatusRebooting):
			return nil
		case needed && reboot.Status != store.RebootStatusCompleted:
			waiting = "The reboot after patching did not complete."
		case needed && reboot.CompletedAt.Time.After(since):
			since = reboot.CompletedAt.Time
		}
		reported := r.LastFullReportAt.Valid && r.LastFullReportAt.Time.After(r.CompletedAt.Time) && (r.AwaitingPostPatchReportRunID == nil || *r.AwaitingPostPatchReportRunID != r.ID)
		switch {
		case waiting != "":
		case !r.h.agentsIn(r.contextHost).Online(r.ApiID):
			waiting, code = "The host is offline.", hypervisor.GuestOffline
		case !reported:
			waiting = "The host has not sent a report since it was patched."
		default:
			return r.settleHealth(ctx, s, true, "", "")
		}
	case "running":
		return nil
	case "timed_out", "agent_disconnected":
		waiting = "The patch run ended without a result."
	default:
		detail := "The patch run " + r.Status + "."
		if r.Status == "cancelled" {
			detail = "The patch run was cancelled."
		}
		return r.settleHealth(ctx, s, false, "", detail)
	}
	if r.now.Sub(since) < healthLimit {
		return nil
	}
	return r.settleHealth(ctx, s, false, code, waiting)
}

func (r *stepRun) settleHealth(ctx context.Context, s db.PatchRunStep, healthy bool, code, detail string) error {
	status := "succeeded"
	if !healthy {
		status = "failed"
	}
	n, err := r.q.FinishPatchRunStep(ctx, db.FinishPatchRunStepParams{ID: s.ID, Status: status, Code: strPtr(code), Detail: strPtr(detail), Now: tz(r.now)})
	if err != nil || n == 0 {
		return err
	}
	if snap := r.steps[store.StepGuestSnapshot]; snap.SnapshotID != nil && snap.Status == "succeeded" {
		keep := pgtype.Timestamptz{}
		if !healthy {
			keep = store.UnhealthyUntil(r.now)
		}
		if _, err := r.q.SetSnapshotHealthy(ctx, db.SetSnapshotHealthyParams{ID: *snap.SnapshotID, Healthy: healthy, DeleteAfter: keep, Now: tz(r.now)}); err != nil {
			return err
		}
	}
	if !healthy && r.Status != "failed" && r.Status != "cancelled" {
		r.after = append(r.after, func(ctx context.Context) {
			EmitPatchRunFailed(ctx, r.h.emit, r.d, r.contextHost, r.ID, r.HostID, r.HostName, r.PolicyName, "health_check", "The health check after patching failed. "+detail)
		})
	}
	return nil
}

// notRemovedText says why a node did not remove a snapshot. Some codes mean something else while one is made.
func notRemovedText(s db.GuestSnapshot) string {
	switch code := deref(s.LastCode); code {
	case hypervisor.SnapshotFailed:
		return "Deleting it on " + s.NodeName + " failed."
	case hypervisor.SnapshotTimeout:
		return "Deleting it on " + s.NodeName + " did not finish in time."
	case hypervisor.CheckFailed:
		return s.NodeName + " ran into an error when it checked the guest."
	case hypervisor.NodeNoAnswer:
		return s.NodeName + " did not answer in time."
	case hypervisor.NotOurSnapshot:
		return "It was changed outside PatchMon."
	default:
		return hypervisor.Reason{Code: code, HostName: s.HostName, NodeName: s.NodeName, IDLabel: s.IDLabel, ExternalID: s.ExternalID}.Message(true)
	}
}

func (h *RunStepsHandler) snapshotAlerts(ctx context.Context, d *database.DB, contextHost string) error {
	jobs := h.jobs(d)
	overdue, err := jobs.OverdueSnapshots(ctx, h.now())
	if err != nil {
		return err
	}
	stuck, err := jobs.StuckSnapshots(ctx)
	if err != nil {
		return err
	}
	due := map[string]notifications.Event{}
	for _, s := range stuck {
		key := fmt.Sprintf("%s/%d", s.ID, s.StuckAt.Time.Unix())
		ref := deref(s.HostID)
		if ref == "" {
			ref = deref(s.NodeHostID)
		}
		due[key] = notifications.Event{
			Title:         "Guest Stuck After a Snapshot - " + s.HostName,
			Message:       stuckText(s) + "\nHow to recover it: " + stuckGuideURL,
			ReferenceType: "host", ReferenceID: ref,
			Metadata: map[string]any{"alert_key": key, "host_id": deref(s.HostID), "host_name": s.HostName, "node_host_id": deref(s.NodeHostID), "node_name": s.NodeName, "external_id": s.ExternalID, "snapshot": s.Name, "code": deref(s.StuckCode)},
		}
	}
	if err := h.raise(ctx, d, contextHost, alertSnapshotStuck, "critical", alertStuckOncePer, due, nil); err != nil {
		return err
	}
	due = map[string]notifications.Event{}
	for _, s := range overdue {
		detail := ""
		if s.NodeHostID == nil {
			detail = "\nWhy: " + s.NodeName + " is no longer in PatchMon. Remove the snapshot there by hand, then delete it in PatchMon to close this alert."
		} else if s.LastCode != nil {
			detail = "\nWhy: " + notRemovedText(s)
			if *s.LastCode == hypervisor.SnapshotsNotAllowed || *s.LastCode == hypervisor.RefusedByPolicy {
				detail += " While allow_guest_snapshots is off there, PatchMon cannot remove snapshots either."
			}
			if *s.LastCode == hypervisor.GuestNotHere {
				detail += " If it moved to another node, verify its link and PatchMon removes the snapshot there. If the guest was deleted, delete the snapshot in PatchMon to close this alert."
			}
		}
		if s.LastError != nil {
			detail += "\nLast error: " + *s.LastError
		}
		due[s.ID] = notifications.Event{
			Title:         "Snapshot Not Removed - " + s.HostName,
			Message:       fmt.Sprintf("The snapshot %s of %s on %s should have been removed by now. It keeps using space until it is.%s", s.Name, s.HostName, s.NodeName, detail),
			ReferenceType: "host", ReferenceID: deref(s.HostID),
			Metadata: map[string]any{"alert_key": s.ID, "host_id": deref(s.HostID), "host_name": s.HostName, "node_host_id": deref(s.NodeHostID), "node_name": s.NodeName, "external_id": s.ExternalID, "snapshot": s.Name},
		}
	}
	if err := h.raise(ctx, d, contextHost, alertSnapshotOverdue, "warning", alertOncePer, due, nil); err != nil {
		return err
	}
	rows, err := jobs.SnapshotStorage(ctx, storageClearPercent, storagesPerNode, maxStorages)
	if err != nil {
		return err
	}
	leases := alertLease(alertStorageHigh, "")
	if err := d.Queries.DeleteExpiredLeases(ctx, leases); err != nil {
		return err
	}
	sent, err := d.Queries.ListLeases(ctx, leases)
	if err != nil {
		return err
	}
	raised, ofNode := map[string]bool{}, map[string]int{}
	for _, name := range sent {
		key := strings.TrimPrefix(name, leases)
		node, _, _ := strings.Cut(key, "/")
		raised[key] = true
		ofNode[node]++
	}
	high, listed, ofList := map[string]notifications.Event{}, map[string]bool{}, map[string]int{}
	for _, row := range rows {
		key := deref(row.NodeHostID) + "/" + row.Storage
		listed[key] = true
		ofList[deref(row.NodeHostID)]++
		if row.Used < storageHighPercent {
			continue
		}
		// The names come from the node, so a node that keeps sending new ones must not raise an alert for each.
		if node := deref(row.NodeHostID); !raised[key] {
			if ofNode[node] >= storagesPerNode {
				continue
			}
			ofNode[node]++
		}
		high[key] = notifications.Event{
			Title:         "Storage Almost Full - " + row.NodeName,
			Message:       fmt.Sprintf("The storage %s on %s is %d%% full and holds a PatchMon snapshot of %s.", row.Storage, row.NodeName, int(row.Used), row.HostName),
			ReferenceType: "host", ReferenceID: deref(row.NodeHostID),
			Metadata: map[string]any{"alert_key": key, "host_id": deref(row.NodeHostID), "host_name": row.NodeName, "storage": row.Storage, "used_percent": int(row.Used)},
		}
	}
	return h.raise(ctx, d, contextHost, alertStorageHigh, "warning", alertOncePer, high, func(key string) bool {
		// A list that reached its limit does not show that a storage has room again.
		node, _, _ := strings.Cut(key, "/")
		return listed[key] || len(rows) >= maxStorages || ofList[node] >= storagesPerNode
	})
}

func alertLease(alertType, key string) string { return "alert:" + alertType + ":" + key }

func alertKey(metadata []byte) string {
	var meta struct {
		Key string `json:"alert_key"`
	}
	if json.Unmarshal(metadata, &meta) != nil {
		return ""
	}
	return meta.Key
}

// raise sends an event for each due key and resolves alerts whose key is neither due nor kept. An open alert is not sent
// again, except a critical one: that is repeated until it is resolved.
func (h *RunStepsHandler) raise(ctx context.Context, d *database.DB, contextHost, alertType, severity string, oncePer time.Duration, due map[string]notifications.Event, keep func(key string) bool) error {
	active, err := d.Queries.ListActiveAlertsByType(ctx, alertType)
	if err != nil {
		return err
	}
	if len(due) == 0 && len(active) == 0 {
		return nil
	}
	alertsStore := store.NewAlertsStore(d)
	for _, a := range active {
		key := alertKey(a.Metadata)
		if key == "" {
			continue
		}
		if _, still := due[key]; !still && (keep == nil || !keep(key)) {
			if err := alertsStore.UpdateResolved(ctx, a.ID, nil); err != nil {
				return err
			}
		}
		if severity != "critical" {
			delete(due, key)
		}
	}
	cfg, err := alerts.GetConfigForType(ctx, d, alertType)
	if err != nil || cfg == nil || !cfg.IsEnabled || h.emit == nil {
		return err
	}
	for key, ev := range due {
		// Without the internal alerts destination no alert row stops the next sweep, so a lease limits how often each event is sent.
		_, err := d.Queries.ClaimPolicySchedulerLease(ctx, db.ClaimPolicySchedulerLeaseParams{Name: alertLease(alertType, key), Holder: uuid.NewString(), TtlSeconds: oncePer.Seconds()})
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		ev.Type, ev.Severity = alertType, alerts.ResolveSeverity(ctx, d, alertType, severity)
		h.emit.EmitEvent(ctx, d, contextHost, ev)
	}
	return nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
