package store

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Policy errors the API maps to status codes.
var (
	ErrPolicyNotFound       = errors.New("policy not found")
	ErrPolicyTargetNotFound = errors.New("host or host group not found")
	ErrPolicyHostNotFound   = errors.New("host not found")
	ErrReorderSet           = errors.New("reorder must list every policy except the default exactly once")
)

// DefaultPolicyError is returned when a change would break the default policy's guarantees.
type DefaultPolicyError struct{ Reason string }

func (e *DefaultPolicyError) Error() string { return e.Reason }

// PolicyInput is a policy create or update; Settings must already be a validated, marshalled document.
type PolicyInput struct {
	Name        string
	Description *string
	Priority    *int32
	IsDefault   *bool
	Settings    []byte
}

// ListPolicies returns every policy, default last, the rest by priority then age.
func (s *PoliciesStore) ListPolicies(ctx context.Context) ([]db.ListPoliciesRow, error) {
	return s.db.DB(ctx).Queries.ListPolicies(ctx)
}

// GetPolicy returns a policy, or nil when it does not exist.
func (s *PoliciesStore) GetPolicy(ctx context.Context, id string) (*db.Policy, error) {
	row, err := s.db.DB(ctx).Queries.GetPolicy(ctx, id)
	return nilIfNoRows(&row, err)
}

// PolicyWriteCheck runs inside a policy write's transaction, before and after the change, and refuses
// the write by returning an error, which the write returns unchanged.
type PolicyWriteCheck interface {
	Before(ctx context.Context, q *db.Queries) error
	After(ctx context.Context, q *db.Queries) error
}

// policyWrite runs fn in one transaction. With a check it first takes the policies_write lock, so two
// writes that each pass their check cannot combine into a state neither was checked against.
func policyWrite(ctx context.Context, d *database.DB, check PolicyWriteCheck, fn func(tx pgx.Tx, q *db.Queries) error) error {
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := d.Queries.WithTx(tx)
	if check != nil {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('policies_write'))"); err != nil {
			return err
		}
		if err := check.Before(ctx, q); err != nil {
			return err
		}
	}
	if err := fn(tx, q); err != nil {
		return err
	}
	if check != nil {
		if err := check.After(ctx, q); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// CreatePolicy adds a non-default policy. Without a priority it goes after every other policy.
func (s *PoliciesStore) CreatePolicy(ctx context.Context, in PolicyInput, check PolicyWriteCheck) (*db.Policy, error) {
	if in.IsDefault != nil && *in.IsDefault {
		return nil, &DefaultPolicyError{Reason: "There is already a default policy, and there can only be one"}
	}
	var out db.Policy
	err := policyWrite(ctx, s.db.DB(ctx), check, func(tx pgx.Tx, q *db.Queries) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('policies_priority'))"); err != nil {
			return err
		}
		priority := int32(0)
		var err error
		if in.Priority != nil {
			priority = *in.Priority
		} else if priority, err = q.NextPolicyPriority(ctx); err != nil {
			return err
		}
		id := uuid.NewString()
		if err := Policies.lock(ctx, tx); err != nil {
			return err
		}
		if err := Policies.guarded(ctx, tx, id, func() error {
			return q.InsertPolicy(ctx, db.InsertPolicyParams{ID: id, Name: in.Name, Description: in.Description, Priority: priority, Settings: in.Settings})
		}); err != nil {
			return err
		}
		out, err = q.GetPolicy(ctx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdatePolicy replaces a policy's name, description, priority and settings. The default policy keeps
// its priority and its default flag.
func (s *PoliciesStore) UpdatePolicy(ctx context.Context, id string, in PolicyInput, check PolicyWriteCheck) (*db.Policy, error) {
	var out db.Policy
	err := policyWrite(ctx, s.db.DB(ctx), check, func(tx pgx.Tx, q *db.Queries) error {
		if err := Policies.lock(ctx, tx); err != nil {
			return err
		}
		cur, err := q.GetPolicyForUpdate(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrPolicyNotFound
		}
		if err != nil {
			return err
		}
		if in.IsDefault != nil && *in.IsDefault != cur.IsDefault {
			if cur.IsDefault {
				return &DefaultPolicyError{Reason: "The default policy cannot stop being the default"}
			}
			return &DefaultPolicyError{Reason: "There is already a default policy, and there can only be one"}
		}
		priority := cur.Priority
		if in.Priority != nil {
			if cur.IsDefault && *in.Priority != cur.Priority {
				return &DefaultPolicyError{Reason: "The default policy always comes last, so its priority cannot change"}
			}
			priority = *in.Priority
		}
		if err := Policies.guarded(ctx, tx, id, func() error {
			return q.UpdatePolicy(ctx, db.UpdatePolicyParams{ID: id, Name: in.Name, Description: in.Description, Priority: priority, Settings: in.Settings})
		}); err != nil {
			return err
		}
		out, err = q.GetPolicy(ctx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// DeletePolicy removes a non-default policy and its assignments.
func (s *PoliciesStore) DeletePolicy(ctx context.Context, id string, check PolicyWriteCheck) error {
	return policyWrite(ctx, s.db.DB(ctx), check, func(_ pgx.Tx, q *db.Queries) error {
		cur, err := q.GetPolicy(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrPolicyNotFound
		}
		if err != nil {
			return err
		}
		if cur.IsDefault {
			return &DefaultPolicyError{Reason: "The default policy cannot be deleted"}
		}
		n, err := q.DeletePolicy(ctx, id)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrPolicyNotFound
		}
		return nil
	})
}

// ReorderPolicies sets priorities 10, 20, 30 ... in the order given, in one transaction.
// ids must name every non-default policy exactly once.
func (s *PoliciesStore) ReorderPolicies(ctx context.Context, ids []string, check PolicyWriteCheck) error {
	return policyWrite(ctx, s.db.DB(ctx), check, func(tx pgx.Tx, q *db.Queries) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('policies_priority'))"); err != nil {
			return err
		}
		all, err := q.ListPolicies(ctx)
		if err != nil {
			return err
		}
		want := map[string]bool{}
		for _, p := range all {
			if p.IsDefault {
				if slices.Contains(ids, p.ID) {
					return &DefaultPolicyError{Reason: "The default policy always comes last and cannot be reordered"}
				}
				continue
			}
			want[p.ID] = true
		}
		if len(ids) != len(want) {
			return ErrReorderSet
		}
		seen := map[string]bool{}
		for i, id := range ids {
			if !want[id] || seen[id] {
				return ErrReorderSet
			}
			seen[id] = true
			if _, err := q.SetPolicyPriority(ctx, db.SetPolicyPriorityParams{ID: id, Priority: int32((i + 1) * 10)}); err != nil {
				return err
			}
		}
		return nil
	})
}

// ListAssignments returns a policy's assignments with the group or host name.
func (s *PoliciesStore) ListAssignments(ctx context.Context, policyID string) ([]db.ListPolicyAssignmentsRow, error) {
	if p, err := s.GetPolicy(ctx, policyID); err != nil {
		return nil, err
	} else if p == nil {
		return nil, ErrPolicyNotFound
	}
	return s.db.DB(ctx).Queries.ListPolicyAssignments(ctx, policyID)
}

// AddAssignment assigns a policy to a group or host; it reports whether the assignment is new. The
// target row is locked FOR KEY SHARE, so a concurrent delete waits and its trigger then removes the row.
func (s *PoliciesStore) AddAssignment(ctx context.Context, policyID, targetType, targetID string, check PolicyWriteCheck) (string, bool, error) {
	var id string
	var created bool
	err := policyWrite(ctx, s.db.DB(ctx), check, func(_ pgx.Tx, q *db.Queries) error {
		p, err := q.GetPolicy(ctx, policyID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrPolicyNotFound
		}
		if err != nil {
			return err
		}
		if p.IsDefault {
			return &DefaultPolicyError{Reason: "The default policy applies to every host that no other policy covers, so it is not assigned"}
		}
		var exists bool
		switch targetType {
		case "host":
			exists, err = q.LockHostForPolicy(ctx, targetID)
		case "group":
			exists, err = q.LockHostGroupForPolicy(ctx, targetID)
		default:
			return fmt.Errorf("unknown target type %q", targetType)
		}
		if err != nil {
			return err
		}
		if !exists {
			return ErrPolicyTargetNotFound
		}
		row, err := q.InsertPolicyAssignment(ctx, db.InsertPolicyAssignmentParams{PolicyID: policyID, TargetType: targetType, TargetID: targetID})
		if err != nil {
			return err
		}
		id, created = row.ID, row.Created
		return nil
	})
	if err != nil {
		return "", false, err
	}
	return id, created, nil
}

// GetAssignment returns one assignment of a policy, or nil.
func (s *PoliciesStore) GetAssignment(ctx context.Context, policyID, id string) (*db.PolicyAssignment, error) {
	row, err := s.db.DB(ctx).Queries.GetPolicyAssignment(ctx, db.GetPolicyAssignmentParams{ID: id, PolicyID: policyID})
	return nilIfNoRows(&row, err)
}

// RemoveAssignment deletes one assignment of a policy.
func (s *PoliciesStore) RemoveAssignment(ctx context.Context, policyID, id string, check PolicyWriteCheck) error {
	return policyWrite(ctx, s.db.DB(ctx), check, func(_ pgx.Tx, q *db.Queries) error {
		n, err := q.DeletePolicyAssignment(ctx, db.DeletePolicyAssignmentParams{ID: id, PolicyID: policyID})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrPolicyNotFound
		}
		return nil
	})
}

// SetHostOverride stores a host's override document, replacing any earlier one.
func (s *PoliciesStore) SetHostOverride(ctx context.Context, hostID string, settings []byte, check PolicyWriteCheck) error {
	err := policyWrite(ctx, s.db.DB(ctx), check, func(_ pgx.Tx, q *db.Queries) error {
		if err := q.UpsertHostPolicyOverride(ctx, db.UpsertHostPolicyOverrideParams{HostID: hostID, Settings: settings}); err != nil {
			return err
		}
		return q.AcknowledgeClearedLegacyIntegrationsNote(ctx, hostID)
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23503" {
		return ErrPolicyHostNotFound
	}
	return err
}

// DeleteHostOverride removes a host's override; it reports whether there was one.
func (s *PoliciesStore) DeleteHostOverride(ctx context.Context, hostID string, check PolicyWriteCheck) (bool, error) {
	var removed bool
	err := policyWrite(ctx, s.db.DB(ctx), check, func(_ pgx.Tx, q *db.Queries) error {
		n, err := q.DeleteHostPolicyOverride(ctx, hostID)
		if err != nil {
			return err
		}
		removed = n > 0
		return q.AcknowledgeClearedLegacyIntegrationsNote(ctx, hostID)
	})
	return removed, err
}

// HostExists reports whether a host exists in the request's context.
func (s *PoliciesStore) HostExists(ctx context.Context, hostID string) (bool, error) {
	return s.db.DB(ctx).Queries.HostExists(ctx, hostID)
}

// AllHostIDs lists every host.
func (s *PoliciesStore) AllHostIDs(ctx context.Context) ([]string, error) {
	return s.db.DB(ctx).Queries.ListAllHostIDs(ctx)
}

// HostIDsForPolicies lists the hosts assigned to any of the policies, directly or through a group.
func (s *PoliciesStore) HostIDsForPolicies(ctx context.Context, policyIDs []string) ([]string, error) {
	if len(policyIDs) == 0 {
		return nil, nil
	}
	return s.db.DB(ctx).Queries.ListHostIDsForPolicies(ctx, policyIDs)
}

// HostIDsInGroup lists a group's member hosts.
func (s *PoliciesStore) HostIDsInGroup(ctx context.Context, groupID string) ([]string, error) {
	return s.db.DB(ctx).Queries.ListHostIDsInGroup(ctx, groupID)
}

// EditHostOverride rewrites the host's override in one policy write: edit gets the current settings (nil
// when there is none) and returns the new ones, so two edits at once never lose either. Returning nil removes the override.
func (s *PoliciesStore) EditHostOverride(ctx context.Context, hostID string, edit func([]byte) ([]byte, error), check PolicyWriteCheck) error {
	err := policyWrite(ctx, s.db.DB(ctx), check, func(tx pgx.Tx, q *db.Queries) error {
		if _, err := tx.Exec(ctx, "SELECT 1 FROM hosts WHERE id = $1 FOR UPDATE", hostID); err != nil {
			return err
		}
		var cur []byte
		row, err := q.GetHostPolicyOverride(ctx, hostID)
		switch {
		case err == nil:
			cur = row.Settings
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		next, err := edit(cur)
		if err != nil {
			return err
		}
		if next == nil {
			_, err = q.DeleteHostPolicyOverride(ctx, hostID)
		} else {
			err = q.UpsertHostPolicyOverride(ctx, db.UpsertHostPolicyOverrideParams{HostID: hostID, Settings: next})
		}
		if err != nil {
			return err
		}
		return q.AcknowledgeClearedLegacyIntegrationsNote(ctx, hostID)
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23503" {
		return ErrPolicyHostNotFound
	}
	return err
}

// WinningPolicies maps each host to the policy that applies to it, or "" when only the default does.
func (s *PoliciesStore) WinningPolicies(ctx context.Context, hostIDs []string) (map[string]string, error) {
	out := make(map[string]string, len(hostIDs))
	if len(hostIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.DB(ctx).Queries.ListPolicyScheduleLayers(ctx, hostIDs)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.HostID] = r.PolicyID
	}
	return out, nil
}

// EditDefaultPolicy rewrites the default policy's settings in one policy write; edit gets the current document. A nil
// result changes nothing.
func (s *PoliciesStore) EditDefaultPolicy(ctx context.Context, edit func([]byte) ([]byte, error), check PolicyWriteCheck) error {
	return policyWrite(ctx, s.db.DB(ctx), check, func(tx pgx.Tx, q *db.Queries) error {
		if err := Policies.lock(ctx, tx); err != nil {
			return err
		}
		def, err := q.GetDefaultPolicy(ctx)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrPolicyNotFound
		}
		if err != nil {
			return err
		}
		cur, err := q.GetPolicyForUpdate(ctx, def.ID)
		if err != nil {
			return err
		}
		next, err := edit(cur.Settings)
		if err != nil || next == nil {
			return err
		}
		return Policies.guarded(ctx, tx, cur.ID, func() error {
			return q.UpdatePolicy(ctx, db.UpdatePolicyParams{ID: cur.ID, Name: cur.Name, Description: cur.Description, Priority: cur.Priority, Settings: next})
		})
	})
}
