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
