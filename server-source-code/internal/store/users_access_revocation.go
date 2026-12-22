package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

// AccessRevocation lists what a security change revokes in its own transaction.
// MCP grants and calendar feeds are always revoked; MCP carries the actor, reason and IP for both audits.
type AccessRevocation struct {
	Sessions       bool
	KeepSessionID  string
	TrustedDevices bool
	AccountLink    bool
	MCP            MCPAuditEntry
	// By is set when an administrator does this to another user.
	By *AdminAct
}

func (s *UsersStore) revoking(ctx context.Context, userID string, a AccessRevocation, change func(*db.Queries) error) error {
	return s.revokingTx(ctx, userID, a, false, change)
}

// revokingTx with adminLock takes the admin-set lock first, in the same order as the admin guards.
func (s *UsersStore) revokingTx(ctx context.Context, userID string, a AccessRevocation, adminLock bool, change func(*db.Queries) error) error {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := d.Queries.WithTx(tx)
	if adminLock || a.By != nil {
		if err := q.LockAdminSet(ctx); err != nil {
			return err
		}
	}
	if err := q.LockCalendarFeedsForUser(ctx, userID); err != nil {
		return err
	}
	if a.By != nil {
		if err := a.By.lock(ctx, q, userID); err != nil {
			return err
		}
	}
	if err := q.LockUserForRevocation(ctx, userID); err != nil {
		return err
	}
	if change != nil {
		if err := change(q); err != nil {
			return err
		}
	}
	if a.TrustedDevices {
		if err := q.RevokeAllTrustedDevicesForUser(ctx, userID); err != nil {
			return err
		}
	}
	if a.Sessions {
		if a.KeepSessionID != "" {
			err = q.RevokeAllSessionsForUserExcept(ctx, db.RevokeAllSessionsForUserExceptParams{UserID: userID, ID: a.KeepSessionID})
		} else {
			err = q.RevokeAllSessionsForUser(ctx, userID)
		}
		if err != nil {
			return err
		}
	}
	if a.AccountLink {
		if err := q.DeleteAccountLinkUser(ctx, userID); err != nil {
			return err
		}
	}
	a.MCP.UserID = userID
	if _, err := revokeUserMCPGrantsTx(ctx, q, a.MCP); err != nil {
		return err
	}
	if _, err := q.RevokeCalendarFeedsForUser(ctx, db.RevokeCalendarFeedsForUserParams{UserID: userID, ActorID: a.MCP.ActorID, IpAddress: a.MCP.IP, Op: a.MCP.Detail}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RevokeAccess applies a revocation on its own.
func (s *UsersStore) RevokeAccess(ctx context.Context, userID string, a AccessRevocation) error {
	return s.revoking(ctx, userID, a, nil)
}

// UpdatePasswordRevoking is UpdatePassword plus a revocation in one transaction.
func (s *UsersStore) UpdatePasswordRevoking(ctx context.Context, userID, hash string, a AccessRevocation) error {
	return s.revoking(ctx, userID, a, func(q *db.Queries) error {
		return q.UpdatePassword(ctx, db.UpdatePasswordParams{PasswordHash: &hash, ID: userID})
	})
}

// ErrPasswordChanged means the password is no longer the one that was checked.
var ErrPasswordChanged = errors.New("password changed since it was checked")

// ChangeOwnPasswordRevoking replaces the password that was checked, for a user whose session is still live.
func (s *UsersStore) ChangeOwnPasswordRevoking(ctx context.Context, userID, sessionID, checkedHash, hash string, a AccessRevocation) error {
	return s.revoking(ctx, userID, a, func(q *db.Queries) error {
		_, err := q.LockAccountLinkSession(ctx, db.LockAccountLinkSessionParams{SessionID: sessionID, UserID: userID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrSessionEnded
		}
		if err != nil {
			return err
		}
		now, err := q.GetUserByID(ctx, userID)
		if err != nil {
			return err
		}
		if strOrEmpty(now.PasswordHash) != checkedHash {
			return ErrPasswordChanged
		}
		return q.UpdatePassword(ctx, db.UpdatePasswordParams{PasswordHash: &hash, ID: userID})
	})
}

// UpdateTfaEnabledRevoking is UpdateTfaEnabled plus a revocation in one transaction.
func (s *UsersStore) UpdateTfaEnabledRevoking(ctx context.Context, userID string, backupCodesJSON *string, a AccessRevocation) error {
	return s.revoking(ctx, userID, a, func(q *db.Queries) error {
		return q.UpdateTfaEnabled(ctx, db.UpdateTfaEnabledParams{ID: userID, TfaEnabled: true, TfaBackupCodes: backupCodesJSON})
	})
}

// UpdateTfaBackupCodesRevoking is UpdateTfaBackupCodes plus a revocation in one transaction.
func (s *UsersStore) UpdateTfaBackupCodesRevoking(ctx context.Context, userID string, backupCodesJSON *string, a AccessRevocation) error {
	return s.revoking(ctx, userID, a, func(q *db.Queries) error {
		return q.UpdateTfaBackupCodes(ctx, db.UpdateTfaBackupCodesParams{ID: userID, TfaBackupCodes: backupCodesJSON})
	})
}

// DisableTfaRevoking is DisableTfa plus a revocation in one transaction.
func (s *UsersStore) DisableTfaRevoking(ctx context.Context, userID string, a AccessRevocation) error {
	return s.revoking(ctx, userID, a, func(q *db.Queries) error {
		return q.DisableTfa(ctx, userID)
	})
}

// OidcRelinkAllowance is how long, after an admin unlink, the next verified SSO sign-in with the account's email links without the owner's confirmation.
const OidcRelinkAllowance = 24 * time.Hour

// ClearOidcLinkRevoking removes a user's OIDC subject binding, grants the one-time relink allowance and applies a revocation, in one transaction.
func (s *UsersStore) ClearOidcLinkRevoking(ctx context.Context, userID string, a AccessRevocation) (time.Time, error) {
	var until time.Time
	err := s.revokingTx(ctx, userID, a, true, func(q *db.Queries) error {
		b, err := q.GetUserByID(ctx, userID)
		if err != nil {
			return err
		}
		ts, err := q.ClearUserOidcLinkAllowRelink(ctx, db.ClearUserOidcLinkAllowRelinkParams{ID: userID, AllowSeconds: int32(OidcRelinkAllowance / time.Second)})
		if err != nil {
			return err
		}
		until = ts.Time
		if b.IsActive && b.Role == "superadmin" {
			return superadminCanSignIn(ctx, q, s.signInPolicy, wayInChange{})
		}
		return nil
	})
	return until, err
}
