package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// SessionsStore provides user session access.
type SessionsStore struct {
	db database.DBProvider
}

// NewSessionsStore creates a new sessions store.
func NewSessionsStore(db database.DBProvider) *SessionsStore {
	return &SessionsStore{db: db}
}

// EnforceTfaRememberLimit removes oldest TFA remember sessions until count < max.
// Call before Create when tfaRememberMe is true.
func (s *SessionsStore) EnforceTfaRememberLimit(ctx context.Context, userID string, max int) error {
	d := s.db.DB(ctx)
	if max <= 0 {
		return nil
	}
	for {
		count, err := d.Queries.CountTfaRememberSessionsByUser(ctx, userID)
		if err != nil {
			return err
		}
		if int(count) < max {
			return nil
		}
		if err := d.Queries.DeleteOldestTfaRememberSession(ctx, userID); err != nil {
			return err
		}
	}
}

// Create creates a new session.
// tfaBypassUntil is set when tfaRememberMe is true (until when TFA can be bypassed on this device).
// deviceID is the X-Device-ID from the client (stable across IP changes).
func (s *SessionsStore) Create(ctx context.Context, userID, refreshToken, accessTokenHash, ip, userAgent, deviceFingerprint, deviceID string, expiresAt time.Time, tfaRememberMe bool, tfaBypassUntil *time.Time) (*models.UserSession, error) {
	return createSession(ctx, s.db.DB(ctx).Queries, userID, refreshToken, accessTokenHash, ip, userAgent, deviceFingerprint, deviceID, expiresAt, tfaRememberMe, tfaBypassUntil)
}

func createSession(ctx context.Context, q *db.Queries, userID, refreshToken, accessTokenHash, ip, userAgent, deviceFingerprint, deviceID string, expiresAt time.Time, tfaRememberMe bool, tfaBypassUntil *time.Time) (*models.UserSession, error) {
	id := uuid.New().String()
	now := time.Now()
	arg := db.CreateSessionParams{
		ID:                id,
		UserID:            userID,
		RefreshToken:      refreshToken,
		AccessTokenHash:   strPtr(accessTokenHash),
		IpAddress:         strPtr(ip),
		UserAgent:         strPtr(userAgent),
		DeviceFingerprint: strPtr(deviceFingerprint),
		DeviceID:          strPtr(deviceID),
		LastActivity:      pgtime.From(now),
		ExpiresAt:         pgtime.From(expiresAt),
		CreatedAt:         pgtime.From(now),
		TfaRememberMe:     tfaRememberMe,
		TfaBypassUntil:    pgtime.FromPtr(tfaBypassUntil),
		LastLoginIp:       strPtr(ip),
	}
	if err := q.CreateSession(ctx, arg); err != nil {
		return nil, err
	}
	var bypass *time.Time
	if tfaBypassUntil != nil {
		bypass = tfaBypassUntil
	}
	return &models.UserSession{
		ID: id, UserID: userID, RefreshToken: refreshToken,
		AccessTokenHash: strPtr(accessTokenHash), IPAddress: strPtr(ip), UserAgent: strPtr(userAgent),
		DeviceFingerprint: strPtr(deviceFingerprint), LastActivity: now, ExpiresAt: expiresAt,
		CreatedAt: now, IsRevoked: false, TfaRememberMe: tfaRememberMe, TfaBypassUntil: bypass, LoginCount: 1, LastLoginIP: strPtr(ip),
	}, nil
}

// ErrSignInChanged means the password, 2FA, another sign-in or activation changed after this sign-in was checked.
var ErrSignInChanged = errors.New("sign-in changed while signing in")

// signInCheck stands for everything a sign-in relies on, without holding it. A 2FA set-up that is not finished does not count.
func signInCheck(u *models.User) string {
	secret := ""
	if u.TfaEnabled {
		secret = strOrEmpty(u.TfaSecret)
	}
	b, _ := json.Marshal([]any{u.ID, strOrEmpty(u.PasswordHash), u.TfaEnabled, secret, strOrEmpty(u.OidcSub), strOrEmpty(u.DiscordID), strOrEmpty(u.PortalSubject)})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// NewSession is what a sign-in asks for.
type NewSession struct {
	RefreshToken      string
	IP                string
	UserAgent         string
	DeviceFingerprint string
	DeviceID          string // X-Device-ID, preferred over the fingerprint because it is stable across IP changes
	ExpiresAt         time.Time
	OnlyRole          string // when set, the user must still have this role
	TrustDevice       *CreateTrustedDeviceParams
}

type SignedIn struct {
	Session *models.UserSession
	// TrustErr is why the device was not saved as trusted. It does not stop the sign-in.
	TrustErr error
}

// lockChecked takes the lock that every reset takes and returns the user, or ErrSignInChanged when what was checked is no longer true.
func lockChecked(ctx context.Context, q *db.Queries, checked *models.User) (*models.User, error) {
	if err := q.LockUserForRevocation(ctx, checked.ID); err != nil {
		return nil, err
	}
	row, err := q.GetUserByID(ctx, checked.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrSignInChanged
	}
	if err != nil {
		return nil, err
	}
	now := dbUserToModel(row)
	if !now.IsActive || signInCheck(&now) != signInCheck(checked) {
		return nil, ErrSignInChanged
	}
	return &now, nil
}

// SignIn creates a session for a sign-in that checked the user as given, or reuses (updates) the one of the same user and device.
// It gives checked the role and the pending set-up steps as they are now, because the access token is made from it.
func (s *SessionsStore) SignIn(ctx context.Context, checked *models.User, in NewSession) (*SignedIn, error) {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := d.Queries.WithTx(tx)
	now, err := lockChecked(ctx, q, checked)
	if err != nil {
		return nil, err
	}
	if in.OnlyRole != "" && now.Role != in.OnlyRole {
		return nil, ErrSignInChanged
	}
	out := &SignedIn{}
	out.Session, err = createOrReuseSession(ctx, q, checked.ID, in.RefreshToken, "", in.IP, in.UserAgent, in.DeviceFingerprint, in.DeviceID, in.ExpiresAt, false, nil)
	if err != nil {
		return nil, err
	}
	if in.TrustDevice != nil {
		out.TrustErr = pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) error {
			_, err := createTrustedDevice(ctx, d.Queries.WithTx(sp), *in.TrustDevice)
			return err
		})
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	checked.Role, checked.TfaEnrolmentRequired, checked.PasswordChangeRequired = now.Role, now.TfaEnrolmentRequired, now.PasswordChangeRequired
	return out, nil
}

func createOrReuseSession(ctx context.Context, q *db.Queries, userID, refreshToken, accessTokenHash, ip, userAgent, deviceFingerprint, deviceID string, expiresAt time.Time, tfaRememberMe bool, tfaBypassUntil *time.Time) (*models.UserSession, error) {
	// Prefer device_id lookup (stable when IP changes); fallback to fingerprint
	if deviceID != "" {
		existing, err := q.FindSessionByUserAndDeviceID(ctx, db.FindSessionByUserAndDeviceIDParams{
			UserID:   userID,
			DeviceID: &deviceID,
		})
		if err == nil {
			return updateExistingSession(ctx, q, existing, refreshToken, ip, userAgent, deviceID, expiresAt, tfaRememberMe, tfaBypassUntil)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
	}
	if deviceFingerprint != "" {
		existing, err := q.FindSessionByUserAndDevice(ctx, db.FindSessionByUserAndDeviceParams{
			UserID:            userID,
			DeviceFingerprint: &deviceFingerprint,
		})
		if err == nil {
			return updateExistingSession(ctx, q, existing, refreshToken, ip, userAgent, deviceID, expiresAt, tfaRememberMe, tfaBypassUntil)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
	}
	return createSession(ctx, q, userID, refreshToken, accessTokenHash, ip, userAgent, deviceFingerprint, deviceID, expiresAt, tfaRememberMe, tfaBypassUntil)
}

func updateExistingSession(ctx context.Context, q *db.Queries, existing db.UserSession, refreshToken, ip, userAgent, deviceID string, expiresAt time.Time, tfaRememberMe bool, tfaBypassUntil *time.Time) (*models.UserSession, error) {
	now := time.Now()
	var devID *string
	if deviceID != "" {
		devID = &deviceID
	}
	updateArg := db.UpdateSessionOnLoginParams{
		ID:             existing.ID,
		RefreshToken:   refreshToken,
		LastActivity:   pgtime.From(now),
		ExpiresAt:      pgtime.From(expiresAt),
		IpAddress:      strPtr(ip),
		UserAgent:      strPtr(userAgent),
		LastLoginIp:    strPtr(ip),
		TfaRememberMe:  tfaRememberMe,
		TfaBypassUntil: pgtime.FromPtr(tfaBypassUntil),
		DeviceID:       devID,
		UserID:         existing.UserID,
	}
	if err := q.UpdateSessionOnLogin(ctx, updateArg); err != nil {
		return nil, err
	}
	out := dbUserSessionToModel(existing)
	out.RefreshToken = refreshToken
	out.LastActivity = now
	out.ExpiresAt = expiresAt
	out.IPAddress = strPtr(ip)
	out.UserAgent = strPtr(userAgent)
	out.LastLoginIP = strPtr(ip)
	out.TfaRememberMe = tfaRememberMe
	out.TfaBypassUntil = tfaBypassUntil
	out.LoginCount = int(existing.LoginCount) + 1
	return &out, nil
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// GetByRefreshToken returns a session by refresh token.
func (s *SessionsStore) GetByRefreshToken(ctx context.Context, refreshToken string) (*models.UserSession, error) {
	d := s.db.DB(ctx)
	u, err := d.Queries.GetSessionByRefreshToken(ctx, refreshToken)
	if err != nil {
		return nil, err
	}
	out := dbUserSessionToModel(u)
	return &out, nil
}

// GetByID returns a session by ID and user ID.
func (s *SessionsStore) GetByID(ctx context.Context, id, userID string) (*models.UserSession, error) {
	d := s.db.DB(ctx)
	u, err := d.Queries.GetSessionByID(ctx, db.GetSessionByIDParams{ID: id, UserID: userID})
	if err != nil {
		return nil, err
	}
	out := dbUserSessionToModel(u)
	return &out, nil
}

// SessionAuthState is what the auth middleware needs on every request.
type SessionAuthState struct {
	LastActivity          time.Time
	TfaEnrolmentPending   bool
	PasswordChangePending bool
}

// GetAuthState returns the live session's activity time and the user's enrolment restriction.
func (s *SessionsStore) GetAuthState(ctx context.Context, id, userID string) (*SessionAuthState, error) {
	d := s.db.DB(ctx)
	row, err := d.Queries.GetSessionAuthState(ctx, db.GetSessionAuthStateParams{ID: id, UserID: userID})
	if err != nil {
		return nil, err
	}
	return &SessionAuthState{LastActivity: pgTime(row.LastActivity), TfaEnrolmentPending: row.TfaEnrolmentPending, PasswordChangePending: row.PasswordChangePending}, nil
}

// ListByUserID returns all sessions for a user.
func (s *SessionsStore) ListByUserID(ctx context.Context, userID string) ([]models.UserSession, error) {
	d := s.db.DB(ctx)
	rows, err := d.Queries.ListSessionsByUserID(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]models.UserSession, len(rows))
	for i := range rows {
		out[i] = dbUserSessionToModel(rows[i])
	}
	return out, nil
}

// RevokeByID revokes a session by ID.
func (s *SessionsStore) RevokeByID(ctx context.Context, id, userID string) error {
	d := s.db.DB(ctx)
	return d.Queries.RevokeSessionByID(ctx, db.RevokeSessionByIDParams{ID: id, UserID: userID})
}

// RevokeAllForUser revokes all sessions for a user except the given session ID.
func (s *SessionsStore) RevokeAllForUser(ctx context.Context, userID, exceptSessionID string) error {
	d := s.db.DB(ctx)
	if exceptSessionID != "" {
		return d.Queries.RevokeAllSessionsForUserExcept(ctx, db.RevokeAllSessionsForUserExceptParams{UserID: userID, ID: exceptSessionID})
	}
	return d.Queries.RevokeAllSessionsForUser(ctx, userID)
}

// UpdateActivity updates last_activity for a session.
func (s *SessionsStore) UpdateActivity(ctx context.Context, id string) error {
	d := s.db.DB(ctx)
	return d.Queries.UpdateSessionActivity(ctx, id)
}

// FindSessionWithTfaBypass returns a valid remember-me session for the user+device, if any.
// Returns nil when deviceFingerprint is empty.
//
// Deprecated: the fingerprint-based TFA bypass is replaced by the cookie-backed
// user_trusted_devices table. Use TrustedDevicesStore.FindValid instead.
// Scheduled for removal with migration 000037 alongside the
// tfa_remember_me / tfa_bypass_until / device_fingerprint columns.
func (s *SessionsStore) FindSessionWithTfaBypass(ctx context.Context, userID, deviceFingerprint string) (*models.UserSession, error) {
	d := s.db.DB(ctx)
	if deviceFingerprint == "" {
		return nil, nil
	}
	u, err := d.Queries.FindSessionWithTfaBypass(ctx, db.FindSessionWithTfaBypassParams{
		UserID:            userID,
		DeviceFingerprint: &deviceFingerprint,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	out := dbFindSessionWithTfaBypassRowToModel(u)
	return &out, nil
}
