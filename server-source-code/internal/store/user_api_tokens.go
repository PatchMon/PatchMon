package store

import (
	"context"
	"errors"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
)

// MaxUserApiTokens caps how many tokens one user may hold.
const MaxUserApiTokens = 25

// ErrTooManyApiTokens is returned by Create when the user is at MaxUserApiTokens.
var ErrTooManyApiTokens = errors.New("too many API tokens")

// UserApiTokenStore manages long-lived user API tokens for automation.
type UserApiTokenStore struct {
	db database.DBProvider
}

// NewUserApiTokenStore creates a user API token store.
func NewUserApiTokenStore(db database.DBProvider) *UserApiTokenStore {
	return &UserApiTokenStore{db: db}
}

// List returns the user's tokens, newest first.
func (s *UserApiTokenStore) List(ctx context.Context, userID string) ([]UserApiTokenListItem, error) {
	rows, err := s.db.DB(ctx).Queries.ListUserApiTokens(ctx, userID)
	if err != nil {
		return nil, err
	}
	items := make([]UserApiTokenListItem, len(rows))
	for i, r := range rows {
		items[i] = userApiTokenListItem(r)
	}
	return items, nil
}

// GetByHash returns the token with its owner's current role and account state.
// It returns pgx.ErrNoRows when no token matches.
func (s *UserApiTokenStore) GetByHash(ctx context.Context, tokenHash string) (db.GetUserApiTokenByHashRow, error) {
	return s.db.DB(ctx).Queries.GetUserApiTokenByHash(ctx, tokenHash)
}

// Create inserts a token. The user row is locked so concurrent requests cannot
// exceed the cap, and so a token cannot slip in after the account is deactivated.
func (s *UserApiTokenStore) Create(ctx context.Context, arg db.CreateUserApiTokenParams) (UserApiTokenListItem, error) {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return UserApiTokenListItem{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	q := d.Queries.WithTx(tx)
	if _, err := q.LockUserForApiTokens(ctx, arg.UserID); err != nil {
		return UserApiTokenListItem{}, err
	}
	n, err := q.CountUserApiTokens(ctx, arg.UserID)
	if err != nil {
		return UserApiTokenListItem{}, err
	}
	if n >= MaxUserApiTokens {
		return UserApiTokenListItem{}, ErrTooManyApiTokens
	}
	row, err := q.CreateUserApiToken(ctx, arg)
	if err != nil {
		return UserApiTokenListItem{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return UserApiTokenListItem{}, err
	}
	return userApiTokenListItem(db.ListUserApiTokensRow(row)), nil
}

// Delete removes one of the user's own tokens, reporting whether it existed.
func (s *UserApiTokenStore) Delete(ctx context.Context, id, userID string) (bool, error) {
	n, err := s.db.DB(ctx).Queries.DeleteUserApiToken(ctx, db.DeleteUserApiTokenParams{ID: id, UserID: userID})
	return n > 0, err
}

// RevokeAllForUser removes every token the user holds.
func (s *UserApiTokenStore) RevokeAllForUser(ctx context.Context, userID string) error {
	return s.db.DB(ctx).Queries.DeleteAllUserApiTokens(ctx, userID)
}

// UpdateLastUsed stamps the token as used now.
func (s *UserApiTokenStore) UpdateLastUsed(ctx context.Context, id string) error {
	return s.db.DB(ctx).Queries.UpdateUserApiTokenLastUsed(ctx, id)
}

// UserApiTokenListItem is the safe JSON response for listing tokens (never exposes hash).
type UserApiTokenListItem struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Scopes     []string   `json:"scopes"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

func userApiTokenListItem(r db.ListUserApiTokensRow) UserApiTokenListItem {
	return UserApiTokenListItem{
		ID:         r.ID,
		Name:       r.Name,
		Scopes:     r.Scopes,
		CreatedAt:  r.CreatedAt.Time.UTC(),
		ExpiresAt:  pgtime.PtrTz(r.ExpiresAt),
		LastUsedAt: pgtime.PtrTz(r.LastUsedAt),
	}
}
