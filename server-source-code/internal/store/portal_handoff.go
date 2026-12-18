package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/redis/go-redis/v9"
)

var (
	// ErrPortalSubjectTaken means another user already holds the portal subject.
	ErrPortalSubjectTaken = errors.New("portal subject is linked to another user")
	// ErrPortalNotLinked means the user has no portal subject to clear.
	ErrPortalNotLinked = errors.New("user has no portal subject")
)

const portalSubjectConstraint = "users_portal_subject_key"

const (
	portalStatePrefix = "portal:state:"
	portalJTIPrefix   = "portal:jti:"
)

// GetByPortalSubject returns the user bound to a portal subject.
func (s *UsersStore) GetByPortalSubject(ctx context.Context, subject string) (*models.User, error) {
	u, err := s.db.DB(ctx).Queries.GetUserByPortalSubject(ctx, &subject)
	if err != nil {
		return nil, err
	}
	out := dbUserToModel(u)
	return &out, nil
}

// LinkPortalIfUnlinked binds a portal subject to a user that has none, and reports whether it did.
func (s *UsersStore) LinkPortalIfUnlinked(ctx context.Context, userID, subject string) (bool, error) {
	n, err := s.db.DB(ctx).Queries.LinkUserPortalIfUnlinked(ctx, db.LinkUserPortalIfUnlinkedParams{ID: userID, PortalSubject: &subject})
	return n == 1, portalLinkError(err)
}

// LinkPortalWithoutCredential binds a portal subject only to an active, unbound user with no password and no 2FA, checked in the same statement.
func (s *UsersStore) LinkPortalWithoutCredential(ctx context.Context, userID, subject string) (bool, error) {
	n, err := s.db.DB(ctx).Queries.LinkUserPortalWithoutCredential(ctx, db.LinkUserPortalWithoutCredentialParams{ID: userID, PortalSubject: &subject})
	return n == 1, portalLinkError(err)
}

// CreateFirstPortalUser is CreateFirstAdmin for the owner's first sign-in through the portal hand-off, bound to the portal subject.
func (s *UsersStore) CreateFirstPortalUser(ctx context.Context, u *models.User, subject string, audit AuditEntry) error {
	return s.createFirst(ctx, u, audit, func(q *db.Queries) error {
		if err := q.CreateUser(ctx, userParams(u)); err != nil {
			return err
		}
		n, err := q.LinkUserPortalIfUnlinked(ctx, db.LinkUserPortalIfUnlinkedParams{ID: u.ID, PortalSubject: &subject})
		if err != nil {
			return portalLinkError(err)
		}
		if n != 1 {
			return errors.New("portal subject not written")
		}
		u.PortalSubject = &subject
		return nil
	})
}

// ClearPortalLinkRevoking removes a user's portal subject and applies a revocation, in one transaction.
func (s *UsersStore) ClearPortalLinkRevoking(ctx context.Context, userID string, a AccessRevocation) error {
	return s.revoking(ctx, userID, a, func(q *db.Queries) error {
		n, err := q.ClearUserPortalLink(ctx, userID)
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrPortalNotLinked
		}
		return nil
	})
}

func portalLinkError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == portalSubjectConstraint {
		return ErrPortalSubjectTaken
	}
	return err
}

// SetPortalSigninEnabled turns sign-in through the client portal on or off for this context.
func (s *SettingsStore) SetPortalSigninEnabled(ctx context.Context, settingsID string, enabled bool) error {
	n, err := s.db.DB(ctx).Queries.SetPortalSigninEnabled(ctx, db.SetPortalSigninEnabledParams{ID: settingsID, Enabled: enabled})
	if err == nil && n != 1 {
		return errors.New("settings row not found")
	}
	return err
}

// PortalHandoffStore keeps the hand-off's state values and consumed assertion ids in the context's Redis.
type PortalHandoffStore struct {
	rdb *hostctx.RedisResolver
}

// NewPortalHandoffStore creates the store.
func NewPortalHandoffStore(rdb *hostctx.RedisResolver) *PortalHandoffStore {
	return &PortalHandoffStore{rdb: rdb}
}

func portalKey(ctx context.Context, prefix, value string) string {
	sum := sha256.Sum256([]byte(value))
	return hostctx.TenantKey(ctx, prefix+hex.EncodeToString(sum[:]))
}

// CreateState records a state value this context issued.
func (s *PortalHandoffStore) CreateState(ctx context.Context, state string, ttl time.Duration) error {
	rdb := s.rdb.RDB(ctx)
	if rdb == nil || state == "" {
		return redis.Nil
	}
	return rdb.Set(ctx, portalKey(ctx, portalStatePrefix, state), "1", ttl).Err()
}

// ConsumeState deletes a state value and reports whether this call removed it.
func (s *PortalHandoffStore) ConsumeState(ctx context.Context, state string) (bool, error) {
	rdb := s.rdb.RDB(ctx)
	if rdb == nil || state == "" {
		return false, redis.Nil
	}
	n, err := rdb.Del(ctx, portalKey(ctx, portalStatePrefix, state)).Result()
	return n == 1, err
}

// ConsumeJTI marks an assertion id as used and reports whether this call was the first.
func (s *PortalHandoffStore) ConsumeJTI(ctx context.Context, jti string, ttl time.Duration) (bool, error) {
	rdb := s.rdb.RDB(ctx)
	if rdb == nil || jti == "" {
		return false, redis.Nil
	}
	return rdb.SetNX(ctx, portalKey(ctx, portalJTIPrefix, jti), "1", ttl).Result()
}
