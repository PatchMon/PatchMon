package store

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

func seedSession(ctx context.Context, d *database.DB, userID string) (*models.UserSession, error) {
	u, err := NewUsersStore(d).GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	out, err := NewSessionsStore(d).SignIn(ctx, u, NewSession{RefreshToken: uuid.NewString(), IP: "127.0.0.1", UserAgent: "test", ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		return nil, err
	}
	return out.Session, nil
}

func signedIn(ctx context.Context, s *UsersStore, u *models.User) CallerExpect {
	id := uuid.NewString()
	if _, err := s.db.DB(ctx).Exec(ctx, `INSERT INTO user_sessions (id, user_id, refresh_token, expires_at) SELECT $1::text, id, $1::text, $3::timestamp FROM users WHERE id = $2 FOR KEY SHARE`, id, u.ID, time.Now().Add(time.Hour).UTC()); err != nil {
		panic(err)
	}
	return CallerExpect{ID: u.ID, SessionID: id, Role: u.Role}
}
