package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
)

var (
	// ErrDiscordLinked means the user already has a Discord sign-in, which must be unlinked first.
	ErrDiscordLinked = errors.New("user already has a Discord sign-in")
	// ErrDiscordTaken means another user has this Discord account.
	ErrDiscordTaken = errors.New("that Discord account belongs to another user")
)

// LinkDiscord links Discord for the user of a session that is still live, and never replaces a linked one.
func (s *UsersStore) LinkDiscord(ctx context.Context, userID, sessionID, discordID, username string, avatar *string, audit AuditEntry) error {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := d.Queries.WithTx(tx)
	if err := q.LockUserForRevocation(ctx, userID); err != nil {
		return err
	}
	_, err = q.LockAccountLinkSession(ctx, db.LockAccountLinkSessionParams{SessionID: sessionID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrSessionEnded
	}
	if err != nil {
		return err
	}
	n, err := q.LinkUserDiscordIfUnlinked(ctx, db.LinkUserDiscordIfUnlinkedParams{
		ID: userID, DiscordID: &discordID, DiscordUsername: &username, DiscordAvatar: avatar, DiscordLinkedAt: pgtime.From(time.Now()),
	})
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return ErrDiscordTaken
	}
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrDiscordLinked
	}
	if err := insertAuditLog(ctx, q, audit); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
