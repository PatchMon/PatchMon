package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

var (
	// ErrPasswordAlreadySet means the account has a password, or an OIDC or Discord binding, or is inactive.
	ErrPasswordAlreadySet = errors.New("account cannot take a first password")
	// ErrSessionEnded means the caller's session was revoked or has expired.
	ErrSessionEnded = errors.New("session ended")
	// ErrReauthRequired means the caller's session last signed in longer ago than FirstPasswordReauthWindow.
	ErrReauthRequired = errors.New("recent sign-in required")
)

// FirstPasswordReauthWindow is how recently the session must have signed in to set a first password.
const FirstPasswordReauthWindow = 15 * time.Minute

// SessionReauthState reports whether the session is live and signed in within FirstPasswordReauthWindow.
func (s *SessionsStore) SessionReauthState(ctx context.Context, sessionID, userID string) error {
	return sessionReauthState(ctx, s.db.DB(ctx).Queries, sessionID, userID)
}

func sessionReauthState(ctx context.Context, q *db.Queries, sessionID, userID string) error {
	fresh, err := q.GetSessionReauthState(ctx, db.GetSessionReauthStateParams{ID: sessionID, UserID: userID, MaxAgeSeconds: int32(FirstPasswordReauthWindow / time.Second)})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrSessionEnded
	}
	if err != nil {
		return err
	}
	if !fresh {
		return ErrReauthRequired
	}
	return nil
}

// SetFirstPasswordRevoking re-checks the session inside the transaction, so a session revoked during bcrypt cannot set it.
func (s *UsersStore) SetFirstPasswordRevoking(ctx context.Context, userID, sessionID, hash string, a AccessRevocation, audit AuditEntry) error {
	return s.revoking(ctx, userID, a, func(q *db.Queries) error {
		if err := sessionReauthState(ctx, q, sessionID, userID); err != nil {
			return err
		}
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
