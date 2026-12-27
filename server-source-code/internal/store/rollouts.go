package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/patchfailure"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Rollout errors the API maps to status codes.
var (
	ErrRolloutNotFound  = errors.New("rollout not found")
	ErrRolloutState     = errors.New("the rollout is not in a state that allows this")
	ErrRolloutHost      = errors.New("the host is not in the rollout's current ring")
	ErrRolloutRingMoved = errors.New("the rollout is no longer on that ring")
)

// RingTarget is a group or host a ring patches.
type RingTarget struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

// RingInput is one ring of a policy, in order.
type RingInput struct {
	Targets     []RingTarget `json:"targets"`
	SoakMinutes int32        `json:"soak_minutes"`
	WaitMinutes *int32       `json:"wait_minutes"`
}

// RolloutCheck runs inside an administrator's rollout action, after the rollout is locked, and refuses
// the action by returning an error, which the action returns unchanged.
type RolloutCheck func(ctx context.Context, q *db.Queries, r *db.Rollout) error

// PolicyRings returns a policy's rings in order.
func (s *PoliciesStore) PolicyRings(ctx context.Context, policyID string) ([]db.ListPolicyRingsRow, error) {
	return s.db.DB(ctx).Queries.ListPolicyRings(ctx, policyID)
}

// ReplacePolicyRings replaces every ring of a policy, numbering them from 1 in the order given, and returns
// the rings it replaced. Each target must be an existing host or group.
func (s *PoliciesStore) ReplacePolicyRings(ctx context.Context, policyID string, rings []RingInput, check PolicyWriteCheck) ([]db.ListPolicyRingsRow, error) {
	var before []db.ListPolicyRingsRow
	err := policyWrite(ctx, s.db.DB(ctx), check, func(_ pgx.Tx, q *db.Queries) error {
		if _, err := q.GetPolicyForUpdate(ctx, policyID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrPolicyNotFound
			}
			return err
		}
		var err error
		if before, err = q.ListPolicyRings(ctx, policyID); err != nil {
			return err
		}
		for _, r := range rings {
			for _, t := range r.Targets {
				var ok bool
				var err error
				switch t.Type {
				case "host":
					ok, err = q.LockHostForPolicy(ctx, t.ID)
				case "group":
					ok, err = q.LockHostGroupForPolicy(ctx, t.ID)
				}
				if err != nil {
					return err
				}
				if !ok {
					return ErrPolicyTargetNotFound
				}
			}
		}
		if err := q.DeletePolicyRings(ctx, policyID); err != nil {
			return err
		}
		for i, r := range rings {
			targets, err := json.Marshal(r.Targets)
			if err != nil {
				return err
			}
			if err := q.InsertPolicyRing(ctx, db.InsertPolicyRingParams{ID: uuid.NewString(), PolicyID: policyID, Ordinal: int32(i + 1),
				SoakMinutes: r.SoakMinutes, WaitMinutes: r.WaitMinutes, Targets: targets}); err != nil {
				return err
			}
		}
		return nil
	})
	return before, err
}

// RolloutsForPolicy lists a policy's most recent rollouts.
func (s *PoliciesStore) RolloutsForPolicy(ctx context.Context, policyID string, limit int32) ([]db.Rollout, error) {
	rows, err := s.db.DB(ctx).Queries.ListRolloutsForPolicy(ctx, db.ListRolloutsForPolicyParams{PolicyID: &policyID, Lim: limit})
	if err != nil {
		return nil, err
	}
	out := make([]db.Rollout, len(rows))
	for i, r := range rows {
		out[i] = RolloutWithoutSet(r)
	}
	return out, nil
}

// RolloutWithoutSet is a rollout read without its package set.
func RolloutWithoutSet(r db.ListRolloutsForPolicyRow) db.Rollout {
	return db.Rollout{ID: r.ID, PolicyID: r.PolicyID, PolicyName: r.PolicyName, TriggerRef: r.TriggerRef, Status: r.Status, CurrentRing: r.CurrentRing,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, CompletedAt: r.CompletedAt, Trigger: r.Trigger, FireAt: r.FireAt, RingStartedAt: r.RingStartedAt,
		SoakUntil: r.SoakUntil, HaltedReason: r.HaltedReason, Rings: r.Rings, RingWindowAt: r.RingWindowAt, RingRequestedBy: r.RingRequestedBy}
}

// RolloutDetail is a rollout with its hosts and one page of its events.
type RolloutDetail struct {
	Rollout     db.Rollout
	Hosts       []db.ListRolloutPageHostsRow
	Events      []db.ListRolloutEventsRow
	EventsTotal int32
}

// Rollout returns a rollout with its hosts, their long lists of planned packages only when withPlanned is set, and the events from offset, oldest first, or ErrRolloutNotFound.
func (s *PoliciesStore) Rollout(ctx context.Context, id string, limit, offset int32, withPlanned bool) (*RolloutDetail, error) {
	q := s.db.DB(ctx).Queries
	r, err := q.GetRollout(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrRolloutNotFound
	}
	if err != nil {
		return nil, err
	}
	out := &RolloutDetail{Rollout: r}
	if out.Hosts, err = q.ListRolloutPageHosts(ctx, db.ListRolloutPageHostsParams{RolloutID: id, WithPlanned: withPlanned}); err != nil {
		return nil, err
	}
	if out.Events, err = q.ListRolloutEvents(ctx, db.ListRolloutEventsParams{RolloutID: id, Lim: limit, Off: offset}); err != nil {
		return nil, err
	}
	if out.EventsTotal, err = q.CountRolloutEvents(ctx, id); err != nil {
		return nil, err
	}
	return out, nil
}

func rolloutEvent(ctx context.Context, q *db.Queries, rolloutID, event string, hostID, userID *string, detail map[string]any) error {
	var raw []byte
	if detail != nil {
		raw, _ = json.Marshal(detail)
	}
	return q.InsertRolloutEvent(ctx, db.InsertRolloutEventParams{ID: uuid.NewString(), RolloutID: rolloutID, Event: event, HostID: hostID, UserID: userID, Detail: raw})
}

// rolloutAction locks the rollout, checks it is still on fromRing and passes check, then runs fn.
func (s *PoliciesStore) rolloutAction(ctx context.Context, id string, fromRing int32, check RolloutCheck, fn func(q *db.Queries, r *db.Rollout) error) error {
	return policyWrite(ctx, s.db.DB(ctx), nil, func(tx pgx.Tx, q *db.Queries) error {
		if _, err := tx.Exec(ctx, "SELECT 1 FROM rollouts WHERE id = $1 FOR UPDATE", id); err != nil {
			return err
		}
		r, err := q.GetRollout(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrRolloutNotFound
		}
		if err != nil {
			return err
		}
		if check != nil {
			if err := check(ctx, q, &r); err != nil {
				return err
			}
		}
		if r.CurrentRing != fromRing {
			return ErrRolloutRingMoved
		}
		return fn(q, &r)
	})
}

// ResumeRollout restarts a halted rollout's current ring: failed hosts, and hosts whose run ended badly,
// get a new run, hosts left out for something a person can change are looked at again, and the ring's wait
// starts again. While no host of ring 1 was patched, hosts added to that ring since are taken in.
func (s *PoliciesStore) ResumeRollout(ctx context.Context, id string, fromRing int32, userID *string, check RolloutCheck) error {
	return s.rolloutAction(ctx, id, fromRing, check, func(q *db.Queries, r *db.Rollout) error {
		if r.Status != "halted" {
			return ErrRolloutState
		}
		superseded := SupersededDisconnectedRunMessage
		if _, err := q.SupersedeDisconnectedRolloutRuns(ctx, db.SupersedeDisconnectedRolloutRunsParams{RolloutID: id, RingOrdinal: r.CurrentRing, ErrorMessage: &superseded, FailureCause: patchfailure.AgentDisconnected}); err != nil {
			return err
		}
		added, err := q.RereadRolloutRingOne(ctx, id)
		if err != nil {
			return err
		}
		if added > 0 && check != nil {
			if err := check(ctx, q, r); err != nil {
				return err
			}
		}
		reset, err := q.ResetFailedRolloutHosts(ctx, db.ResetFailedRolloutHostsParams{RolloutID: id, RingOrdinal: r.CurrentRing,
			RetrySkipped: []string{RolloutSkippedManual, RolloutSkippedNeverReported, RolloutSkippedOtherPolicy}})
		if err != nil {
			return err
		}
		if _, err := q.ResumeRollout(ctx, db.ResumeRolloutParams{ID: id, RequestedBy: userID}); err != nil {
			return err
		}
		return rolloutEvent(ctx, q, id, "resumed", nil, userID, map[string]any{"ring": r.CurrentRing, "hosts_retried": reset + added})
	})
}

const ringTimeoutHalt = " did not pass within "

// Why a rollout leaves a host out until somebody changes it; a resume tries these hosts again.
const (
	RolloutSkippedManual        = "its trigger is set to Manual, so a rollout does not patch it"
	RolloutSkippedNeverReported = "the host has never reported, so it cannot be patched"
	RolloutSkippedOtherPolicy   = "the host is no longer under this policy"
)

// SupersededDisconnectedRunMessage ends a run whose agent disconnected once a resume retries its host.
const SupersededDisconnectedRunMessage = "Superseded by a retry after the agent disconnected"

// RingTimeoutHaltReason is the halt reason for a ring that did not pass within its wait.
func RingTimeoutHaltReason(ring int32, wait, waiting string) string {
	return fmt.Sprintf("ring %d%s%s: %s", ring, ringTimeoutHalt, wait, waiting)
}

// SkipRolloutHost takes a host out of the rollout's current ring, so the ring no longer waits for it. A halted
// rollout runs again, its ring's wait starting afresh, once nothing in the ring blocks it: no failed host, and
// after a timeout halt no host that has not passed either.
func (s *PoliciesStore) SkipRolloutHost(ctx context.Context, id, hostID string, fromRing int32, userID *string, check RolloutCheck) error {
	return s.rolloutAction(ctx, id, fromRing, check, func(q *db.Queries, r *db.Rollout) error {
		if r.Status != "running" && r.Status != "halted" {
			return ErrRolloutState
		}
		detail := "skipped by an administrator"
		n, err := q.SkipRolloutHost(ctx, db.SkipRolloutHostParams{RolloutID: id, HostID: hostID, RingOrdinal: r.CurrentRing, Detail: &detail})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrRolloutHost
		}
		detailMap := map[string]any{"ring": r.CurrentRing, "by": "administrator"}
		if r.Status == "halted" {
			blocking, err := q.CountFailedRolloutRingHosts(ctx, db.CountFailedRolloutRingHostsParams{RolloutID: id, RingOrdinal: r.CurrentRing})
			if err == nil && r.HaltedReason != nil && strings.Contains(*r.HaltedReason, ringTimeoutHalt) {
				blocking, err = q.CountUnfinishedRolloutRingHosts(ctx, db.CountUnfinishedRolloutRingHostsParams{RolloutID: id, RingOrdinal: r.CurrentRing})
			}
			if err != nil {
				return err
			}
			if blocking == 0 {
				if _, err := q.ResumeRollout(ctx, db.ResumeRolloutParams{ID: id, RequestedBy: userID}); err != nil {
					return err
				}
				detailMap["halt_cleared"] = true
			}
		}
		return rolloutEvent(ctx, q, id, "host_skipped", &hostID, userID, detailMap)
	})
}

// OverrideRollout starts the next ring now, skipping the current ring's remaining hosts, its gate and
// its soak; after the last ring it completes the rollout. setFor builds ring 1's package set.
func (s *PoliciesStore) OverrideRollout(ctx context.Context, id string, fromRing int32, userID *string, check RolloutCheck,
	setFor func(context.Context, *db.Queries, []db.ListRolloutRingHostsRow) ([]byte, error)) error {
	return s.rolloutAction(ctx, id, fromRing, check, func(q *db.Queries, r *db.Rollout) error {
		from := []string{"running", "soaking", "halted"}
		if r.Status != "running" && r.Status != "soaking" && r.Status != "halted" {
			return ErrRolloutState
		}
		detail := "skipped by an override"
		skipped, err := q.SkipOpenRolloutHosts(ctx, db.SkipOpenRolloutHostsParams{RolloutID: id, RingOrdinal: r.CurrentRing, Detail: &detail})
		if err != nil {
			return err
		}
		var set []byte
		if r.CurrentRing == 1 && setFor != nil {
			ring := r.CurrentRing
			rows, err := q.ListRolloutRingHosts(ctx, db.ListRolloutRingHostsParams{RolloutID: id, RingOrdinal: &ring})
			if err != nil {
				return err
			}
			if set, err = setFor(ctx, q, rows); err != nil {
				return err
			}
		}
		last, err := q.MaxRolloutRing(ctx, id)
		if err != nil {
			return err
		}
		if r.CurrentRing >= last {
			if _, err := q.CompleteRollout(ctx, db.CompleteRolloutParams{ID: id, Ring: r.CurrentRing, Now: pgtime.Now(), FromStatuses: from}); err != nil {
				return err
			}
			if err := rolloutEvent(ctx, q, id, "completed", nil, userID, map[string]any{"by": "override"}); err != nil {
				return err
			}
		} else if _, err := q.AdvanceRollout(ctx, db.AdvanceRolloutParams{ID: id, Ring: r.CurrentRing, FromStatuses: from, PackageSet: set, RequestedBy: userID}); err != nil {
			return err
		}
		if err := rolloutEvent(ctx, q, id, "override", nil, userID, map[string]any{"from_ring": r.CurrentRing, "hosts_skipped": skipped}); err != nil {
			return err
		}
		if r.CurrentRing >= last {
			return nil
		}
		return rolloutEvent(ctx, q, id, "ring_started", nil, userID, map[string]any{"ring": r.CurrentRing + 1, "by": "override"})
	})
}

// CancelRollout abandons a rollout: hosts not yet started are skipped, runs already queued are left to
// finish, and the policy can start a new rollout.
func (s *PoliciesStore) CancelRollout(ctx context.Context, id string, fromRing int32, userID *string, check RolloutCheck) error {
	return s.rolloutAction(ctx, id, fromRing, check, func(q *db.Queries, r *db.Rollout) error {
		n, err := q.CancelRollout(ctx, db.CancelRolloutParams{ID: id, Now: pgtime.Now()})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrRolloutState
		}
		detail := "the rollout was cancelled"
		skipped, err := q.SkipPendingRolloutHosts(ctx, db.SkipPendingRolloutHostsParams{RolloutID: id, Detail: &detail})
		if err != nil {
			return err
		}
		return rolloutEvent(ctx, q, id, "cancelled", nil, userID, map[string]any{"ring": r.CurrentRing, "hosts_skipped": skipped})
	})
}
