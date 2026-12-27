// Package policysched fires host policy schedules: recurring windows and on-available triggers.
package policysched

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"sort"
	"strings"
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
	// DefaultDispatchWait is how long after it is due an on-available run may still start when the
	// policy's reboot wait_minutes is not set; MinDispatchWait is the least it can be set to.
	DefaultDispatchWait = 2 * time.Hour
	MinDispatchWait     = 30 * time.Minute
	// MinInterval is the least time between two on-available attempts for one host under one policy,
	// however often its pending updates change.
	MinInterval = time.Hour
	// openRunsPerSlot caps a batch's open runs at this many times its max_concurrent; the rest of the
	// hosts are left for later sweeps.
	openRunsPerSlot = 2

	auditEventPolicyFired = "policy_fired"
)

// NotReadyError is returned by CreateRun when the policy wants a snapshot first and the host cannot have one yet. No run
// is made and the claim is released, so the host is tried again on the next sweep.
type NotReadyError struct {
	Code, Reason string
	// Waits marks a reason that can clear by itself.
	Waits bool
}

func (e *NotReadyError) Error() string { return "not ready for a snapshot: " + e.Reason }

// ErrOpenRun is returned by CreateRun when the host already has an open patch run.
var ErrOpenRun = errors.New("host already has an open patch run")

// ErrNothingToPatch is returned by CreateRun when the run would have nothing to install; the host is not due.
var ErrNothingToPatch = errors.New("nothing to patch on this host")

// ErrClaimLost is returned by CreateRun when another sweep has taken the host's claim since this one made it.
var ErrClaimLost = errors.New("policy scheduler claim was taken by another sweep")

// RefusedError is returned by CreateRun when the run was refused for a reason that retrying in a
// minute will not fix (licence, agent version, an OS the run type does not support).
type RefusedError struct {
	Reason string
	// Structural marks a refusal no run of this kind can ever pass on the host, such as selected packages on pacman.
	Structural bool
}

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
	// RequestedBy is the user whose rollout resume or override led to this run, nil for the schedule.
	RequestedBy *string
	// Security limits the run to the host's pending security updates.
	Security bool
	// Deadline is when a recurring window closes; a run that has not started by then is timed out.
	Deadline *time.Time
	// DispatchWait is how long after it is due an on-available run may still start.
	DispatchWait time.Duration
	// RunOptions is the policy's package manager options document, nil when all are defaults.
	RunOptions []byte
	// RolloutID, Ring and RolloutHostID tie the run to a rollout ring host claim.
	RolloutID     string
	Ring          int
	RolloutHostID string
	// Packages limits the run to these packages, pinned to PackageVersions where the manager can pin.
	Packages        []string
	PackageVersions map[string]string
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
	if r.Security {
		m["scope"] = "security"
	}
	if r.RolloutID != "" {
		m["rollout_id"], m["ring"] = r.RolloutID, r.Ring
	}
	if r.DispatchWait > 0 {
		m["dispatch_wait_minutes"] = int(r.DispatchWait / time.Minute)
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
	// HostOnline reports whether the host's agent is connected to this context; nil counts every host as online.
	HostOnline func(apiID, contextHost string) bool
	// HostConnectedAt is when the host's agent last connected to this context, if known.
	HostConnectedAt func(apiID, contextHost string) (time.Time, bool)
	// HostCapability reports whether the host's agent in this context announced the capability; nil counts every agent as able.
	HostCapability func(apiID, contextHost, capability string) bool
	// RolloutHalted is told when a rollout halts, to send the rollout_halted notification.
	RolloutHalted func(ctx context.Context, rolloutID, policyName, reason string)
	Log           *slog.Logger
	Now           func() time.Time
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
	// ownWindow is the zone of the host's own recurring window, nil when it follows its policy's schedule.
	ownWindow *time.Location
}

type fireKey struct {
	policyID string
	at       time.Time
}

type ringPolicy struct {
	id, name  string
	hosts     map[string]target
	fireAt    *time.Time
	available []target
	sched     policy.ScheduleSettings
	loc       *time.Location
}

type sweep struct {
	q           *db.Queries
	d           *database.DB
	deps        Deps
	log         *slog.Logger
	now         time.Time
	contextHost string
	res         Result
	// notReady is why hosts got no run in this sweep because of a snapshot.
	notReady map[string]*NotReadyError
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
	ringPolicies := map[string]*ringPolicy{}
	var ringOrder []string
	for _, row := range rows {
		e, policyID, policyName, err := policy.FromScheduleLayers(row, def, defSrc)
		if err != nil {
			s.log.Warn("policy scheduler: unreadable policy settings", "host_id", row.HostID, "error", err)
			s.res.Failures++
			continue
		}
		if policyID == "" || row.HostStatus == "pending" && !hasRings[policyID] {
			continue
		}
		t := target{row: row, eff: e, run: Run{HostID: row.HostID, ContextHost: contextHost, PolicyID: policyID, PolicyName: policyName,
			Trigger: e.Schedule.Trigger, RebootPolicy: e.Reboot.RebootPolicy, PendingApproval: e.Schedule.Approval == "approve_first",
			Security: e.Schedule.Scope == "security", RunOptions: e.RunOptions.Document()}}
		if rebootsOff {
			t.run.RebootPolicy = store.RebootPolicyNever
		}
		if hasRings[policyID] {
			if onlyHost != "" {
				continue
			}
			rp := ringPolicies[policyID]
			if rp == nil {
				if rp, err = s.ringPolicy(row, def, defSrc, orgTZ); err != nil {
					s.log.Warn("policy scheduler: unreadable policy settings", "policy_id", policyID, "error", err)
					s.res.Failures++
					continue
				}
				ringPolicies[policyID] = rp
				ringOrder = append(ringOrder, policyID)
			}
			t.run.Delay, t.run.DispatchWait = availableTiming(e)
			if e.Schedule.Trigger == "recurring" && !sameWindow(e.Schedule, rp.sched) {
				t.ownWindow = policy.Location(e.Schedule.Timezone, orgTZ)
			}
			rp.hosts[row.HostID] = t
			if row.HostStatus != "pending" && onAvailable(rp.sched) && onAvailable(e.Schedule) {
				rp.available = append(rp.available, t)
			}
			continue
		}
		switch e.Schedule.Trigger {
		case "recurring":
			if onlyHost != "" {
				continue
			}
			fireAt, ok := policy.OpenWindow(e.Schedule, s.now, policy.Location(e.Schedule.Timezone, orgTZ))
			if !ok {
				continue
			}
			if !s.eligible(t) {
				continue
			}
			end := fireAt.Add(policy.WindowLength(e.Schedule))
			t.run.Deadline = &end
			k := fireKey{policyID, fireAt}
			if _, seen := fires[k]; !seen {
				fireOrder = append(fireOrder, k)
			}
			fires[k] = append(fires[k], t)
		case "on_available", "on_available_delay":
			if !s.eligible(t) {
				continue
			}
			t.run.Delay, t.run.DispatchWait = availableTiming(e)
			available = append(available, t)
		}
	}

	var counted []string
	for _, ts := range fires {
		for _, t := range ts {
			if t.run.Security {
				counted = append(counted, t.row.HostID)
			}
		}
	}
	for _, t := range available {
		counted = append(counted, t.row.HostID)
	}
	for _, rp := range ringPolicies {
		for id := range rp.hosts {
			counted = append(counted, id)
		}
	}
	updates := map[string]db.ListHostUpdateFingerprintsRow{}
	if len(counted) > 0 {
		fps, err := s.q.ListHostUpdateFingerprints(ctx, counted)
		if err != nil {
			return s.res, err
		}
		for _, f := range fps {
			updates[f.HostID] = f
		}
	}
	for k, ts := range fires {
		kept := ts[:0]
		for _, t := range ts {
			if !t.run.Security || securityDue(t.row, updates[t.row.HostID]) {
				kept = append(kept, t)
			}
		}
		fires[k] = kept
	}

	for _, k := range fireOrder {
		if err := ctx.Err(); err != nil {
			return s.res, err
		}
		if len(fires[k]) == 0 {
			continue
		}
		if err := s.fire(ctx, k, fires[k]); err != nil {
			s.log.Warn("policy scheduler: could not fire a window", "policy_id", k.policyID, "fire_at", k.at, "error", err)
			s.res.Failures++
		}
	}
	if err := ctx.Err(); err != nil {
		return s.res, err
	}
	if err := s.onAvailable(ctx, available, updates); err != nil {
		return s.res, err
	}
	if onlyHost == "" {
		for _, id := range ringOrder {
			if ctx.Err() != nil {
				break
			}
			if err := s.startRollout(ctx, ringPolicies[id], updates); err != nil {
				s.log.Warn("policy scheduler: could not start a rollout", "policy_id", id, "error", err)
				s.res.Failures++
			}
		}
		if err := s.advanceRollouts(ctx, ringPolicies, def); err != nil {
			return s.res, err
		}
	}
	return s.res, ctx.Err()
}

// ringPolicy is the policy of a host as its rollouts follow it, without the host's own override.
func (s *sweep) ringPolicy(row db.ListPolicyScheduleLayersRow, def *policy.Settings, defSrc policy.Source, orgTZ string) (*ringPolicy, error) {
	row.OverrideSettings = []byte(`{}`)
	e, id, name, err := policy.FromScheduleLayers(row, def, defSrc)
	if err != nil {
		return nil, err
	}
	rp := &ringPolicy{id: id, name: name, hosts: map[string]target{}, sched: e.Schedule, loc: policy.Location(e.Schedule.Timezone, orgTZ)}
	if at, ok := policyWindow(rp, s.now); ok {
		rp.fireAt = &at
	}
	return rp, nil
}

func onAvailable(sc policy.ScheduleSettings) bool {
	return sc.Trigger == "on_available" || sc.Trigger == "on_available_delay"
}

func sameWindow(a, b policy.ScheduleSettings) bool {
	window := func(sc policy.ScheduleSettings) policy.ScheduleSettings {
		return policy.ScheduleSettings{Trigger: sc.Trigger, Recurrence: sc.Recurrence, Weekdays: sc.Weekdays, Monthday: sc.Monthday, WindowStart: sc.WindowStart,
			WindowMinutes: sc.WindowMinutes, Timezone: sc.Timezone, Nth: sc.Nth, Weekday: sc.Weekday, OffsetDays: sc.OffsetDays}
	}
	return reflect.DeepEqual(window(a), window(b))
}

// securityDue: a security-scoped host is worth a run when it has security updates pending, or when it
// is a macOS host with updates none of which is flagged, so the run is refused and recorded once.
func securityDue(row db.ListPolicyScheduleLayersRow, u db.ListHostUpdateFingerprintsRow) bool {
	return u.SecurityUpdates > 0 || (u.Updates > 0 && store.IsMacOSHost(row.HostPackageManager, row.HostOsType))
}

// availableTiming is an on-available run's delay and how long after it is due it may still start.
func availableTiming(e *policy.Effective) (time.Duration, time.Duration) {
	var delay time.Duration
	if e.Schedule.Trigger == "on_available_delay" && e.Schedule.DelayMinutes != nil {
		delay = time.Duration(*e.Schedule.DelayMinutes) * time.Minute
	}
	wait := DefaultDispatchWait
	if e.Reboot.WaitMinutes > 0 {
		wait = max(time.Duration(e.Reboot.WaitMinutes)*time.Minute, MinDispatchWait)
	}
	return delay, wait
}

func (s *sweep) eligible(t target) bool {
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
func (s *sweep) create(ctx context.Context, run Run, release func(context.Context), refuse func(context.Context, *RefusedError)) outcome {
	_, err := s.deps.CreateRun(ctx, run)
	bg := context.WithoutCancel(ctx)
	var r *RefusedError
	var notReady *NotReadyError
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
		refuse(bg, r)
		return refused
	case errors.Is(err, ErrOpenRun), errors.Is(err, ErrNothingToPatch):
		s.res.Skipped++
	case errors.As(err, &notReady):
		s.res.Skipped++
		s.log.Info("policy scheduler: host not ready for a snapshot", "host_id", run.HostID, "policy_id", run.PolicyID, "code", notReady.Code)
		if s.notReady == nil {
			s.notReady = map[string]*NotReadyError{}
		}
		s.notReady[run.HostID] = notReady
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
		if due := s.now.Add(run.Stagger); run.Deadline != nil && !due.Before(*run.Deadline) {
			break
		}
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
		}, func(c context.Context, re *RefusedError) {
			if err := s.q.RefusePolicyFireHost(c, db.RefusePolicyFireHostParams{Refusal: &re.Reason, PolicyID: k.policyID, FireAt: fireAt, HostID: hostID, PatchRunID: &run.RunID}); err != nil {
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
func (s *sweep) onAvailable(ctx context.Context, cands []target, updates map[string]db.ListHostUpdateFingerprintsRow) error {
	if len(cands) == 0 {
		return nil
	}
	var err error
	byHost := make(map[string]string, len(cands))
	for _, t := range cands {
		u := updates[t.row.HostID]
		switch {
		case u.Updates == 0:
		case !t.run.Security:
			byHost[t.row.HostID] = u.Fingerprint
		case u.SecurityUpdates > 0:
			byHost[t.row.HostID] = "security:" + u.SecurityFingerprint
		case securityDue(t.row, u):
			byHost[t.row.HostID] = "macos-unflagged:" + u.Fingerprint
		}
	}
	type perPolicy struct {
		batch    string
		room     int
		made     int
		skipped  bool
		triggers map[string]bool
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
			pp = &perPolicy{batch: batchID("available", t.run.PolicyID, time.Time{}), triggers: map[string]bool{}}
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
		if s.create(ctx, run, func(c context.Context) { s.unclaim(c, row, run.RunID) }, func(c context.Context, re *RefusedError) {
			if err := s.q.RefusePolicyHostTrigger(c, db.RefusePolicyHostTriggerParams{Refusal: &re.Reason, HostID: row.HostID, PatchRunID: &run.RunID}); err != nil {
				s.log.Warn("policy scheduler: could not record a refusal", "host_id", row.HostID, "error", err)
			}
		}) == created {
			pp.made++
			pp.triggers[run.Trigger] = true
		}
	}
	for id, pp := range policies {
		if pp.made > 0 {
			s.audit(ctx, map[string]any{"policy_id": id, "trigger": availableTrigger(pp.triggers), "host_count": pp.made, "batch_id": pp.batch})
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
	s.auditEvent(ctx, auditEventPolicyFired, meta)
}

func (s *sweep) auditEvent(ctx context.Context, event string, meta map[string]any) {
	meta["context"] = s.contextHost
	if err := store.NewAuditLogsStore(s.d).Record(context.WithoutCancel(ctx), store.AuditEntry{Event: event, Success: true, Metadata: meta}); err != nil {
		s.log.Warn("policy scheduler: audit write failed", "error", err)
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// availableTrigger names the on-available triggers a batch's runs came from, joined when hosts differ.
func availableTrigger(triggers map[string]bool) string {
	names := make([]string, 0, len(triggers))
	for name := range triggers {
		if name != "" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return "on_available"
	}
	slices.Sort(names)
	return strings.Join(names, ",")
}
