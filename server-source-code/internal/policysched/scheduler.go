// Package policysched fires host policy schedules: recurring windows and on-available triggers.
package policysched

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/safeconv"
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

	auditEventPolicyFired = "policy_fired"
)

// ErrOpenRun is returned by CreateRun when the host already has an open patch run.
var ErrOpenRun = errors.New("host already has an open patch run")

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
	Log         *slog.Logger
	Now         func() time.Time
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

// Sweep evaluates every host's schedule in one context (only onlyHost when set, for the report hook,
// which checks on-available triggers only); d is that context's database. A lease row keeps a second
// process out of the same context, or the same host, without holding a connection, and every run is
// claimed per host in its own committed statement before it is created, so a sweep that dies or is
// cancelled half way leaves nothing a later sweep would run twice.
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
	def, defSrc, err := defaultLayer(ctx, s.q)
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

	fires := map[fireKey][]target{}
	var fireOrder []fireKey
	var available []target
	for _, row := range rows {
		e, policyID, policyName, err := effectiveFor(row, def, defSrc)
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

func (s *sweep) ensureBatch(ctx context.Context, id string, sc policy.ScheduleSettings) error {
	return s.q.EnsurePolicyPatchBatch(ctx, db.EnsurePolicyPatchBatchParams{ID: id, MaxConcurrent: sc.MaxConcurrent, StaggerSeconds: sc.StaggerSeconds})
}

// fire runs one recurring window: one batch per policy and fire time, one claim per host. A host that
// was busy, or whose run could not be created, stays unclaimed and is tried again while the window is open.
func (s *sweep) fire(ctx context.Context, k fireKey, hosts []target) error {
	sort.Slice(hosts, func(i, j int) bool { return hosts[i].row.HostID < hosts[j].row.HostID })
	sc := hosts[0].eff.Schedule
	batch := batchID("fire", k.policyID, k.at)
	if err := s.ensureBatch(ctx, batch, sc); err != nil {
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
		StaleBefore: pgtime.From(s.now.Add(-ClaimStale))})
	if err != nil {
		return err
	}
	done := make(map[string]bool, len(covered))
	for _, h := range covered {
		done[h] = true
	}
	var todo []target
	for _, t := range hosts {
		if !done[t.row.HostID] {
			todo = append(todo, t)
		}
	}
	if len(todo) == 0 {
		return nil
	}
	offset, err := s.q.ReservePatchBatchSlots(ctx, db.ReservePatchBatchSlotsParams{ID: batch, Count: safeconv.ClampToInt32(len(todo))})
	if err != nil {
		return err
	}
	stagger := time.Duration(sc.StaggerSeconds) * time.Second
	created := 0
	for i, t := range todo {
		if ctx.Err() != nil {
			break
		}
		run := t.run
		run.RunID, run.FireAt, run.BatchID = uuid.NewString(), &k.at, batch
		run.Stagger = time.Duration(int(offset)+i) * stagger
		key := db.ClaimPolicyFireHostParams{PolicyID: k.policyID, FireAt: pgtime.From(k.at), HostID: t.row.HostID, PatchRunID: &run.RunID,
			Now: pgtime.From(s.now), StaleBefore: pgtime.From(s.now.Add(-ClaimStale))}
		claimed, err := s.q.ClaimPolicyFireHost(ctx, key)
		if err != nil {
			s.log.Warn("policy scheduler: could not claim a host for a window", "host_id", t.row.HostID, "policy_id", k.policyID, "error", err)
			s.res.Failures++
			continue
		}
		if claimed == 0 {
			continue
		}
		bg := context.WithoutCancel(ctx)
		_, err = s.deps.CreateRun(ctx, run)
		var refused *RefusedError
		switch {
		case err == nil:
			created++
			s.res.Created++
		case errors.As(err, &refused):
			s.res.Skipped++
			s.log.Info("policy scheduler: run refused for this window", "host_id", t.row.HostID, "policy_id", k.policyID, "reason", refused.Reason)
			if err := s.q.RefusePolicyFireHost(bg, db.RefusePolicyFireHostParams{Refusal: &refused.Reason, PolicyID: k.policyID,
				FireAt: key.FireAt, HostID: t.row.HostID, PatchRunID: &run.RunID}); err != nil {
				s.log.Warn("policy scheduler: could not record a refusal", "host_id", t.row.HostID, "error", err)
			}
		default:
			if errors.Is(err, ErrOpenRun) {
				s.res.Skipped++
			} else {
				s.res.Failures++
				s.log.Warn("policy scheduler: could not create a run; trying again while the window is open", "host_id", t.row.HostID, "policy_id", k.policyID, "error", err)
			}
			if err := s.q.ReleasePolicyFireHost(bg, db.ReleasePolicyFireHostParams{PolicyID: k.policyID, FireAt: key.FireAt,
				HostID: t.row.HostID, PatchRunID: &run.RunID}); err != nil {
				s.log.Warn("policy scheduler: could not release a claim; it goes stale on its own", "host_id", t.row.HostID, "error", err)
			}
		}
	}
	if created > 0 {
		s.audit(ctx, map[string]any{"policy_id": k.policyID, "trigger": "recurring", "fire_at": k.at.UTC().Format(time.RFC3339),
			"host_count": created, "batch_id": batch, "first_for_window": n > 0})
	}
	return nil
}

// onAvailable queues hosts whose pending updates changed since their last policy attempt, or whose
// back-off for the same updates has run out. Each policy shares one rolling batch for its concurrency limit.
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
		next    int
		created int
	}
	policies := map[string]*perPolicy{}
	for _, t := range cands {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		fp, ok := byHost[t.row.HostID]
		if !ok || !s.due(t.row, fp) {
			continue
		}
		pp := policies[t.run.PolicyID]
		if pp == nil {
			pp = &perPolicy{batch: batchID("available", t.run.PolicyID, time.Time{})}
			if err := s.ensureBatch(ctx, pp.batch, t.eff.Schedule); err != nil {
				s.log.Warn("policy scheduler: could not prepare the policy's batch", "policy_id", t.run.PolicyID, "error", err)
				s.res.Failures++
				continue
			}
			policies[t.run.PolicyID] = pp
		}
		run := t.run
		run.RunID, run.BatchID, run.Fingerprint = uuid.NewString(), pp.batch, fp
		run.Stagger = time.Duration(pp.next) * time.Duration(t.eff.Schedule.StaggerSeconds) * time.Second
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
		pp.next++
		bg := context.WithoutCancel(ctx)
		_, err = s.deps.CreateRun(ctx, run)
		var refused *RefusedError
		switch {
		case err == nil:
			pp.created++
			s.res.Created++
		case errors.As(err, &refused):
			s.res.Skipped++
			s.log.Info("policy scheduler: run refused; backing off for these updates", "host_id", t.row.HostID, "policy_id", run.PolicyID, "reason", refused.Reason)
			if err := s.q.RefusePolicyHostTrigger(bg, db.RefusePolicyHostTriggerParams{Refusal: &refused.Reason, HostID: t.row.HostID, PatchRunID: &run.RunID}); err != nil {
				s.log.Warn("policy scheduler: could not record a refusal", "host_id", t.row.HostID, "error", err)
			}
		default:
			if errors.Is(err, ErrOpenRun) {
				s.res.Skipped++
			} else {
				s.res.Failures++
				s.log.Warn("policy scheduler: could not create a run", "host_id", t.row.HostID, "policy_id", run.PolicyID, "error", err)
			}
			s.unclaim(bg, t.row, run.RunID)
		}
	}
	for id, pp := range policies {
		if pp.created > 0 {
			s.audit(ctx, map[string]any{"policy_id": id, "trigger": "on_available", "host_count": pp.created, "batch_id": pp.batch})
		}
	}
	return nil
}

func (s *sweep) due(row db.ListPolicyScheduleLayersRow, fp string) bool {
	if row.TriggerFingerprint == nil || *row.TriggerFingerprint != fp || row.TriggerAttempts == nil || !row.TriggerAttemptedAt.Valid {
		return true
	}
	return !s.now.Before(row.TriggerAttemptedAt.Time.Add(RetryAfter(*row.TriggerAttempts)))
}

func (s *sweep) unclaim(ctx context.Context, row db.ListPolicyScheduleLayersRow, runID string) {
	var err error
	if row.TriggerFingerprint == nil || row.TriggerAttempts == nil {
		err = s.q.DeletePolicyHostTrigger(ctx, db.DeletePolicyHostTriggerParams{HostID: row.HostID, ClaimedRunID: &runID})
	} else {
		err = s.q.RestorePolicyHostTrigger(ctx, db.RestorePolicyHostTriggerParams{Fingerprint: *row.TriggerFingerprint, Attempts: *row.TriggerAttempts,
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

func defaultLayer(ctx context.Context, q *db.Queries) (*policy.Settings, policy.Source, error) {
	row, err := q.GetDefaultPolicySettings(ctx)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, policy.Source{Kind: policy.SourceDefault}, nil
		}
		return nil, policy.Source{}, err
	}
	s, err := policy.Parse(row.Settings)
	if err != nil {
		return nil, policy.Source{}, fmt.Errorf("default policy: %w", err)
	}
	return &s, policy.Source{Kind: policy.SourceDefault, PolicyID: row.ID, PolicyName: row.Name}, nil
}

func effectiveFor(row db.ListPolicyScheduleLayersRow, def *policy.Settings, defSrc policy.Source) (*policy.Effective, string, string, error) {
	ov, err := policy.Parse(row.OverrideSettings)
	if err != nil {
		return nil, "", "", fmt.Errorf("host override: %w", err)
	}
	l := policy.HostLayers{Perms: row.AgentPermissions, Override: &ov, Default: def, DefaultSrc: defSrc}
	policyID, policyName := defSrc.PolicyID, defSrc.PolicyName
	if row.PolicyID != "" {
		s, err := policy.Parse(row.PolicySettings)
		if err != nil {
			return nil, "", "", fmt.Errorf("policy %s: %w", row.PolicyID, err)
		}
		kind := policy.SourceGroup
		if row.TargetType == "host" {
			kind = policy.SourceHost
		}
		l.Assigned, l.AssignedSrc = &s, policy.Source{Kind: kind, PolicyID: row.PolicyID, PolicyName: row.PolicyName}
		policyID, policyName = row.PolicyID, row.PolicyName
	}
	return policy.Combine(l), policyID, policyName, nil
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
