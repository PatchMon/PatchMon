package policysched

import (
	"context"
	"errors"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/jackc/pgx/v5"
)

// What a host's policy does next.
const (
	NextNothing   = "none"
	NextWindow    = "window"
	NextAvailable = "available"
	NextHalted    = "halted"
)

// Next is what a host's policy does next on its own.
type Next struct {
	Kind       string
	PolicyName string
	// Start and End are the window, Location the zone it is set in.
	Start, End time.Time
	Location   *time.Location
	// NotBefore marks a start that a rollout or a coordination rule can move to later, never to earlier.
	NotBefore     bool
	NeedsApproval bool
	// SecurityOnly marks a window that passes without a run when the host has no security updates.
	SecurityOnly bool
}

// NextFor says when Sweep would patch the host next. It writes nothing.
func NextFor(ctx context.Context, d *database.DB, hostID, orgTZ string, now time.Time) (Next, error) {
	none := Next{Kind: NextNothing}
	s := &sweep{q: d.Queries, d: d, now: now.UTC()}
	rows, err := s.q.ListPolicyScheduleLayers(ctx, []string{hostID})
	if err != nil {
		return none, err
	}
	if len(rows) == 0 {
		return none, policy.ErrHostNotFound
	}
	def, defSrc, err := policy.DefaultLayer(ctx, s.q)
	if err != nil {
		return none, err
	}
	row := rows[0]
	e, policyID, policyName, err := policy.FromScheduleLayers(row, def, defSrc)
	if err != nil {
		return none, err
	}
	if policyID == "" || row.HostStatus == "pending" || (e.Schedule.Trigger != "recurring" && !onAvailable(e.Schedule)) {
		return none, nil
	}
	n := Next{Kind: NextAvailable, PolicyName: policyName, NeedsApproval: e.Schedule.Approval == "approve_first", SecurityOnly: e.Schedule.Scope == "security"}
	ring, err := s.q.GetHostRing(ctx, db.GetHostRingParams{PolicyID: policyID, HostID: hostID})
	if err != nil {
		return none, err
	}
	if ring.Rings > 0 {
		rp, err := s.ringPolicy(row, def, defSrc, orgTZ)
		if err != nil {
			return none, err
		}
		return s.nextInRings(ctx, n, hostID, e.Schedule, orgTZ, rp, ring.HostRing)
	}
	if e.Schedule.Trigger != "recurring" {
		return n, nil
	}
	loc := policy.Location(e.Schedule.Timezone, orgTZ)
	from := s.now
	if at, ok := policy.OpenWindow(e.Schedule, s.now, loc); ok {
		st, err := s.windowState(ctx, policyID, hostID, at)
		if err != nil {
			return none, err
		}
		if !st.Covered {
			return s.window(ctx, n, hostID, at, e.Schedule, loc)
		}
		from = from.Add(time.Nanosecond)
	}
	at, ok := policy.NextWindow(e.Schedule, from, loc)
	if !ok {
		return none, nil
	}
	return s.window(ctx, n, hostID, at, e.Schedule, loc)
}

func (s *sweep) windowState(ctx context.Context, policyID, hostID string, at time.Time) (db.PolicyWindowStateRow, error) {
	return s.q.PolicyWindowState(ctx, db.PolicyWindowStateParams{PolicyID: policyID, FireAt: pgtime.From(at), HostID: hostID, StaleSeconds: ClaimStale.Seconds()})
}

func (s *sweep) window(ctx context.Context, n Next, hostID string, at time.Time, sc policy.ScheduleSettings, loc *time.Location) (Next, error) {
	n.Kind, n.Start, n.End, n.Location = NextWindow, at, at.Add(policy.WindowLength(sc)), loc
	held, err := HeldByRules(ctx, s.q, hostID, false)
	n.NotBefore = n.NotBefore || held
	return n, err
}

// HeldByRules reports whether a coordination rule can hold a patch run, or a reboot, of the host.
func HeldByRules(ctx context.Context, q *db.Queries, hostID string, reboot bool) (bool, error) {
	rules, err := q.ListCoordinationRulesForHost(ctx, hostID)
	for _, r := range rules {
		if reboot || !r.RebootsOnly {
			return true, err
		}
	}
	return false, err
}

// nextInRings gives the earliest window in which a rollout of rp could patch the host; see startRollout and timing.
func (s *sweep) nextInRings(ctx context.Context, n Next, hostID string, own policy.ScheduleSettings, orgTZ string, rp *ringPolicy, ring int32) (Next, error) {
	none := Next{Kind: NextNothing}
	n.NotBefore = true
	r, err := s.q.GetHostRollout(ctx, db.GetHostRolloutParams{PolicyID: &rp.id, HostID: hostID, WindowClosed: store.WindowClosedMessage})
	active := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return none, err
	}
	waits := active && r.HostWaits
	if ring == 0 && !waits {
		return none, nil
	}
	if active && r.Status == RolloutHalted {
		return Next{Kind: NextHalted, PolicyName: n.PolicyName}, nil
	}
	if rp.sched.Trigger != "recurring" && !onAvailable(rp.sched) {
		return none, nil
	}

	at := s.now
	hasOwn := own.Trigger == "recurring" && !sameWindow(own, rp.sched)
	reached := waits && r.HostRing == r.CurrentRing && r.RingWindowAt.Valid
	if rp.sched.Trigger == "recurring" && (!hasOwn || !reached) {
		var ok bool
		at, ok, err = s.ringWindow(ctx, rp, hostID, r, active, waits, ring)
		if err != nil || !ok {
			return none, err
		}
	}
	if hasOwn {
		loc := policy.Location(own.Timezone, orgTZ)
		from := at
		if from.Before(s.now) {
			from = s.now
		}
		start, ok := policy.OpenWindow(own, from, loc)
		if !ok {
			start, ok = policy.NextWindow(own, from, loc)
		}
		if !ok {
			return none, nil
		}
		n, err = s.window(ctx, n, hostID, start, own, loc)
		if start.Before(at) {
			n.Start = at
		}
		return n, err
	}
	if rp.sched.Trigger != "recurring" {
		return n, nil
	}
	return s.window(ctx, n, hostID, at, rp.sched, rp.loc)
}

// ringWindow is the first window of the policy that can reach the host's ring.
func (s *sweep) ringWindow(ctx context.Context, rp *ringPolicy, hostID string, r db.GetHostRolloutRow, active, waits bool, ring int32) (time.Time, bool, error) {
	from := s.now
	if waits {
		if r.HostRing == r.CurrentRing && rp.fireAt != nil {
			since := s.now
			switch {
			case r.RingWindowAt.Valid:
				since = r.RingWindowAt.Time
			case r.RingStartedAt.Valid:
				since = r.RingStartedAt.Time
			}
			if !rp.fireAt.Before(since) {
				return *rp.fireAt, true, nil
			}
		}
		if r.Status == RolloutSoaking && r.SoakUntil.Valid && r.SoakUntil.Time.After(from) {
			from = r.SoakUntil.Time
		}
		at, ok := policy.NextWindow(rp.sched, from, rp.loc)
		return at, ok, nil
	}
	at, ok := time.Time{}, false
	if rp.fireAt != nil && !active {
		st, err := s.windowState(ctx, rp.id, hostID, *rp.fireAt)
		if err != nil {
			return at, false, err
		}
		if !st.Fired {
			at, ok = *rp.fireAt, true
		}
	}
	if !ok {
		if rp.fireAt != nil {
			from = from.Add(time.Nanosecond)
		}
		at, ok = policy.NextWindow(rp.sched, from, rp.loc)
	}
	if ok && ring > 1 {
		at, ok = policy.NextWindow(rp.sched, at.Add(time.Nanosecond), rp.loc)
	}
	return at, ok, nil
}
