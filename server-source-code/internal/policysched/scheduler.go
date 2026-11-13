// Package policysched fires host policy schedules: recurring windows and on-available triggers.
package policysched

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	// RetryBase is how long an on-available host waits before trying the same pending updates again;
	// it doubles with each attempt up to RetryMax.
	RetryBase = time.Hour
	// RetryMax caps the on-available back-off.
	RetryMax = 24 * time.Hour
	// ClaimStale is how long a claim whose run was never created blocks the host; after that a
	// later sweep assumes the sweep that made it died and tries again.
	ClaimStale = 2 * time.Minute
	// LeaseTTL bounds how long a dead sweep keeps others out of its context or host.
	LeaseTTL = 90 * time.Second
	// MinInterval is the least time between two on-available attempts for one host under one policy,
	// however often its pending updates change.
	MinInterval = time.Hour
	// openRunsPerSlot caps a batch's open runs at this many times its max_concurrent; the rest of the
	// hosts are left for later sweeps.
	openRunsPerSlot = 2

	auditEventPolicyFired = "policy_fired"
)

// ErrOpenRun is returned by CreateRun when the host already has an open patch run.
var ErrOpenRun = errors.New("host already has an open patch run")

// ErrClaimLost is returned by CreateRun when another sweep has taken the host's claim since this one made it.
var ErrClaimLost = errors.New("policy scheduler claim was taken by another sweep")

// RefusedError is returned by CreateRun when the run was refused for a reason that retrying in a
// minute will not fix (licence, agent version, an OS the run type does not support).
type RefusedError struct{ Reason string }

func (e *RefusedError) Error() string { return "policy run refused: " + e.Reason }

// Run is a patch run a policy schedule asks for.
type Run struct {
	RunID           string
	HostID          string
	ContextHost     string
	PolicyID        string
	PolicyName      string
	Trigger         string
	FireAt          *time.Time
	Delay           time.Duration
	Stagger         time.Duration
	BatchID         string
	RebootPolicy    string
	PendingApproval bool
	Fingerprint     string
}

// Snapshot is what the run records as its policy_snapshot.
func (r Run) Snapshot() []byte {
	m := map[string]any{"source": "policy", "policy_id": r.PolicyID, "name": r.PolicyName, "trigger": r.Trigger,
		"patch_delay_type": "immediate", "delay_minutes": int(r.Delay / time.Minute)}
	if r.Delay > 0 {
		m["patch_delay_type"] = "delayed"
	}
	if r.FireAt != nil {
		m["fire_at"] = r.FireAt.UTC().Format(time.RFC3339)
	}
	if r.Fingerprint != "" {
		m["fingerprint"] = r.Fingerprint
	}
	b, _ := json.Marshal(m)
	return b
}

// Deps are what a sweep needs besides the context's database.
type Deps struct {
	// CreateRun creates and queues the run with r.RunID through the same path as a manual trigger.
	CreateRun func(ctx context.Context, run Run) (string, error)
	// OrgTimezone is the IANA zone used when a schedule sets none.
	OrgTimezone func(ctx context.Context) string
	// RebootsEnabled reads REBOOTS_ENABLED; when it says no, every run is created with reboot_policy never.
	RebootsEnabled func(ctx context.Context) bool
	Log            *slog.Logger
	Now            func() time.Time
}

// Result counts what one sweep did, for logs and tests.
type Result struct {
	Locked   bool
	Fired    int
	Created  int
	Skipped  int
	Failures int
}

// RetryAfter is how long an on-available host waits after attempts tries at the same pending updates.
func RetryAfter(attempts int32) time.Duration {
	if attempts < 1 {
		return 0
	}
	if attempts > 6 {
		return RetryMax
	}
	return min(RetryBase<<(attempts-1), RetryMax)
}

type target struct {
	row db.ListPolicyScheduleLayersRow
	run Run
	eff *policy.Effective
}

type fireKey struct {
	policyID string
	at       time.Time
}

type sweep struct {
	q           *db.Queries
	d           *database.DB
	deps        Deps
	log         *slog.Logger
	now         time.Time
	contextHost string
	res         Result
}

// Sweep evaluates the schedules of every host in the context whose database is d, or of onlyHost's
// on-available trigger. Each run is claimed per host before it is created, so a repeat never runs twice.
func Sweep(ctx context.Context, d *database.DB, contextHost, onlyHost string, deps Deps) (Result, error) {
	ctx = hostctx.WithDB(ctx, d)
	s := &sweep{q: d.Queries, d: d, deps: deps, log: deps.Log, now: time.Now().UTC(), contextHost: contextHost}
	if deps.Now != nil {
		s.now = deps.Now().UTC()
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	lease := "sweep"
	var ids []string
	if onlyHost != "" {
		lease, ids = "host:"+onlyHost, []string{onlyHost}
	}
	holder := uuid.NewString()
	if _, err := s.q.ClaimPolicySchedulerLease(ctx, db.ClaimPolicySchedulerLeaseParams{Name: lease, Holder: holder, TtlSeconds: LeaseTTL.Seconds()}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return s.res, nil
		}
		return s.res, err
	}
	defer func() {
		if err := s.q.ReleasePolicySchedulerLease(context.WithoutCancel(ctx), db.ReleasePolicySchedulerLeaseParams{Name: lease, Holder: holder}); err != nil {
			s.log.Warn("policy scheduler: could not release the lease; it expires on its own", "lease", lease, "error", err)
		}
	}()
	s.res.Locked = true

	rows, err := s.q.ListPolicyScheduleLayers(ctx, ids)
	if err != nil {
		return s.res, err
	}
	def, defSrc, err := policy.DefaultLayer(ctx, s.q)
	if err != nil {
		return s.res, err
	}
	ringed, err := s.q.ListPolicyIDsWithRings(ctx)
	if err != nil {
		return s.res, err
	}
	hasRings := make(map[string]bool, len(ringed))
	for _, id := range ringed {
		hasRings[id] = true
	}
	orgTZ := ""
	if deps.OrgTimezone != nil {
		orgTZ = deps.OrgTimezone(ctx)
	}
	rebootsOff := deps.RebootsEnabled != nil && !deps.RebootsEnabled(ctx)

	fires := map[fireKey][]target{}
	var fireOrder []fireKey
	var available []target
	for _, row := range rows {
		e, policyID, policyName, err := policy.FromScheduleLayers(row, def, defSrc)
		if err != nil {
			s.log.Warn("policy scheduler: unreadable policy settings", "host_id", row.HostID, "error", err)
			s.res.Failures++
			continue
		}
		if policyID == "" || hasRings[policyID] || row.HostStatus == "pending" {
			continue
		}
		t := target{row: row, eff: e, run: Run{HostID: row.HostID, ContextHost: contextHost, PolicyID: policyID, PolicyName: policyName,
			Trigger: e.Schedule.Trigger, RebootPolicy: e.Reboot.RebootPolicy, PendingApproval: e.Schedule.Approval == "approve_first"}}
		if rebootsOff {
			t.run.RebootPolicy = store.RebootPolicyNever
		}
		switch e.Schedule.Trigger {
		case "recurring":
			if onlyHost != "" {
				continue
			}
			fireAt, ok := policy.OpenWindow(e.Schedule, s.now, location(e.Schedule.Timezone, orgTZ))
			if !ok {
				continue
			}
			if !s.eligible(t) {
				continue
			}
			k := fireKey{policyID, fireAt}
			if _, seen := fires[k]; !seen {
				fireOrder = append(fireOrder, k)
			}
			fires[k] = append(fires[k], t)
		case "on_available", "on_available_delay":
			if !s.eligible(t) {
				continue
			}
			if e.Schedule.Trigger == "on_available_delay" && e.Schedule.DelayMinutes != nil {
				t.run.Delay = time.Duration(*e.Schedule.DelayMinutes) * time.Minute
			}
			available = append(available, t)
		}
	}

	for _, k := range fireOrder {
		if err := ctx.Err(); err != nil {
			return s.res, err
		}
		if err := s.fire(ctx, k, fires[k]); err != nil {
			s.log.Warn("policy scheduler: could not fire a window", "policy_id", k.policyID, "fire_at", k.at, "error", err)
			s.res.Failures++
		}
	}
	if err := ctx.Err(); err != nil {
		return s.res, err
	}
	if err := s.onAvailable(ctx, available); err != nil {
		return s.res, err
	}
	return s.res, ctx.Err()
}

func (s *sweep) eligible(t target) bool {
	if t.eff.Schedule.Scope == "security" {
		s.log.Debug("policy scheduler: security-only runs are not supported yet; skipping", "host_id", t.row.HostID, "policy_id", t.run.PolicyID)
		s.res.Skipped++
		return false
	}
	if t.row.Busy {
		s.res.Skipped++
		return false
	}
	return true
}

func batchID(kind, policyID string, at time.Time) string {
	key := kind + "|" + policyID
	if !at.IsZero() {
		key += "|" + at.UTC().Format(time.RFC3339)
	}
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("patchmon-policy-batch|"+key)).String()
}

// budget prepares a batch and returns how many more runs it may take this sweep.
func (s *sweep) budget(ctx context.Context, id string, sc policy.ScheduleSettings) (int, error) {
	if err := s.q.EnsurePolicyPatchBatch(ctx, db.EnsurePolicyPatchBatchParams{ID: id, MaxConcurrent: sc.MaxConcurrent, StaggerSeconds: sc.StaggerSeconds}); err != nil {
		return 0, err
	}
	open, err := s.q.CountOpenBatchRuns(ctx, &id)
	if err != nil {
		return 0, err
	}
	return max(int(sc.MaxConcurrent)*openRunsPerSlot-int(open), 0), nil
}

type outcome int

const (
	created outcome = iota
	refused
	released
	lost
)

// create runs CreateRun for a claimed host and sorts the result; release undoes the claim.
func (s *sweep) create(ctx context.Context, run Run, release func(context.Context), refuse func(context.Context, string)) outcome {
	_, err := s.deps.CreateRun(ctx, run)
	bg := context.WithoutCancel(ctx)
	var r *RefusedError
	switch {
	case err == nil:
		s.res.Created++
		return created
	case errors.Is(err, ErrClaimLost):
		s.res.Skipped++
		return lost
	case errors.As(err, &r):
		s.res.Skipped++
		s.log.Info("policy scheduler: run refused", "host_id", run.HostID, "policy_id", run.PolicyID, "trigger", run.Trigger, "reason", r.Reason)
		refuse(bg, r.Reason)
		return refused
	case errors.Is(err, ErrOpenRun):
		s.res.Skipped++
	default:
		s.res.Failures++
		s.log.Warn("policy scheduler: could not create a run; trying again later", "host_id", run.HostID, "policy_id", run.PolicyID, "error", err)
	}
	release(bg)
	return released
}

// fire runs one recurring window: one batch per policy and fire time, one claim per host, and no more
// runs than the batch can use soon. Hosts left over, busy or failed are tried again while the window is open.
func (s *sweep) fire(ctx context.Context, k fireKey, hosts []target) error {
	sort.Slice(hosts, func(i, j int) bool { return hosts[i].row.HostID < hosts[j].row.HostID })
	sc := hosts[0].eff.Schedule
	batch := batchID("fire", k.policyID, k.at)
	room, err := s.budget(ctx, batch, sc)
	if err != nil {
		return err
	}
	n, err := s.q.InsertPolicyFire(ctx, db.InsertPolicyFireParams{PolicyID: k.policyID, FireAt: pgtime.From(k.at), BatchID: &batch})
	if err != nil {
		return err
	}
	if n > 0 {
		s.res.Fired++
	}
	covered, err := s.q.ListPolicyFireCoveredHosts(ctx, db.ListPolicyFireCoveredHostsParams{PolicyID: k.policyID, FireAt: pgtime.From(k.at),
		StaleSeconds: ClaimStale.Seconds()})
	if err != nil {
		return err
	}
	done := make(map[string]bool, len(covered))
	for _, h := range covered {
		done[h] = true
	}
	stagger := time.Duration(sc.StaggerSeconds) * time.Second
	made, settled := 0, 0
	for _, t := range hosts {
		if made >= room || ctx.Err() != nil {
			break
		}
		if done[t.row.HostID] {
			continue
		}
		run := t.run
		run.RunID, run.FireAt, run.BatchID = uuid.NewString(), &k.at, batch
		run.Stagger = time.Duration(made) * stagger
		fireAt := pgtime.From(k.at)
		claimed, err := s.q.ClaimPolicyFireHost(ctx, db.ClaimPolicyFireHostParams{PolicyID: k.policyID, FireAt: fireAt, HostID: t.row.HostID,
			PatchRunID: &run.RunID, StaleSeconds: ClaimStale.Seconds()})
		if err != nil {
			s.log.Warn("policy scheduler: could not claim a host for a window", "host_id", t.row.HostID, "policy_id", k.policyID, "error", err)
			s.res.Failures++
			continue
		}
		if claimed == 0 {
			continue
		}
		hostID := t.row.HostID
		switch s.create(ctx, run, func(c context.Context) {
			if err := s.q.ReleasePolicyFireHost(c, db.ReleasePolicyFireHostParams{PolicyID: k.policyID, FireAt: fireAt, HostID: hostID, PatchRunID: &run.RunID}); err != nil {
				s.log.Warn("policy scheduler: could not release a claim; it goes stale on its own", "host_id", hostID, "error", err)
			}
		}, func(c context.Context, reason string) {
			if err := s.q.RefusePolicyFireHost(c, db.RefusePolicyFireHostParams{Refusal: &reason, PolicyID: k.policyID, FireAt: fireAt, HostID: hostID, PatchRunID: &run.RunID}); err != nil {
				s.log.Warn("policy scheduler: could not record a refusal", "host_id", hostID, "error", err)
			}
		}) {
		case created:
			made++
		case refused, lost:
			settled++
		}
	}
	if made > 0 {
		left := 0
		for _, t := range hosts {
			if !done[t.row.HostID] {
				left++
			}
		}
		s.audit(ctx, map[string]any{"policy_id": k.policyID, "trigger": "recurring", "fire_at": k.at.UTC().Format(time.RFC3339),
			"host_count": made, "batch_id": batch, "first_for_window": n > 0, "left_for_next_window": left - made - settled})
	}
	return nil
}

// onAvailable queues hosts whose pending updates changed since their last attempt under the same policy,
// or whose back-off has run out, at most once per MinInterval and within each policy's rolling batch budget.
func (s *sweep) onAvailable(ctx context.Context, cands []target) error {
	if len(cands) == 0 {
		return nil
	}
	ids := make([]string, len(cands))
	for i, t := range cands {
		ids[i] = t.row.HostID
	}
	fps, err := s.q.ListHostUpdateFingerprints(ctx, ids)
	if err != nil {
		return err
	}
	byHost := make(map[string]string, len(fps))
	for _, f := range fps {
		if f.Updates > 0 {
			byHost[f.HostID] = f.Fingerprint
		}
	}
	type perPolicy struct {
		batch   string
		room    int
		made    int
		skipped bool
	}
	policies := map[string]*perPolicy{}
	for _, t := range cands {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		fp, ok := byHost[t.row.HostID]
		if !ok || !s.due(t.row, t.run.PolicyID, fp) {
			continue
		}
		pp := policies[t.run.PolicyID]
		if pp == nil {
			pp = &perPolicy{batch: batchID("available", t.run.PolicyID, time.Time{})}
			policies[t.run.PolicyID] = pp
			if pp.room, err = s.budget(ctx, pp.batch, t.eff.Schedule); err != nil {
				s.log.Warn("policy scheduler: could not prepare the policy's batch", "policy_id", t.run.PolicyID, "error", err)
				s.res.Failures++
				pp.skipped = true
			}
		}
		if pp.skipped || pp.made >= pp.room {
			continue
		}
		run := t.run
		run.RunID, run.BatchID, run.Fingerprint = uuid.NewString(), pp.batch, fp
		run.Stagger = time.Duration(pp.made) * time.Duration(t.eff.Schedule.StaggerSeconds) * time.Second
		claimed, err := s.q.ClaimPolicyHostTrigger(ctx, db.ClaimPolicyHostTriggerParams{HostID: t.row.HostID, PolicyID: run.PolicyID,
			Fingerprint: fp, Now: pgtime.From(s.now), PatchRunID: &run.RunID,
			SeenFingerprint: t.row.TriggerFingerprint, SeenAttemptedAt: t.row.TriggerAttemptedAt})
		if err != nil {
			s.log.Warn("policy scheduler: could not claim a host", "host_id", t.row.HostID, "error", err)
			s.res.Failures++
			continue
		}
		if claimed == 0 {
			continue
		}
		row := t.row
		if s.create(ctx, run, func(c context.Context) { s.unclaim(c, row, run.RunID) }, func(c context.Context, reason string) {
			if err := s.q.RefusePolicyHostTrigger(c, db.RefusePolicyHostTriggerParams{Refusal: &reason, HostID: row.HostID, PatchRunID: &run.RunID}); err != nil {
				s.log.Warn("policy scheduler: could not record a refusal", "host_id", row.HostID, "error", err)
			}
		}) == created {
			pp.made++
		}
	}
	for id, pp := range policies {
		if pp.made > 0 {
			s.audit(ctx, map[string]any{"policy_id": id, "trigger": "on_available", "host_count": pp.made, "batch_id": pp.batch})
		}
	}
	return nil
}

// due: a host with no attempt under this policy is due at once; otherwise it waits MinInterval after its
// last attempt, and RetryAfter when its pending updates have not changed.
func (s *sweep) due(row db.ListPolicyScheduleLayersRow, policyID, fp string) bool {
	if row.TriggerFingerprint == nil || row.TriggerAttempts == nil || !row.TriggerAttemptedAt.Valid ||
		row.TriggerPolicyID == nil || *row.TriggerPolicyID != policyID {
		return true
	}
	wait := MinInterval
	if *row.TriggerFingerprint == fp {
		wait = max(wait, RetryAfter(*row.TriggerAttempts))
	}
	return !s.now.Before(row.TriggerAttemptedAt.Time.Add(wait))
}

func (s *sweep) unclaim(ctx context.Context, row db.ListPolicyScheduleLayersRow, runID string) {
	var err error
	if row.TriggerFingerprint == nil || row.TriggerAttempts == nil || row.TriggerPolicyID == nil {
		err = s.q.DeletePolicyHostTrigger(ctx, db.DeletePolicyHostTriggerParams{HostID: row.HostID, ClaimedRunID: &runID})
	} else {
		err = s.q.RestorePolicyHostTrigger(ctx, db.RestorePolicyHostTriggerParams{PolicyID: *row.TriggerPolicyID, Fingerprint: *row.TriggerFingerprint, Attempts: *row.TriggerAttempts,
			AttemptedAt: row.TriggerAttemptedAt, HostID: row.HostID, ClaimedRunID: &runID})
	}
	if err != nil {
		s.log.Warn("policy scheduler: could not release a claim; the host waits for its back-off", "host_id", row.HostID, "error", err)
	}
}

func (s *sweep) audit(ctx context.Context, meta map[string]any) {
	meta["context"] = s.contextHost
	if err := store.NewAuditLogsStore(s.d).Record(context.WithoutCancel(ctx), store.AuditEntry{Event: auditEventPolicyFired, Success: true, Metadata: meta}); err != nil {
		s.log.Warn("policy scheduler: audit write failed", "error", err)
	}
}

func location(tz *string, org string) *time.Location {
	for _, name := range []string{deref(tz), org} {
		if name == "" {
			continue
		}
		if loc, err := time.LoadLocation(name); err == nil {
			return loc
		}
	}
	return time.UTC
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
