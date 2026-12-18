package store

import (
	"context"
	"errors"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

// ErrPasswordAlreadySet means the account has a password, or an OIDC or Discord binding, or is inactive.
var ErrPasswordAlreadySet = errors.New("account cannot take a first password")

// SetFirstPasswordRevoking gives an active account with no password and no OIDC or Discord binding its first
// password, checked in the same statement, and applies the revocation and writes audit in the same transaction.
func (s *UsersStore) SetFirstPasswordRevoking(ctx context.Context, userID, hash string, a AccessRevocation, audit AuditEntry) error {
	return s.revoking(ctx, userID, a, func(q *db.Queries) error {
		n, err := q.SetFirstPassword(ctx, db.SetFirstPasswordParams{ID: userID, PasswordHash: &hash})
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrPasswordAlreadySet
		}
		return insertAuditLog(ctx, q, audit)
	})
}
