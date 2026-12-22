package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/redis/go-redis/v9"
)

var (
	// ErrPortalSubjectTaken means another user already holds the portal subject.
	ErrPortalSubjectTaken = errors.New("portal subject is linked to another user")
	// ErrPortalNotLinked means the user has no portal subject and no relink window to reset.
	ErrPortalNotLinked = errors.New("user has no portal subject")
)

// PortalRelinkAllowance is how long, after an unlink, the account can be bound again by email.
const PortalRelinkAllowance = 24 * time.Hour

const portalSubjectConstraint = "users_portal_subject_key"

const (
	portalStatePrefix = "portal:state:"
	portalJTIPrefix   = "portal:jti:"

	accountLinkStatePrefix = "acctlink:cloud:"
)

var errPortalNoRedis = errors.New("portal hand-off: redis not available")

func (s *UsersStore) GetByPortalSubject(ctx context.Context, subject string) (*models.User, error) {
	u, err := s.db.DB(ctx).Queries.GetUserByPortalSubject(ctx, &subject)
	if err != nil {
		return nil, err
	}
	out := dbUserToModel(u)
	return &out, nil
}

// LinkPortalIfUnlinked writes audit in the same transaction when it binds.
func (s *UsersStore) LinkPortalIfUnlinked(ctx context.Context, userID, subject string, audit *AuditEntry) (bool, error) {
	return s.portalLinkTx(ctx, audit, func(q *db.Queries) (int64, error) {
		return q.LinkUserPortalIfUnlinked(ctx, db.LinkUserPortalIfUnlinkedParams{ID: userID, PortalSubject: &subject})
	})
}

// LinkPortalWithoutCredential is LinkPortalIfUnlinked for an active user that also has no password and no 2FA.
func (s *UsersStore) LinkPortalWithoutCredential(ctx context.Context, userID, subject string, audit *AuditEntry) (bool, error) {
	return s.portalLinkTx(ctx, audit, func(q *db.Queries) (int64, error) {
		return q.LinkUserPortalWithoutCredential(ctx, db.LinkUserPortalWithoutCredentialParams{ID: userID, PortalSubject: &subject})
	})
}

func (s *UsersStore) portalLinkTx(ctx context.Context, audit *AuditEntry, link func(*db.Queries) (int64, error)) (bool, error) {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := d.Queries.WithTx(tx)
	n, err := link(q)
	if err != nil {
		return false, portalLinkError(err)
	}
	if n != 1 {
		return false, nil
	}
	if audit != nil {
		if err := insertAuditLog(ctx, q, *audit); err != nil {
			return false, err
		}
	}
	return true, tx.Commit(ctx)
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

func (s *UsersStore) ClearPortalLinkRevoking(ctx context.Context, userID string, a AccessRevocation) (time.Time, error) {
	var until time.Time
	err := s.revokingTx(ctx, userID, a, true, func(q *db.Queries) error {
		b, err := q.GetUserByID(ctx, userID)
		if err != nil {
			return err
		}
		ts, err := q.ClearUserPortalLinkAllowRelink(ctx, db.ClearUserPortalLinkAllowRelinkParams{ID: userID, AllowSeconds: int32(PortalRelinkAllowance / time.Second)})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrPortalNotLinked
		}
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

func (s *SettingsStore) UpdateOidcKeepingWayIn(ctx context.Context, settings *models.Settings) error {
	return adminTx(ctx, s.db, func(q *db.Queries) error {
		if err := q.UpdateOidcSettings(ctx, settingsToOidcParams(settings)); err != nil {
			return err
		}
		return superadminCanSignIn(ctx, q, s.signInPolicy, wayInChange{})
	})
}

// ReopenPortalRelink restarts an unlinked user's relink window; it matches nothing once the user is bound again.
func (s *UsersStore) ReopenPortalRelink(ctx context.Context, userID string, by AdminAct) (time.Time, error) {
	var until time.Time
	err := s.inAdminTx(ctx, func(q *db.Queries) error {
		if err := by.lock(ctx, q, userID); err != nil {
			return err
		}
		ts, err := q.ReopenUserPortalRelink(ctx, db.ReopenUserPortalRelinkParams{ID: userID, AllowSeconds: int32(PortalRelinkAllowance / time.Second)})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrPortalNotLinked
		}
		until = ts.Time
		return err
	})
	return until, err
}

func portalLinkError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == portalSubjectConstraint {
		return ErrPortalSubjectTaken
	}
	return err
}

// SetPortalSigninEnabled runs under the admin-set lock so the superadmin count and the switch cannot race.
func (s *SettingsStore) SetPortalSigninEnabled(ctx context.Context, settingsID string, enabled bool, audit AuditEntry) error {
	return adminTx(ctx, s.db, func(q *db.Queries) error {
		n, err := q.SetPortalSigninEnabled(ctx, db.SetPortalSigninEnabledParams{ID: settingsID, Enabled: enabled})
		if err != nil {
			return err
		}
		if n != 1 {
			return errors.New("settings row not found")
		}
		if !enabled {
			if err := superadminCanSignIn(ctx, q, s.signInPolicy, wayInChange{}); err != nil {
				return err
			}
		}
		return insertAuditLog(ctx, q, audit)
	})
}

// PortalHandoffStore keeps the hand-off's state values and consumed assertion ids in the context's Redis.
type PortalHandoffStore struct {
	rdb *hostctx.RedisResolver
}

func NewPortalHandoffStore(rdb *hostctx.RedisResolver) *PortalHandoffStore {
	return &PortalHandoffStore{rdb: rdb}
}

func portalKey(ctx context.Context, prefix, value string) string {
	sum := sha256.Sum256([]byte(value))
	return hostctx.TenantKey(ctx, prefix+hex.EncodeToString(sum[:]))
}

func (s *PortalHandoffStore) CreateState(ctx context.Context, state string, ttl time.Duration) error {
	rdb := s.rdb.RDB(ctx)
	if rdb == nil {
		return errPortalNoRedis
	}
	if state == "" {
		return errors.New("portal hand-off: empty state")
	}
	return rdb.Set(ctx, portalKey(ctx, portalStatePrefix, state), "1", ttl).Err()
}

// ConsumeState deletes a state value and reports whether this call removed it.
func (s *PortalHandoffStore) ConsumeState(ctx context.Context, state string) (bool, error) {
	rdb := s.rdb.RDB(ctx)
	if rdb == nil {
		return false, errPortalNoRedis
	}
	if state == "" {
		return false, nil
	}
	n, err := rdb.Del(ctx, portalKey(ctx, portalStatePrefix, state)).Result()
	return n == 1, err
}

// ConsumeJTI marks an assertion id as used and reports whether this call was the first.
func (s *PortalHandoffStore) ConsumeJTI(ctx context.Context, jti string, ttl time.Duration) (bool, error) {
	rdb := s.rdb.RDB(ctx)
	if rdb == nil {
		return false, errPortalNoRedis
	}
	if jti == "" {
		return false, errors.New("portal hand-off: empty jti")
	}
	return rdb.SetNX(ctx, portalKey(ctx, portalJTIPrefix, jti), "1", ttl).Result()
}

// AccountLinkState is an account link in progress, tied to the user and session that started it.
type AccountLinkState struct {
	UserID       string `json:"user_id"`
	SessionID    string `json:"session_id"`
	ReturnPath   string `json:"return_path"`
	ConfirmEmail string `json:"confirm_email,omitempty"`
}

// CreateAccountLinkState stores v under a state value of its own kind: a sign-in never accepts it, and the reverse.
func (s *PortalHandoffStore) CreateAccountLinkState(ctx context.Context, state string, v AccountLinkState, ttl time.Duration) error {
	rdb := s.rdb.RDB(ctx)
	if rdb == nil {
		return errPortalNoRedis
	}
	if state == "" {
		return errors.New("account link: empty state")
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return rdb.Set(ctx, portalKey(ctx, accountLinkStatePrefix, state), b, ttl).Err()
}

// ConsumeAccountLinkState takes a state value, which works once, or returns nil when it is unknown.
func (s *PortalHandoffStore) ConsumeAccountLinkState(ctx context.Context, state string) (*AccountLinkState, error) {
	rdb := s.rdb.RDB(ctx)
	if rdb == nil {
		return nil, errPortalNoRedis
	}
	b, err := rdb.GetDel(ctx, portalKey(ctx, accountLinkStatePrefix, state)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var v AccountLinkState
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, err
	}
	return &v, nil
}

// EmailHeldByAnother reports whether any other user, active or not, has the email.
func (s *UsersStore) EmailHeldByAnother(ctx context.Context, userID, email string) (bool, error) {
	emails, err := s.db.DB(ctx).Queries.ListOtherUserEmails(ctx, db.ListOtherUserEmailsParams{Email: email, UserID: userID})
	return slices.ContainsFunc(emails, func(v string) bool { return PortalEmailsMatch(v, email) }), err
}

// PortalEmailsMatch is the client portal's email rule: ASCII case is ignored, any other address must match exactly.
func PortalEmailsMatch(a, b string) bool {
	if a == b {
		return true
	}
	return asciiOnly(a) && asciiOnly(b) && strings.EqualFold(a, b)
}

func asciiOnly(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}
