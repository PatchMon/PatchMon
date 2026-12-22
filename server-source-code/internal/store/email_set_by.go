package store

import (
	"context"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

// Who set a user's email. Nil on an account from before this was recorded.
const (
	EmailSetByAdmin       = "admin"
	EmailSetBySSOVerified = "sso_verified"
	EmailSetByPortal      = "portal"
	EmailSetBySelf        = "self"
)

func emailEditor(editorID, userID string) string {
	if editorID == userID {
		return EmailSetBySelf
	}
	return EmailSetByAdmin
}

// ConfirmEmail records an administrator's word for the email of an account that does not say who set it. It only helps that person join
// for support tickets, and must never be read as proof of who somebody is.
func (s *UsersStore) ConfirmEmail(ctx context.Context, userID, email string, by AdminAct, audit AuditEntry) error {
	return s.inAdminTx(ctx, func(q *db.Queries) error {
		if by.Caller.ID == userID {
			return ErrCallerChanged
		}
		if err := by.lock(ctx, q, userID); err != nil {
			return err
		}
		n, err := q.ConfirmUserEmail(ctx, db.ConfirmUserEmailParams{ID: userID, Email: email})
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrUserChanged
		}
		return insertAuditLog(ctx, q, audit)
	})
}
