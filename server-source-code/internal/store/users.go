package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/safeconv"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var userIdentityConstraints = map[string]bool{
	"users_username_key":       true,
	"users_email_key":          true,
	"users_username_lower_key": true,
	"users_email_lower_key":    true,
	"user_identifiers_pkey":    true,
}

// IsUserIdentityConflict reports whether err is a unique violation on a username or email constraint.
func IsUserIdentityConflict(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" && userIdentityConstraints[pgErr.ConstraintName]
}

// UsersStore provides user access.
type UsersStore struct {
	db            database.DBProvider
	signInPolicy  SignInPolicyFunc
	firstUserRule FirstUserRule
}

// NewUsersStore creates a new users store.
func NewUsersStore(db database.DBProvider) *UsersStore {
	return &UsersStore{db: db}
}

// GetByID returns a user by ID.
func (s *UsersStore) GetByID(ctx context.Context, id string) (*models.User, error) {
	d := s.db.DB(ctx)
	u, err := d.Queries.GetUserByID(ctx, id)
	if err != nil {
		return nil, err
	}
	out := dbUserToModel(u)
	return &out, nil
}

// GetByUsername returns a user by username (case-insensitive).
func (s *UsersStore) GetByUsername(ctx context.Context, username string) (*models.User, error) {
	d := s.db.DB(ctx)
	u, err := d.Queries.GetUserByUsername(ctx, username)
	if err != nil {
		return nil, err
	}
	out := dbUserToModel(u)
	return &out, nil
}

// GetByUsernameOrEmail returns a user by username or email (case-insensitive).
// Prefers username match over email to align with Node/Prisma findFirst behavior.
func (s *UsersStore) GetByUsernameOrEmail(ctx context.Context, identifier string) (*models.User, error) {
	d := s.db.DB(ctx)
	u, err := d.Queries.GetUserByUsernameOrEmail(ctx, identifier)
	if err != nil {
		return nil, err
	}
	out := dbUserToModel(u)
	return &out, nil
}

// ExistsByUsernameOrEmail returns true if a user exists with the given username or email, excluding userID if provided.
func (s *UsersStore) ExistsByUsernameOrEmail(ctx context.Context, username, email, excludeUserID string) (bool, error) {
	d := s.db.DB(ctx)
	arg := db.ExistsByUsernameOrEmailParams{Username: username, Email: email}
	if excludeUserID != "" {
		arg.ExcludeUserID = &excludeUserID
	}
	return d.Queries.ExistsByUsernameOrEmail(ctx, arg)
}

// CountSuperadmins returns count of superadmin users.
func (s *UsersStore) CountSuperadmins(ctx context.Context) (int, error) {
	d := s.db.DB(ctx)
	n, err := d.Queries.CountSuperadmins(ctx)
	if err != nil {
		return 0, err
	}
	return int(n), nil
}

// CountActiveAdmins returns count of active admin users (excluding superadmins).
func (s *UsersStore) CountActiveAdmins(ctx context.Context) (int, error) {
	d := s.db.DB(ctx)
	n, err := d.Queries.CountActiveAdmins(ctx)
	if err != nil {
		return 0, err
	}
	return int(n), nil
}

// GetByEmail returns a user by email.
func (s *UsersStore) GetByEmail(ctx context.Context, email string) (*models.User, error) {
	d := s.db.DB(ctx)
	u, err := d.Queries.GetUserByEmail(ctx, email)
	if err != nil {
		return nil, err
	}
	out := dbUserToModel(u)
	return &out, nil
}

// GetByOidcSub returns a user by OIDC subject.
func (s *UsersStore) GetByOidcSub(ctx context.Context, oidcSub string) (*models.User, error) {
	d := s.db.DB(ctx)
	u, err := d.Queries.GetUserByOidcSub(ctx, &oidcSub)
	if err != nil {
		return nil, err
	}
	out := dbUserToModel(u)
	return &out, nil
}

// GetByOidcSubOrEmail returns a user by OIDC subject or email (prefers oidc_sub match).
func (s *UsersStore) GetByOidcSubOrEmail(ctx context.Context, oidcSub, email string) (*models.User, error) {
	d := s.db.DB(ctx)
	u, err := d.Queries.GetUserByOidcSubOrEmail(ctx, db.GetUserByOidcSubOrEmailParams{
		OidcSub: &oidcSub,
		Lower:   email,
	})
	if err != nil {
		return nil, err
	}
	out := dbUserToModel(u)
	return &out, nil
}

// CreateOidcUser creates a new user from OIDC claims. Without EmailSetBy the email counts as the user's own word.
func (s *UsersStore) CreateOidcUser(ctx context.Context, u *models.User, oidcSub, oidcProvider string, avatarURL *string) error {
	if u.Role == models.RoleMSPClient {
		return ErrReservedRole
	}
	return s.db.DB(ctx).Queries.CreateOidcUser(ctx, oidcUserParams(u, oidcSub, oidcProvider, avatarURL))
}

// CreateSelfMadeOidcUser is CreateOidcUser for someone whom no SSO group gives a role.
func (s *UsersStore) CreateSelfMadeOidcUser(ctx context.Context, u *models.User, oidcSub, oidcProvider string, avatarURL *string) error {
	if err := s.selfMadeRole(ctx, &u.Role); err != nil {
		return err
	}
	return s.db.DB(ctx).Queries.CreateOidcUser(ctx, oidcUserParams(u, oidcSub, oidcProvider, avatarURL))
}

// selfMadeRole takes the default role from an account nobody assigned once the database has had a client, so that it is never staff.
func (s *UsersStore) selfMadeRole(ctx context.Context, role *string) error {
	if *role == models.RoleMSPClient {
		return ErrReservedRole
	}
	had, err := s.HadClients(ctx)
	if err != nil {
		return err
	}
	if had {
		*role = models.RoleMSPClient
	}
	return nil
}

// HadClients reports whether the database has or ever had a client of client logins.
func (s *UsersStore) HadClients(ctx context.Context) (bool, error) {
	hook := clientscope.Installed()
	if hook == nil {
		return false, nil
	}
	return hook.HasClients(ctx, s.db.DB(ctx).RawQueryRow)
}

// HasWorkspaces reports whether this server has or ever had a workspace, deleted ones included.
func (s *UsersStore) HasWorkspaces(ctx context.Context) (bool, error) {
	return s.db.DB(ctx).Queries.HasWorkspaces(ctx)
}

func oidcUserParams(u *models.User, oidcSub, oidcProvider string, avatarURL *string) db.CreateOidcUserParams {
	if u.ID == "" {
		u.ID = uuid.New().String()
	}
	if u.EmailSetBy == nil {
		self := EmailSetBySelf
		u.EmailSetBy = &self
	}
	now := time.Now()
	u.CreatedAt = now
	u.UpdatedAt = now
	return db.CreateOidcUserParams{
		ID:           u.ID,
		Username:     u.Username,
		Email:        u.Email,
		Role:         u.Role,
		CreatedAt:    pgtime.From(now),
		UpdatedAt:    pgtime.From(now),
		FirstName:    u.FirstName,
		LastName:     u.LastName,
		OidcSub:      &oidcSub,
		OidcProvider: &oidcProvider,
		AvatarUrl:    avatarURL,
		EmailSetBy:   u.EmailSetBy,
	}
}

// LinkOidcByEmail links an OIDC subject only to a user with no other binding, password or 2FA, checked in the same statement.
func (s *UsersStore) LinkOidcByEmail(ctx context.Context, userID, oidcSub, oidcProvider string, avatarURL *string) (bool, error) {
	n, err := s.db.DB(ctx).Queries.LinkUserOidcByEmail(ctx, db.LinkUserOidcByEmailParams{
		ID:           userID,
		OidcSub:      &oidcSub,
		OidcProvider: &oidcProvider,
		AvatarUrl:    avatarURL,
	})
	return n == 1, err
}

// LinkOidcByRelinkAllowance links an OIDC subject using an unexpired relink allowance for the account's current email, and reports whether it did.
func (s *UsersStore) LinkOidcByRelinkAllowance(ctx context.Context, userID, oidcSub, oidcProvider, claimEmail string, avatarURL *string) (bool, error) {
	n, err := s.db.DB(ctx).Queries.LinkUserOidcByRelinkAllowance(ctx, db.LinkUserOidcByRelinkAllowanceParams{
		ID:           userID,
		ClaimEmail:   claimEmail,
		OidcSub:      &oidcSub,
		OidcProvider: &oidcProvider,
		AvatarUrl:    avatarURL,
	})
	return n == 1, err
}

// ClearOidcRelinkAllowance removes any unused relink allowance from a user.
func (s *UsersStore) ClearOidcRelinkAllowance(ctx context.Context, userID string) error {
	return s.db.DB(ctx).Queries.ClearUserOidcRelinkAllowance(ctx, userID)
}

// UpdateOidcProvider records the issuer a user's OIDC subject belongs to.
func (s *UsersStore) UpdateOidcProvider(ctx context.Context, userID, oidcProvider string) error {
	d := s.db.DB(ctx)
	return d.Queries.UpdateUserOidcProvider(ctx, db.UpdateUserOidcProviderParams{ID: userID, OidcProvider: &oidcProvider})
}

// List returns all users (for admin).
func (s *UsersStore) List(ctx context.Context, limit, offset int) ([]models.User, error) {
	d := s.db.DB(ctx)
	rows, err := d.Queries.ListUsers(ctx, db.ListUsersParams{Limit: safeconv.ClampToInt32(limit), Offset: safeconv.ClampToInt32(offset)})
	if err != nil {
		return nil, err
	}
	out := make([]models.User, len(rows))
	for i := range rows {
		out[i] = dbUserToModel(rows[i])
	}
	return out, nil
}

// Count returns total user count.
func (s *UsersStore) Count(ctx context.Context) (int, error) {
	d := s.db.DB(ctx)
	n, err := d.Queries.CountUsers(ctx)
	if err != nil {
		return 0, err
	}
	return int(n), nil
}

// CountAdmins returns count of admin users.
func (s *UsersStore) CountAdmins(ctx context.Context) (int, error) {
	d := s.db.DB(ctx)
	n, err := d.Queries.CountAdmins(ctx)
	if err != nil {
		return 0, err
	}
	return int(n), nil
}

// Create creates a user who signed up with an email of their own.
func (s *UsersStore) Create(ctx context.Context, u *models.User) error {
	if err := s.mayAddUser(ctx); err != nil {
		return err
	}
	if err := s.selfMadeRole(ctx, &u.Role); err != nil {
		return err
	}
	return s.db.DB(ctx).Queries.CreateUser(ctx, userParams(u, EmailSetBySelf))
}

func userParams(u *models.User, emailSetBy string) db.CreateUserParams {
	u.EmailSetBy = &emailSetBy
	if u.ID == "" {
		u.ID = uuid.New().String()
	}
	now := time.Now()
	u.CreatedAt = now
	u.UpdatedAt = now
	return db.CreateUserParams{
		ID:              u.ID,
		Username:        u.Username,
		Email:           u.Email,
		PasswordHash:    u.PasswordHash,
		Role:            u.Role,
		IsActive:        u.IsActive,
		CreatedAt:       pgtime.From(now),
		UpdatedAt:       pgtime.From(now),
		TfaEnabled:      u.TfaEnabled,
		FirstName:       u.FirstName,
		LastName:        u.LastName,
		ThemePreference: u.ThemePreference,
		ColorTheme:      u.ColorTheme,
		EmailSetBy:      u.EmailSetBy,
	}
}

// UpgradePasswordHash replaces oldHash only if it is still the stored hash, so a
// rehash cannot overwrite a password changed in the meantime.
func (s *UsersStore) UpgradePasswordHash(ctx context.Context, userID, oldHash, newHash string) (bool, error) {
	d := s.db.DB(ctx)
	n, err := d.Queries.UpgradePasswordHash(ctx, db.UpgradePasswordHashParams{NewHash: &newHash, ID: userID, OldHash: &oldHash})
	return n == 1, err
}

// UpdateLastLogin records the time of a successful sign-in.
//
// The OIDC and Discord paths set this as part of their profile sync, so this
// exists for local sign-ins, which had no write path at all.
func (s *UsersStore) UpdateLastLogin(ctx context.Context, userID string, at time.Time) error {
	d := s.db.DB(ctx)
	return d.Queries.UpdateLastLogin(ctx, db.UpdateLastLoginParams{
		LastLogin: pgtime.From(at),
		ID:        userID,
	})
}

// UpdatePreferences updates user preferences (theme_preference, color_theme, ui_preferences).
func (s *UsersStore) UpdatePreferences(ctx context.Context, userID string, themePref, colorTheme *string, uiPrefs []byte) error {
	d := s.db.DB(ctx)
	arg := db.UpdateUserPreferencesParams{
		ID:              userID,
		ThemePreference: themePref,
		ColorTheme:      colorTheme,
		UiPreferences:   uiPrefs,
	}
	return d.Queries.UpdateUserPreferences(ctx, arg)
}

// ListForAssignment returns active users for assignment dropdowns.
func (s *UsersStore) ListForAssignment(ctx context.Context) ([]models.User, error) {
	d := s.db.DB(ctx)
	rows, err := d.Queries.ListActiveUsers(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]models.User, len(rows))
	for i := range rows {
		u := rows[i]
		out[i] = models.User{ID: u.ID, Username: u.Username, Email: u.Email, FirstName: u.FirstName, LastName: u.LastName, IsActive: u.IsActive}
	}
	return out, nil
}

// UpdateTfaSecret sets the TFA secret (during setup, before enabled).
func (s *UsersStore) UpdateTfaSecret(ctx context.Context, userID string, secret *string) error {
	d := s.db.DB(ctx)
	return d.Queries.UpdateTfaSecret(ctx, db.UpdateTfaSecretParams{ID: userID, TfaSecret: secret})
}

// GetByDiscordID returns a user by Discord ID.
func (s *UsersStore) GetByDiscordID(ctx context.Context, discordID string) (*models.User, error) {
	d := s.db.DB(ctx)
	u, err := d.Queries.GetUserByDiscordID(ctx, &discordID)
	if err != nil {
		return nil, err
	}
	out := dbUserToModel(u)
	return &out, nil
}

// GetByDiscordIDOrEmail returns a user by Discord ID or email (prefers discord_id match).
func (s *UsersStore) GetByDiscordIDOrEmail(ctx context.Context, discordID, email string) (*models.User, error) {
	d := s.db.DB(ctx)
	u, err := d.Queries.GetUserByDiscordIDOrEmail(ctx, db.GetUserByDiscordIDOrEmailParams{
		DiscordID: &discordID,
		Lower:     email,
	})
	if err != nil {
		return nil, err
	}
	out := dbUserToModel(u)
	return &out, nil
}

// CreateDiscordUser creates a new user from Discord OAuth.
func (s *UsersStore) CreateDiscordUser(ctx context.Context, id, username, email, role string, discordID, discordUsername, discordAvatar *string, discordLinkedAt time.Time) error {
	if err := s.mayAddUser(ctx); err != nil {
		return err
	}
	if err := s.selfMadeRole(ctx, &role); err != nil {
		return err
	}
	d := s.db.DB(ctx)
	now := time.Now()
	ts := pgtime.From(now)
	linkedTs := pgtime.From(discordLinkedAt)
	arg := db.CreateDiscordUserParams{
		ID:              id,
		Username:        username,
		Email:           email,
		Role:            role,
		CreatedAt:       ts,
		UpdatedAt:       ts,
		FirstName:       nil,
		LastName:        nil,
		DiscordID:       discordID,
		DiscordUsername: discordUsername,
		DiscordAvatar:   discordAvatar,
		DiscordLinkedAt: linkedTs,
	}
	return d.Queries.CreateDiscordUser(ctx, arg)
}

// UpdateDiscordUnlink removes Discord from a user.
func (s *UsersStore) UpdateDiscordUnlink(ctx context.Context, userID string) error {
	d := s.db.DB(ctx)
	return d.Queries.UpdateUserDiscordUnlink(ctx, userID)
}

// UpdateDiscordProfile updates the Discord profile fields for a user who still has that Discord account linked.
func (s *UsersStore) UpdateDiscordProfile(ctx context.Context, userID, discordID, username string, avatar *string) error {
	d := s.db.DB(ctx)
	return d.Queries.UpdateUserDiscordProfile(ctx, db.UpdateUserDiscordProfileParams{
		ID:              userID,
		DiscordID:       &discordID,
		DiscordUsername: &username,
		DiscordAvatar:   avatar,
	})
}

// SetNewsletterSubscribed marks the user as subscribed to the newsletter and stamps the timestamp.
func (s *UsersStore) SetNewsletterSubscribed(ctx context.Context, userID string) error {
	return s.db.DB(ctx).Queries.SetNewsletterSubscribed(ctx, userID)
}

// AdminResetTfa clears TFA, flags local accounts for re-enrolment, revokes sessions and trusted
// devices, optionally sets a temporary password, and writes the audit row in one transaction.
// reset is false, changing nothing, when TFA was off.
func (s *UsersStore) AdminResetTfa(ctx context.Context, userID string, by *AdminAct, tempPasswordHash *string, audit AuditEntry) (reset, enrolmentRequired bool, err error) {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return false, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	q := d.Queries.WithTx(tx)
	if by != nil {
		if err := q.LockAdminSet(ctx); err != nil {
			return false, false, err
		}
	}
	if err := q.LockCalendarFeedsForUser(ctx, userID); err != nil {
		return false, false, err
	}
	if by != nil {
		if err := by.lock(ctx, q, userID); err != nil {
			return false, false, err
		}
	}
	if err := q.LockUserForRevocation(ctx, userID); err != nil {
		return false, false, err
	}
	enrolmentRequired, err = q.ResetUserTfa(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	if tempPasswordHash != nil {
		if err := q.SetTemporaryPassword(ctx, db.SetTemporaryPasswordParams{ID: userID, PasswordHash: tempPasswordHash}); err != nil {
			return false, false, err
		}
	}
	if err := q.RevokeAllTrustedDevicesForUser(ctx, userID); err != nil {
		return false, false, err
	}
	if err := q.RevokeAllSessionsForUser(ctx, userID); err != nil {
		return false, false, err
	}
	if err := q.DeleteAccountLinkUser(ctx, userID); err != nil {
		return false, false, err
	}
	if _, err := revokeUserMCPGrantsTx(ctx, q, MCPAuditEntry{UserID: userID, ActorID: audit.ActorUserID, Detail: "tfa_reset", IP: audit.IPAddress}); err != nil {
		return false, false, err
	}
	if _, err := q.RevokeCalendarFeedsForUser(ctx, db.RevokeCalendarFeedsForUserParams{UserID: userID, ActorID: audit.ActorUserID, IpAddress: audit.IPAddress, Op: "tfa_reset"}); err != nil {
		return false, false, err
	}
	if audit.Metadata == nil {
		audit.Metadata = map[string]any{}
	}
	audit.Metadata["enrolment_required"] = enrolmentRequired
	audit.Metadata["temporary_password"] = tempPasswordHash != nil
	if err := insertAuditLog(ctx, q, audit); err != nil {
		return false, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, false, err
	}
	return true, enrolmentRequired, nil
}

// ConsumeTfaBackupCode swaps the stored backup codes only if they still equal oldCodes, so
// two requests racing on one code cannot both succeed.
func (s *UsersStore) ConsumeTfaBackupCode(ctx context.Context, userID, oldCodes, newCodes string) (bool, error) {
	d := s.db.DB(ctx)
	n, err := d.Queries.ConsumeTfaBackupCode(ctx, db.ConsumeTfaBackupCodeParams{ID: userID, OldCodes: oldCodes, NewCodes: &newCodes})
	return n == 1, err
}

var (
	// ErrProfileManagedByOidc means the user is linked to an OIDC provider, which owns their profile fields.
	ErrProfileManagedByOidc = errors.New("profile is managed by the OIDC provider")
	// ErrUserNotFound means no user has the given id.
	ErrUserNotFound = errors.New("user not found")
)

// ProfileChanges holds the self-service profile columns to write; nil
// Username or Email and unset name flags leave the stored value.
type ProfileChanges struct {
	Username     *string
	Email        *string
	SetFirstName bool
	FirstName    *string
	SetLastName  bool
	LastName     *string
}

// UpdateProfile writes only the profile columns present in ch, leaving role and is_active untouched.
func (s *UsersStore) UpdateProfile(ctx context.Context, userID string, ch ProfileChanges) error {
	if ch.Email == nil {
		return s.updateProfile(ctx, s.db.DB(ctx).Queries, userID, ch)
	}
	return s.inAdminTx(ctx, func(q *db.Queries) error {
		b, err := q.GetUserByIDForUpdate(ctx, userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUserNotFound
		}
		if err != nil {
			return err
		}
		if err := s.updateProfile(ctx, q, userID, ch); err != nil {
			return err
		}
		if b.IsActive && b.Role == "superadmin" && b.PortalSubject != nil && !PortalEmailsMatch(*ch.Email, b.Email) {
			return superadminCanSignIn(ctx, q, s.signInPolicy, wayInChange{noPortal: userID})
		}
		return nil
	})
}

func (s *UsersStore) updateProfile(ctx context.Context, q *db.Queries, userID string, ch ProfileChanges) error {
	n, err := q.UpdateUserProfile(ctx, db.UpdateUserProfileParams{
		Username:     ch.Username,
		Email:        ch.Email,
		SetFirstName: ch.SetFirstName,
		FirstName:    ch.FirstName,
		SetLastName:  ch.SetLastName,
		LastName:     ch.LastName,
		ID:           userID,
	})
	if err != nil {
		if isUniqueViolation(err) {
			return ErrUsernameOrEmailTaken
		}
		return err
	}
	if n == 0 {
		_, err := q.GetUserByID(ctx, userID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return ErrUserNotFound
		case err != nil:
			return err
		}
		return ErrProfileManagedByOidc
	}
	return nil
}

// CreatedToken is an active, unexpired API or enrolment token that a user created.
type CreatedToken struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	IntegrationType string     `json:"integration_type"`
	ExpiresAt       *time.Time `json:"expires_at"`
}

// ActiveTokensCreatedBy lists the active, unexpired tokens userID created.
func (s *UsersStore) ActiveTokensCreatedBy(ctx context.Context, userID string) ([]CreatedToken, error) {
	rows, err := s.db.DB(ctx).Queries.ListActiveTokensCreatedByUser(ctx, &userID)
	if err != nil {
		return nil, err
	}
	out := make([]CreatedToken, 0, len(rows))
	for _, r := range rows {
		t := CreatedToken{ID: r.ID, Name: r.TokenName}
		var meta struct {
			IntegrationType string `json:"integration_type"`
		}
		if len(r.Metadata) > 0 && json.Unmarshal(r.Metadata, &meta) == nil {
			t.IntegrationType = meta.IntegrationType
		}
		t.ExpiresAt = listedExpiry(r.ExpiresAt)
		out = append(out, t)
	}
	return out, nil
}
