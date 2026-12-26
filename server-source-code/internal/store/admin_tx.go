package store

import (
	"context"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

// AdminTx is a transaction that holds the admin-set lock, for modules that change users or act with an administrator's rights.
type AdminTx struct {
	Q *db.Queries
	s *UsersStore
}

func (s *UsersStore) AdminTx(ctx context.Context, change func(*AdminTx) error) error {
	return s.inAdminTx(ctx, func(q *db.Queries) error { return change(&AdminTx{Q: q, s: s}) })
}

// ChangeRevoking runs change on the locked user and applies a in the same transaction.
func (s *UsersStore) ChangeRevoking(ctx context.Context, userID string, a AccessRevocation, change func(*AdminTx) error) error {
	return s.revokingTx(ctx, userID, a, true, func(q *db.Queries) error { return change(&AdminTx{Q: q, s: s}) })
}

func (t *AdminTx) CheckCaller(ctx context.Context, caller CallerExpect) error {
	return lockCaller(ctx, t.Q, caller, "", "")
}

// CheckGrant is CheckCaller for giving newRole, which must still exist, to a user who holds targetRole.
func (t *AdminTx) CheckGrant(ctx context.Context, caller CallerExpect, targetRole, newRole string) error {
	return lockGrant(ctx, t.Q, caller, targetRole, newRole)
}

// CreateUser takes any role, models.RoleMSPClient included.
func (t *AdminTx) CreateUser(ctx context.Context, u *models.User) error {
	err := t.Q.CreateUser(ctx, userParams(u, EmailSetByAdmin))
	if IsUserIdentityConflict(err) {
		return ErrUsernameOrEmailTaken
	}
	return err
}

// SetRole takes any role, models.RoleMSPClient included, and refuses to take away the last administrator.
func (t *AdminTx) SetRole(ctx context.Context, userID, actorID, role string) error {
	if err := t.Q.SetAuditActor(ctx, actorID); err != nil {
		return err
	}
	before, err := t.Q.GetUserByID(ctx, userID)
	if err != nil {
		return err
	}
	after, err := t.Q.UpdateUserAdminFields(ctx, db.UpdateUserAdminFieldsParams{ID: userID, Role: &role})
	if err != nil {
		return err
	}
	return t.s.adminsRemain(ctx, t.Q, before, after)
}

func (t *AdminTx) Audit(ctx context.Context, e AuditEntry) error {
	return insertAuditLog(ctx, t.Q, e)
}
