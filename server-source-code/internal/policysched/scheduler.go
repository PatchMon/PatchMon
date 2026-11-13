// Package policysched fires host policy schedules: recurring windows and on-available triggers.
package policysched

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/jackc/pgx/v5"
)

// OnAvailableCooldown is how long after a policy run a host waits before another on-available run,
// unless it has reported since.
const OnAvailableCooldown = time.Hour

// ErrOpenRun is returned by CreateRun when the host already has an open patch run.
var ErrOpenRun = errors.New("host already has an open patch run")

// Run is a patch run a policy schedule asks for.
type Run struct {
	HostID          string
	ContextHost     string
	PolicyID        string
	PolicyName      string
	Trigger         string
	FireAt          *time.Time
	Delay           time.Duration
	RebootPolicy    string
	PendingApproval bool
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
	b, _ := json.Marshal(m)
	return b
}

// Deps are what a sweep needs besides the context's database.
type Deps struct {
	// CreateRun creates and queues the run through the same path as a manual trigger.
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

// Sweep evaluates every host's schedule in one context (only onlyHost when set, for the report hook,
// which checks on-available triggers only). ctx must carry that context and d is its database. A
// transaction-scoped advisory lock makes a second process skip the tick, and policy_fires makes a
// recurring window fire once however often the sweep runs.
func Sweep(ctx context.Context, d *database.DB, contextHost, onlyHost string, deps Deps) (Result, error) {
	var res Result
	now := time.Now().UTC()
	if deps.Now != nil {
		now = deps.Now().UTC()
	}
	log := deps.Log
	if log == nil {
		log = slog.Default()
	}
	tx, err := d.Begin(ctx)
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := d.Queries.WithTx(tx)
	locked, err := q.TryPolicySchedulerLock(ctx)
	if err != nil {
		return res, err
	}
	if !locked {
		return res, nil
	}
	res.Locked = true

	var only *string
	if onlyHost != "" {
		only = &onlyHost
	}
	rows, err := d.Queries.ListPolicyScheduleLayers(ctx, only)
	if err != nil {
		return res, err
	}
	def, defSrc, err := defaultLayer(ctx, d.Queries)
	if err != nil {
		return res, err
	}
	ringed, err := d.Queries.ListPolicyIDsWithRings(ctx)
	if err != nil {
		return res, err
	}
	hasRings := make(map[string]bool, len(ringed))
	for _, id := range ringed {
		hasRings[id] = true
	}
	fires := map[fireKey]bool{}
	orgTZ := ""
	if deps.OrgTimezone != nil {
		orgTZ = deps.OrgTimezone(ctx)
	}

	for _, row := range rows {
		e, policyID, policyName, err := effectiveFor(row, def, defSrc)
		if err != nil {
			log.Warn("policy scheduler: unreadable policy settings", "host_id", row.HostID, "error", err)
			res.Failures++
			continue
		}
		if policyID == "" || hasRings[policyID] {
			continue
		}
		run := Run{HostID: row.HostID, ContextHost: contextHost, PolicyID: policyID, PolicyName: policyName,
			Trigger: e.Schedule.Trigger, RebootPolicy: e.Reboot.RebootPolicy, PendingApproval: e.Schedule.Approval == "approve_first"}
		switch e.Schedule.Trigger {
		case "recurring":
			if onlyHost != "" {
				continue
			}
			fireAt, ok := policy.OpenWindow(e.Schedule, now, location(e.Schedule.Timezone, orgTZ))
			if !ok {
				continue
			}
			key := fireKey{policyID, fireAt}
			fireNow, seen := fires[key]
			if !seen {
				n, err := q.InsertPolicyFire(ctx, db.InsertPolicyFireParams{PolicyID: policyID, FireAt: pgtime.From(fireAt)})
				if err != nil {
					return res, err
				}
				fireNow = n > 0
				fires[key] = fireNow
				if fireNow {
					res.Fired++
				}
			}
			if !fireNow {
				continue
			}
			run.FireAt = &fireAt
		case "on_available", "on_available_delay":
			due, err := onAvailableDue(ctx, d.Queries, row.HostID, e.Schedule.Scope, now)
			if err != nil {
				return res, err
			}
			if !due {
				continue
			}
			if e.Schedule.Trigger == "on_available_delay" && e.Schedule.DelayMinutes != nil {
				run.Delay = time.Duration(*e.Schedule.DelayMinutes) * time.Minute
			}
		default:
			continue
		}
		if e.Schedule.Scope == "security" {
			log.Info("policy scheduler: security-only runs are not supported yet; skipping", "host_id", row.HostID, "policy_id", policyID)
			res.Skipped++
			continue
		}
		open, err := d.Queries.HostHasOpenPatchWork(ctx, row.HostID)
		if err != nil {
			return res, err
		}
		if open {
			res.Skipped++
			continue
		}
		if deps.CreateRun == nil {
			continue
		}
		if _, err := deps.CreateRun(ctx, run); err != nil {
			if errors.Is(err, ErrOpenRun) {
				res.Skipped++
				continue
			}
			log.Warn("policy scheduler: could not create a run", "host_id", row.HostID, "policy_id", policyID, "error", err)
			res.Failures++
			continue
		}
		res.Created++
	}
	return res, tx.Commit(ctx)
}

type fireKey struct {
	policyID string
	at       time.Time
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

func onAvailableDue(ctx context.Context, q *db.Queries, hostID, scope string, now time.Time) (bool, error) {
	counts, err := q.GetHostUpdateCounts(ctx, hostID)
	if err != nil {
		return false, err
	}
	if counts.Updates == 0 || (scope == "security" && counts.SecurityUpdates == 0) {
		return false, nil
	}
	recent, err := q.HostHasRecentPolicyRun(ctx, db.HostHasRecentPolicyRunParams{HostID: hostID, Since: pgtime.From(now.Add(-OnAvailableCooldown))})
	if err != nil {
		return false, err
	}
	return !recent, nil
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
