package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/redis/go-redis/v9"
)

// ErrInvalidPendingLogin is returned when a TFA ticket is missing, expired, or
// has already been consumed.
var ErrInvalidPendingLogin = errors.New("invalid or expired login ticket")

const (
	pendingLoginPrefix = "auth:pending_tfa:"
	pendingLoginTTL    = 5 * time.Minute

	PendingLoginTTL     = pendingLoginTTL
	PendingLoginDiscord = "discord"
)

// PendingLoginStore holds short-lived, single-use tickets proving the first
// authentication factor has been satisfied.
type PendingLoginStore struct {
	rdb *hostctx.RedisResolver
}

// NewPendingLoginStore creates a new pending-login ticket store.
func NewPendingLoginStore(rdb *hostctx.RedisResolver) *PendingLoginStore {
	return &PendingLoginStore{rdb: rdb}
}

// The user is pinned at issue time so the second factor cannot be verified
// against a different account.
type pendingLoginData struct {
	UserID    string `json:"userId"`
	Check     string `json:"check"`
	Method    string `json:"method,omitempty"`
	CreatedAt int64  `json:"createdAt"`
}

// PendingLogin is a used ticket.
type PendingLogin struct {
	UserID string
	Method string // PendingLoginDiscord, or empty for a password or the client portal
	check  string
}

// StillHolds reports whether the user signs in the same way as when the ticket was issued.
func (p PendingLogin) StillHolds(u *models.User) bool {
	return p.check != "" && p.check == signInCheck(u)
}

func (s *PendingLoginStore) Create(ctx context.Context, user *models.User) (string, error) {
	return s.create(ctx, user, "")
}

func (s *PendingLoginStore) CreateDiscord(ctx context.Context, user *models.User) (string, error) {
	return s.create(ctx, user, PendingLoginDiscord)
}

func (s *PendingLoginStore) create(ctx context.Context, user *models.User, method string) (string, error) {
	rdb := s.rdb.RDB(ctx)
	if rdb == nil {
		return "", errors.New("pending login: redis not available")
	}

	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	ticket := hex.EncodeToString(b)

	raw, err := json.Marshal(pendingLoginData{
		UserID:    user.ID,
		Check:     signInCheck(user),
		Method:    method,
		CreatedAt: time.Now().UnixMilli(),
	})
	if err != nil {
		return "", err
	}

	key := hostctx.TenantKey(ctx, pendingLoginPrefix+ticket)
	if err := rdb.Set(ctx, key, raw, pendingLoginTTL).Err(); err != nil {
		return "", err
	}
	return ticket, nil
}

// GETDEL, so one ticket drives exactly one verification attempt whatever the
// outcome; a captured ticket cannot be replayed against TOTP codes.
func (s *PendingLoginStore) Consume(ctx context.Context, ticket string) (PendingLogin, error) {
	if ticket == "" {
		return PendingLogin{}, ErrInvalidPendingLogin
	}
	rdb := s.rdb.RDB(ctx)
	if rdb == nil {
		return PendingLogin{}, ErrInvalidPendingLogin
	}

	key := hostctx.TenantKey(ctx, pendingLoginPrefix+ticket)
	raw, err := rdb.GetDel(ctx, key).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return PendingLogin{}, ErrInvalidPendingLogin
		}
		return PendingLogin{}, err
	}

	var data pendingLoginData
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		return PendingLogin{}, ErrInvalidPendingLogin
	}
	if data.UserID == "" {
		return PendingLogin{}, ErrInvalidPendingLogin
	}
	return PendingLogin{UserID: data.UserID, Method: data.Method, check: data.Check}, nil
}
