package store

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Rollout errors the API maps to status codes.
var (
	ErrRolloutNotFound = errors.New("rollout not found")
	ErrRolloutState    = errors.New("the rollout is not in a state that allows this")
	ErrRolloutHost     = errors.New("the host is not in the rollout's current ring")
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

// PolicyRings returns a policy's rings in order.
func (s *PoliciesStore) PolicyRings(ctx context.Context, policyID string) ([]db.ListPolicyRingsRow, error) {
	return s.db.DB(ctx).Queries.ListPolicyRings(ctx, policyID)
}

// ReplacePolicyRings replaces every ring of a policy, numbering them from 1 in the order given. Each
// target must be an existing host or group.
func (s *PoliciesStore) ReplacePolicyRings(ctx context.Context, policyID string, rings []RingInput, check PolicyWriteCheck) error {
	return policyWrite(ctx, s.db.DB(ctx), check, func(_ pgx.Tx, q *db.Queries) error {
		if _, err := q.GetPolicyForUpdate(ctx, policyID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrPolicyNotFound
			}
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
}

// RolloutsForPolicy lists a policy's most recent rollouts.
func (s *PoliciesStore) RolloutsForPolicy(ctx context.Context, policyID string, limit int32) ([]db.Rollout, error) {
	return s.db.DB(ctx).Queries.ListRolloutsForPolicy(ctx, db.ListRolloutsForPolicyParams{PolicyID: &policyID, Lim: limit})
}

// Rollout returns a rollout with its hosts and events, or ErrRolloutNotFound.
func (s *PoliciesStore) Rollout(ctx context.Context, id string) (*db.Rollout, []db.ListRolloutRingHostsRow, []db.ListRolloutEventsRow, error) {
	q := s.db.DB(ctx).Queries
	r, err := q.GetRollout(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil, ErrRolloutNotFound
	}
	if err != nil {
		return nil, nil, nil, err
	}
	hosts, err := q.ListRolloutRingHosts(ctx, db.ListRolloutRingHostsParams{RolloutID: id})
	if err != nil {
		return nil, nil, nil, err
	}
	events, err := q.ListRolloutEvents(ctx, id)
	if err != nil {
		return nil, nil, nil, err
	}
	return &r, hosts, events, nil
}

func rolloutEvent(ctx context.Context, q *db.Queries, rolloutID, event string, hostID, userID *string, detail map[string]any) error {
	var raw []byte
	if detail != nil {
		raw, _ = json.Marshal(detail)
	}
	return q.InsertRolloutEvent(ctx, db.InsertRolloutEventParams{ID: uuid.NewString(), RolloutID: rolloutID, Event: event, HostID: hostID, UserID: userID, Detail: raw})
}

func lockedRollout(ctx context.Context, q *db.Queries, tx pgx.Tx, id string) (*db.Rollout, error) {
	if _, err := tx.Exec(ctx, "SELECT 1 FROM rollouts WHERE id = $1 FOR UPDATE", id); err != nil {
		return nil, err
	}
	r, err := q.GetRollout(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrRolloutNotFound
	}
	return &r, err
}

// ResumeRollout restarts a halted rollout's current ring: failed hosts get a new run and the ring's wait starts again.
func (s *PoliciesStore) ResumeRollout(ctx context.Context, id string, userID *string) error {
	return policyWrite(ctx, s.db.DB(ctx), nil, func(tx pgx.Tx, q *db.Queries) error {
		r, err := lockedRollout(ctx, q, tx, id)
		if err != nil {
			return err
		}
		if r.Status != "halted" {
			return ErrRolloutState
		}
		reset, err := q.ResetFailedRolloutHosts(ctx, db.ResetFailedRolloutHostsParams{RolloutID: id, RingOrdinal: r.CurrentRing})
		if err != nil {
			return err
		}
		if _, err := q.ResumeRollout(ctx, db.ResumeRolloutParams{ID: id, Now: pgtime.Now()}); err != nil {
			return err
		}
		return rolloutEvent(ctx, q, id, "resumed", nil, userID, map[string]any{"ring": r.CurrentRing, "hosts_retried": reset})
	})
}

// SkipRolloutHost takes a host out of the rollout's current ring, so the ring no longer waits for it.
func (s *PoliciesStore) SkipRolloutHost(ctx context.Context, id, hostID string, userID *string) error {
	return policyWrite(ctx, s.db.DB(ctx), nil, func(tx pgx.Tx, q *db.Queries) error {
		r, err := lockedRollout(ctx, q, tx, id)
		if err != nil {
			return err
		}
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
		return rolloutEvent(ctx, q, id, "host_skipped", &hostID, userID, map[string]any{"ring": r.CurrentRing, "by": "administrator"})
	})
}

// OverrideRollout starts the next ring now, skipping the current ring's remaining hosts, its gate and
// its soak; after the last ring it completes the rollout. setFor builds ring 1's package set.
func (s *PoliciesStore) OverrideRollout(ctx context.Context, id string, userID *string, setFor func(context.Context, *db.Queries, []db.ListRolloutRingHostsRow) ([]byte, error)) error {
	return policyWrite(ctx, s.db.DB(ctx), nil, func(tx pgx.Tx, q *db.Queries) error {
		r, err := lockedRollout(ctx, q, tx, id)
		if err != nil {
			return err
		}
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
		} else if _, err := q.AdvanceRollout(ctx, db.AdvanceRolloutParams{ID: id, Ring: r.CurrentRing, Now: pgtime.Now(), FromStatuses: from, PackageSet: set}); err != nil {
			return err
		}
		return rolloutEvent(ctx, q, id, "override", nil, userID, map[string]any{"from_ring": r.CurrentRing, "hosts_skipped": skipped})
	})
}
