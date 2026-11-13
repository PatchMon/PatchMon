package store

import (
	"context"
	"errors"
	"fmt"
	"slices"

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

// CreatePolicy adds a non-default policy. Without a priority it goes after every other policy.
func (s *PoliciesStore) CreatePolicy(ctx context.Context, in PolicyInput) (*db.Policy, error) {
	if in.IsDefault != nil && *in.IsDefault {
		return nil, &DefaultPolicyError{Reason: "There is already a default policy, and there can only be one"}
	}
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := d.Queries.WithTx(tx)
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('policies_priority'))"); err != nil {
		return nil, err
	}
	priority := int32(0)
	if in.Priority != nil {
		priority = *in.Priority
	} else if priority, err = q.NextPolicyPriority(ctx); err != nil {
		return nil, err
	}
	id := uuid.NewString()
	if err := q.InsertPolicy(ctx, db.InsertPolicyParams{ID: id, Name: in.Name, Description: in.Description, Priority: priority, Settings: in.Settings}); err != nil {
		return nil, err
	}
	row, err := q.GetPolicy(ctx, id)
	if err != nil {
		return nil, err
	}
	return &row, tx.Commit(ctx)
}

// UpdatePolicy replaces a policy's name, description, priority and settings. The default policy keeps
// its priority and its default flag.
func (s *PoliciesStore) UpdatePolicy(ctx context.Context, id string, in PolicyInput) (*db.Policy, error) {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := d.Queries.WithTx(tx)
	cur, err := q.GetPolicyForUpdate(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrPolicyNotFound
	}
	if err != nil {
		return nil, err
	}
	if in.IsDefault != nil && *in.IsDefault != cur.IsDefault {
		if cur.IsDefault {
			return nil, &DefaultPolicyError{Reason: "The default policy cannot stop being the default"}
		}
		return nil, &DefaultPolicyError{Reason: "There is already a default policy, and there can only be one"}
	}
	priority := cur.Priority
	if in.Priority != nil {
		if cur.IsDefault && *in.Priority != cur.Priority {
			return nil, &DefaultPolicyError{Reason: "The default policy always comes last, so its priority cannot change"}
		}
		priority = *in.Priority
	}
	if err := q.UpdatePolicy(ctx, db.UpdatePolicyParams{ID: id, Name: in.Name, Description: in.Description, Priority: priority, Settings: in.Settings}); err != nil {
		return nil, err
	}
	row, err := q.GetPolicy(ctx, id)
	if err != nil {
		return nil, err
	}
	return &row, tx.Commit(ctx)
}

// DeletePolicy removes a non-default policy and its assignments.
func (s *PoliciesStore) DeletePolicy(ctx context.Context, id string) error {
	q := s.db.DB(ctx).Queries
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
}

// ReorderPolicies sets priorities 10, 20, 30 ... in the order given, in one transaction.
// ids must name every non-default policy exactly once.
func (s *PoliciesStore) ReorderPolicies(ctx context.Context, ids []string) error {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := d.Queries.WithTx(tx)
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
	return tx.Commit(ctx)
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
func (s *PoliciesStore) AddAssignment(ctx context.Context, policyID, targetType, targetID string) (string, bool, error) {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := d.Queries.WithTx(tx)
	p, err := q.GetPolicy(ctx, policyID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, ErrPolicyNotFound
	}
	if err != nil {
		return "", false, err
	}
	if p.IsDefault {
		return "", false, &DefaultPolicyError{Reason: "The default policy applies to every host that no other policy covers, so it is not assigned"}
	}
	var exists bool
	switch targetType {
	case "host":
		exists, err = q.LockHostForPolicy(ctx, targetID)
	case "group":
		exists, err = q.LockHostGroupForPolicy(ctx, targetID)
	default:
		return "", false, fmt.Errorf("unknown target type %q", targetType)
	}
	if err != nil {
		return "", false, err
	}
	if !exists {
		return "", false, ErrPolicyTargetNotFound
	}
	row, err := q.InsertPolicyAssignment(ctx, db.InsertPolicyAssignmentParams{PolicyID: policyID, TargetType: targetType, TargetID: targetID})
	if err != nil {
		return "", false, err
	}
	return row.ID, row.Created, tx.Commit(ctx)
}

// GetAssignment returns one assignment of a policy, or nil.
func (s *PoliciesStore) GetAssignment(ctx context.Context, policyID, id string) (*db.PolicyAssignment, error) {
	row, err := s.db.DB(ctx).Queries.GetPolicyAssignment(ctx, db.GetPolicyAssignmentParams{ID: id, PolicyID: policyID})
	return nilIfNoRows(&row, err)
}

// RemoveAssignment deletes one assignment of a policy.
func (s *PoliciesStore) RemoveAssignment(ctx context.Context, policyID, id string) error {
	n, err := s.db.DB(ctx).Queries.DeletePolicyAssignment(ctx, db.DeletePolicyAssignmentParams{ID: id, PolicyID: policyID})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrPolicyNotFound
	}
	return nil
}

// SetHostOverride stores a host's override document, replacing any earlier one.
func (s *PoliciesStore) SetHostOverride(ctx context.Context, hostID string, settings []byte) error {
	err := s.db.DB(ctx).Queries.UpsertHostPolicyOverride(ctx, db.UpsertHostPolicyOverrideParams{HostID: hostID, Settings: settings})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23503" {
		return ErrPolicyHostNotFound
	}
	return err
}

// DeleteHostOverride removes a host's override; it reports whether there was one.
func (s *PoliciesStore) DeleteHostOverride(ctx context.Context, hostID string) (bool, error) {
	n, err := s.db.DB(ctx).Queries.DeleteHostPolicyOverride(ctx, hostID)
	return n > 0, err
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
