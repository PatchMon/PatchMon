package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

// ErrRoleInUse means users still hold the role being deleted.
var ErrRoleInUse = errors.New("role is assigned to users")

// RoleEditCheck is what a role edit or delete is authorised against, read under the admin lock.
// Caller is nil for a superadmin; Current is nil when the role has no row yet.
type RoleEditCheck struct {
	Caller  *models.RolePermission
	Current *models.RolePermission
}

// MaxRoles is how many roles there can be. A new one beyond it is refused with ErrTooManyRoles.
const MaxRoles = 200

var ErrTooManyRoles = errors.New("too many roles")

// UpsertRoleChecked creates or updates p after re-checking the caller and authorise under the admin lock,
// which user edits also take. authorise may set fields of p from the current row.
func (s *PermissionsStore) UpsertRoleChecked(ctx context.Context, caller CallerExpect, p *models.RolePermission, authorise func(RoleEditCheck) error) error {
	return s.roleTx(ctx, caller, p.Role, authorise, func(q *db.Queries, rc RoleEditCheck) error {
		if rc.Current == nil {
			if n, err := q.CountRoles(ctx); err != nil {
				return err
			} else if n >= MaxRoles {
				return ErrTooManyRoles
			}
		}
		_, err := q.UpsertRolePermissions(ctx, upsertRoleParams(p, rc.Current))
		return err
	})
}

// DeleteRoleChecked deletes role under the same lock and checks as UpsertRoleChecked, refusing with
// ErrRoleInUse while any user holds it.
func (s *PermissionsStore) DeleteRoleChecked(ctx context.Context, caller CallerExpect, role string, authorise func(RoleEditCheck) error) error {
	return s.roleTx(ctx, caller, role, authorise, func(q *db.Queries, _ RoleEditCheck) error {
		n, err := q.CountUsersByRole(ctx, role)
		if err != nil {
			return err
		}
		if n > 0 {
			return ErrRoleInUse
		}
		if err := q.DeleteRolePermissions(ctx, role); err != nil {
			if heldByClientUsers(err) {
				return ErrRoleInUse
			}
			return err
		}
		return nil
	})
}

// heldByClientUsers accepts both codes: PostgreSQL 18 reports ON DELETE RESTRICT as restrict_violation.
func heldByClientUsers(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && (pgErr.Code == "23503" || pgErr.Code == "23001") && pgErr.ConstraintName == "msp_client_users_role_fkey"
}

func (s *PermissionsStore) roleTx(ctx context.Context, caller CallerExpect, role string, authorise func(RoleEditCheck) error, write func(*db.Queries, RoleEditCheck) error) error {
	return adminTx(ctx, s.db, func(q *db.Queries) error {
		if err := q.SetAuditActor(ctx, caller.ID); err != nil {
			return err
		}
		if err := lockSignedIn(ctx, q, caller); err != nil {
			return err
		}
		var rc RoleEditCheck
		var err error
		if caller.Role != "superadmin" {
			if rc.Caller, err = rolePermissionsForShare(ctx, q, caller.Role); err != nil {
				return err
			}
			if rc.Caller == nil {
				return ErrCallerChanged
			}
		}
		if rc.Current, err = rolePermissionsForShare(ctx, q, role); err != nil {
			return err
		}
		if err := authorise(rc); err != nil {
			return err
		}
		return write(q, rc)
	})
}

// ClientUserCeiling is every permission a client user can ever hold, whatever their role grants to staff.
func ClientUserCeiling() *models.RolePermission {
	return &models.RolePermission{Role: models.RoleMSPClient, CanViewDashboard: true, CanViewHosts: true, CanViewPackages: true,
		CanManagePatching: true, CanRebootHosts: true, CanManageHosts: true}
}
