package store

import (
	"context"
	"errors"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

// ErrUncheckedChange means code tried to change a user without the check that has to come first.
var ErrUncheckedChange = errors.New("user change without its check")

// AdminTx is a transaction that holds the admin-set lock, for modules that act with an administrator's rights.
// The caller, and the user being changed, are fixed when it starts.
type AdminTx struct {
	Q *db.Queries

	s        *UsersStore
	caller   CallerExpect
	userID   string
	userRole string
	granted  string
}

// withRule adds rule to the check under the lock, so that no module can leave it out.
func (c CallerExpect) withRule(rule func(RoleCheck) bool) CallerExpect {
	own := c.StillAuthorised
	c.StillAuthorised = func(rc RoleCheck) bool { return rule(rc) && (own == nil || own(rc)) }
	return c
}

func (s *UsersStore) AdminTx(ctx context.Context, caller CallerExpect, change func(*AdminTx) error) error {
	return s.inAdminTx(ctx, func(q *db.Queries) error { return change(&AdminTx{Q: q, s: s, caller: caller}) })
}

// ChangeRevoking runs change on the locked user, whom the administrator in a.By must cover, and applies a in the same transaction.
func (s *UsersStore) ChangeRevoking(ctx context.Context, userID string, a AccessRevocation, change func(*AdminTx) error) error {
	if a.By == nil {
		return ErrUncheckedChange
	}
	by := *a.By
	by.Caller = by.Caller.withRule(CallerCovers)
	a.By = &by
	return s.revokingTx(ctx, userID, a, true, func(q *db.Queries) error {
		return change(&AdminTx{Q: q, s: s, caller: by.Caller, userID: userID, userRole: by.Expect.Role})
	})
}

// CheckCaller repeats the caller's own check, which must be set.
func (t *AdminTx) CheckCaller(ctx context.Context) error {
	if t.caller.StillAuthorised == nil {
		return ErrUncheckedChange
	}
	return lockCaller(ctx, t.Q, t.caller, t.userRole, "")
}

// CheckGrant checks that the caller may give role, which must still exist, and lets SetRole and CreateUser give it.
func (t *AdminTx) CheckGrant(ctx context.Context, role string) error {
	t.granted = ""
	rule := CallerGrants
	if t.userID != "" {
		rule = CallerCovers
	}
	if err := lockGrant(ctx, t.Q, t.caller.withRule(rule), t.userRole, role); err != nil {
		return err
	}
	t.granted = role
	return nil
}

// mayGive allows the checked role, or models.RoleMSPClient, whose holder has the checked role only within their client.
func (t *AdminTx) mayGive(role string) bool {
	return t.granted != "" && (role == t.granted || role == models.RoleMSPClient)
}

func (t *AdminTx) CreateUser(ctx context.Context, u *models.User) error {
	if t.userID != "" || !t.mayGive(u.Role) {
		return ErrUncheckedChange
	}
	err := t.Q.CreateUser(ctx, userParams(u, EmailSetByAdmin))
	if IsUserIdentityConflict(err) {
		return ErrUsernameOrEmailTaken
	}
	return err
}

// SetRole changes the user of ChangeRevoking, ends their sessions and trusted devices, and keeps the last administrator.
func (t *AdminTx) SetRole(ctx context.Context, role string) error {
	if t.userID == "" || !t.mayGive(role) {
		return ErrUncheckedChange
	}
	if err := t.Q.SetAuditActor(ctx, t.caller.ID); err != nil {
		return err
	}
	before, err := t.Q.GetUserByID(ctx, t.userID)
	if err != nil {
		return err
	}
	after, err := t.Q.UpdateUserAdminFields(ctx, db.UpdateUserAdminFieldsParams{ID: t.userID, Role: &role})
	if err != nil {
		return err
	}
	if err := t.Q.RevokeAllSessionsForUser(ctx, t.userID); err != nil {
		return err
	}
	if err := t.Q.RevokeAllTrustedDevicesForUser(ctx, t.userID); err != nil {
		return err
	}
	return t.s.adminsRemain(ctx, t.Q, before, after)
}

// EndClientReboots cancels the reboots that the client user of ChangeRevoking asked for and that are not sent yet.
func (t *AdminTx) EndClientReboots(ctx context.Context) error {
	if t.userID == "" {
		return ErrUncheckedChange
	}
	return endClientReboots(ctx, t.Q, t.userID)
}

func endClientReboots(ctx context.Context, q *db.Queries, userID string) error {
	return q.CancelQueuedRebootsAskedForBy(ctx, db.CancelQueuedRebootsAskedForByParams{UserID: userID, Reason: "The client user who asked for this no longer has access to the host"})
}

func (t *AdminTx) Audit(ctx context.Context, e AuditEntry) error {
	return insertAuditLog(ctx, t.Q, e)
}
