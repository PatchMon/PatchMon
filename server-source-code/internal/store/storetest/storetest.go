// Package storetest signs users in for tests that need a session or a trusted device.
package storetest

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func Session(ctx context.Context, db database.DBProvider, userID string) (*models.UserSession, error) {
	return SessionWithToken(ctx, db, userID, uuid.NewString())
}

func SessionWithToken(ctx context.Context, db database.DBProvider, userID, refreshToken string) (*models.UserSession, error) {
	u, err := store.NewUsersStore(db).GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	out, err := store.NewSessionsStore(db).SignIn(ctx, u, store.NewSession{RefreshToken: refreshToken, IP: "127.0.0.1", UserAgent: "test", ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		return nil, err
	}
	return out.Session, nil
}

func TrustedDevice(ctx context.Context, db database.DBProvider, userID, tokenHash string) (id string, err error) {
	id = uuid.NewString()
	_, err = db.DB(ctx).Exec(ctx, `INSERT INTO user_trusted_devices (id, user_id, token_hash, expires_at) VALUES ($1, $2, $3, $4)`, id, userID, tokenHash, time.Now().Add(time.Hour).UTC())
	return id, err
}
