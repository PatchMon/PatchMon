package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

var (
	// ErrSetupCompleted means first-run setup has already created a user on this install.
	ErrSetupCompleted = errors.New("first-run setup already completed")
	// ErrFirstUserNoContext means the request names no registered context to set up.
	ErrFirstUserNoContext = errors.New("no registered context to set up")
	// ErrFirstUserPortalOnly means the first user of this context comes through the client portal.
	ErrFirstUserPortalOnly = errors.New("the first user comes through the client portal")
	// ErrLastSuperadmin means the change would leave no active superadmin.
	ErrLastSuperadmin = errors.New("change would leave no active superadmin")
	// ErrLastAdmin means the change would leave no active admin or superadmin.
	ErrLastAdmin = errors.New("change would leave no active admin")
	// ErrUserChanged means the target's role or activation changed after the request was authorised.
	ErrUserChanged = errors.New("user was changed concurrently")
	// ErrCallerChanged means the caller is no longer signed in and active with the role the request was authorised with.
	ErrCallerChanged = errors.New("caller's role or activation changed")
	// ErrRoleGone means the role to be given to a user no longer exists.
	ErrRoleGone = errors.New("role no longer exists")
	// ErrUsernameOrEmailTaken means another user already has the username or email.
	ErrUsernameOrEmailTaken = errors.New("username or email already exists")
	ErrLastWayIn            = errors.New("change would leave no superadmin able to sign in")
	// ErrReservedRole means users.role would be moved to or from models.RoleMSPClient outside the client user functions.
	ErrReservedRole = errors.New("role is reserved for client users")
)

// FirstUserRule returns ErrFirstUserNoContext or ErrFirstUserPortalOnly where the first user may not be created this way.
type FirstUserRule func(ctx context.Context, portalOwner bool) error

func (s *UsersStore) WithFirstUserRule(rule FirstUserRule) *UsersStore {
	s.firstUserRule = rule
	return s
}

func (s *UsersStore) MayCreateFirst(ctx context.Context, portalOwner bool) error {
	if s.firstUserRule == nil {
		return nil
	}
	return s.firstUserRule(ctx, portalOwner)
}

// mayAddUser refuses a self-registered user who would come before the first user of a context.
func (s *UsersStore) mayAddUser(ctx context.Context) error {
	refused := s.MayCreateFirst(ctx, false)
	if refused == nil {
		return nil
	}
	if done, err := s.SetupCompleted(ctx); err == nil && done {
		return nil
	}
	return refused
}

// SetupCompleted reports whether first-run setup has finished: the install
// latch is set, or any user exists.
func (s *UsersStore) SetupCompleted(ctx context.Context) (bool, error) {
	done, err := s.db.DB(ctx).Queries.SetupCompleted(ctx)
	if err != nil {
		return false, err
	}
	return done != nil && *done, nil
}

// CreateFirstAdmin creates the install's first user and sets the setup latch
// in one transaction, returning ErrSetupCompleted if setup has already run.
func (s *UsersStore) CreateFirstAdmin(ctx context.Context, u *models.User, audit AuditEntry) error {
	return s.createFirst(ctx, u, false, audit, func(q *db.Queries) error {
		return q.CreateUser(ctx, userParams(u, EmailSetBySelf))
	})
}

// CreateFirstOidcUser is CreateFirstAdmin for a user created on first SSO login.
func (s *UsersStore) CreateFirstOidcUser(ctx context.Context, u *models.User, oidcSub, oidcProvider string, avatarURL *string, audit AuditEntry) error {
	return s.createFirst(ctx, u, false, audit, func(q *db.Queries) error {
		return q.CreateOidcUser(ctx, oidcUserParams(u, oidcSub, oidcProvider, avatarURL))
	})
}

func (s *UsersStore) createFirst(ctx context.Context, u *models.User, portalOwner bool, audit AuditEntry, insert func(*db.Queries) error) error {
	if err := s.MayCreateFirst(ctx, portalOwner); err != nil {
		return err
	}
	return s.inAdminTx(ctx, func(q *db.Queries) error {
		done, err := q.SetupCompleted(ctx)
		if err != nil {
			return err
		}
		if done != nil && *done {
			return ErrSetupCompleted
		}
		if err := insert(q); err != nil {
			return err
		}
		n, err := q.MarkSetupCompleted(ctx)
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrSetupCompleted
		}
		audit.TargetUserID = u.ID
		if audit.ActorUserID == "" {
			audit.ActorUserID = u.ID
		}
		return insertAuditLog(ctx, q, audit)
	})
}

// AdminEditExpect is the target's role and activation that an admin edit was authorised against.
type AdminEditExpect struct {
	Role     string
	IsActive bool
}

// CallerExpect is the acting user, their session, and the role their request was authorised with.
// StillAuthorised, when set and Role is not superadmin, re-checks permissions read under the lock.
type CallerExpect struct {
	ID              string
	SessionID       string
	Role            string
	IP              string
	StillAuthorised func(RoleCheck) bool
}

// AdminAct is an administrator's action on another user, checked again under the lock that writes it.
type AdminAct struct {
	Expect AdminEditExpect
	Caller CallerExpect
	// SameTarget, when set, reports whether the target is still as it was when the action was allowed.
	SameTarget func(*models.User) bool
}

func (a *AdminAct) lock(ctx context.Context, q *db.Queries, id string) error {
	target, err := lockExpected(ctx, q, id, a.Expect, a.Caller, "")
	if err != nil {
		return err
	}
	if u := dbUserToModel(target); a.SameTarget != nil && !a.SameTarget(&u) {
		return ErrUserChanged
	}
	return nil
}

// CreateByAdmin creates a user while the caller may still give them that role.
func (s *UsersStore) CreateByAdmin(ctx context.Context, u *models.User, caller CallerExpect) error {
	return s.inAdminTx(ctx, func(q *db.Queries) error {
		if err := lockGrant(ctx, q, caller, "", u.Role); err != nil {
			return err
		}
		return q.CreateUser(ctx, userParams(u, EmailSetByAdmin))
	})
}

// lockGrant is lockCaller for giving someone newRole, which must still exist.
func lockGrant(ctx context.Context, q *db.Queries, caller CallerExpect, targetRole, newRole string) error {
	granted, err := rolePermissionsForShare(ctx, q, newRole)
	if err != nil {
		return err
	}
	if granted == nil {
		if err := lockSignedIn(ctx, q, caller); err != nil {
			return err
		}
		return ErrRoleGone
	}
	return lockCaller(ctx, q, caller, targetRole, newRole)
}

// RoleCheck is the role permissions read under the user lock; a nil pointer means the role has no row.
type RoleCheck struct {
	Caller     *models.RolePermission
	TargetRole string
	Target     *models.RolePermission
	NewRole    string
	New        *models.RolePermission
}

// AdminUserChanges holds the columns an admin edit sets; nil fields are left as stored.
type AdminUserChanges struct {
	Username  *string
	Email     *string
	FirstName *string
	LastName  *string
	Role      *string
	IsActive  *bool
}

// ApplyAdminEdit writes only the columns in ch to a locked row, refusing with
// ErrUserChanged, ErrCallerChanged, ErrLastSuperadmin or ErrLastAdmin.
func (s *UsersStore) ApplyAdminEdit(ctx context.Context, id string, expect AdminEditExpect, caller CallerExpect, ch AdminUserChanges) (before, after *models.User, err error) {
	var b, a db.User
	err = s.inAdminTx(ctx, func(q *db.Queries) error {
		if err := q.SetAuditActor(ctx, caller.ID); err != nil {
			return err
		}
		var err error
		newRole := ""
		if ch.Role != nil && *ch.Role != expect.Role {
			newRole = *ch.Role
			if newRole == models.RoleMSPClient || expect.Role == models.RoleMSPClient {
				return ErrReservedRole
			}
		}
		b, err = lockExpected(ctx, q, id, expect, caller, newRole)
		if err != nil {
			return err
		}
		a, err = q.UpdateUserAdminFields(ctx, db.UpdateUserAdminFieldsParams{
			Username:   ch.Username,
			Email:      ch.Email,
			EmailSetBy: emailEditor(caller.ID, id),
			FirstName:  ch.FirstName,
			LastName:   ch.LastName,
			Role:       ch.Role,
			IsActive:   ch.IsActive,
			ID:         id,
		})
		if err != nil {
			if isUniqueViolation(err) {
				return ErrUsernameOrEmailTaken
			}
			return err
		}
		deactivated := b.IsActive && !a.IsActive
		if b.Role != a.Role || deactivated {
			reason := "role_changed"
			if deactivated {
				reason = "deactivated"
				if err := q.RevokeAllTrustedDevicesForUser(ctx, id); err != nil {
					return err
				}
			}
			if err := q.RevokeAllSessionsForUser(ctx, id); err != nil {
				return err
			}
			if _, err := revokeUserMCPGrantsTx(ctx, q, MCPAuditEntry{UserID: id, ActorID: caller.ID, Detail: reason, IP: caller.IP}); err != nil {
				return err
			}
		}
		return s.adminsRemain(ctx, q, b, a)
	})
	if err != nil {
		return nil, nil, err
	}
	bm, am := dbUserToModel(b), dbUserToModel(a)
	return &bm, &am, nil
}

// adminsRemain refuses an edit from b to a, already written, that leaves no active administrator or no superadmin able to sign in.
func (s *UsersStore) adminsRemain(ctx context.Context, q *db.Queries, b, a db.User) error {
	if b.IsActive && b.Role == "superadmin" && (!a.IsActive || a.Role != "superadmin") {
		n, err := q.CountSuperadmins(ctx)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrLastSuperadmin
		}
	}
	if b.IsActive && isAdminRole(b.Role) && (!a.IsActive || !isAdminRole(a.Role)) {
		n, err := q.CountAdmins(ctx)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrLastAdmin
		}
	}
	lostRole := b.IsActive && b.Role == "superadmin" && (!a.IsActive || a.Role != "superadmin")
	movedEmail := b.IsActive && b.Role == "superadmin" && b.PortalSubject != nil && !PortalEmailsMatch(a.Email, b.Email)
	if lostRole || movedEmail {
		ch := wayInChange{}
		if movedEmail {
			ch.noPortal = a.ID
		}
		return superadminCanSignIn(ctx, q, s.signInPolicy, ch)
	}
	return nil
}

// DeleteKeepingAdmin deletes a user under the same lock and checks as ApplyAdminEdit.
func (s *UsersStore) DeleteKeepingAdmin(ctx context.Context, id string, expect AdminEditExpect, caller CallerExpect) error {
	return s.inAdminTx(ctx, func(q *db.Queries) error {
		target, err := lockExpected(ctx, q, id, expect, caller, "")
		if err != nil {
			return err
		}
		if target.IsActive {
			switch target.Role {
			case "superadmin":
				n, err := q.CountSuperadmins(ctx)
				if err != nil {
					return err
				}
				if n <= 1 {
					return ErrLastSuperadmin
				}
			case "admin":
				supers, err := q.CountSuperadmins(ctx)
				if err != nil {
					return err
				}
				if supers == 0 {
					admins, err := q.CountActiveAdmins(ctx)
					if err != nil {
						return err
					}
					if admins <= 1 {
						return ErrLastAdmin
					}
				}
			}
		}
		if target.Role == models.RoleMSPClient {
			if err := endClientReboots(ctx, q, id); err != nil {
				return err
			}
		}
		if err := q.DeleteUser(ctx, id); err != nil {
			return err
		}
		if target.IsActive && target.Role == "superadmin" {
			return superadminCanSignIn(ctx, q, s.signInPolicy, wayInChange{})
		}
		return nil
	})
}

// OidcLoginProfile is what an SSO login records on the user's row.
type OidcLoginProfile struct {
	AvatarURL *string
	FirstName *string
	LastName  *string
	// VerifiedEmail is the email the identity provider verified in this sign-in, else empty.
	VerifiedEmail string
	// GroupRole is the role an SSO group gives, else empty. Only it can make staff of an unassigned account.
	GroupRole string
	// OnlyKeepsSuperadmin turns a synced superadmin role into user for anybody who is not a superadmin under the lock.
	OnlyKeepsSuperadmin bool
}

// OidcRoleSyncResult is the user's role and activation as stored under the lock.
type OidcRoleSyncResult struct {
	Role         string
	IsActive     bool
	PreviousRole string
	MappedRole   string
}

// ApplyOidcRoleSync records an SSO login and sets the user's role to role. It
// writes nothing for an inactive user. When the change would remove the last
// active superadmin or administrator it records the login with the stored role
// kept, writes refused as an audit record, and returns ErrLastSuperadmin or ErrLastAdmin.
// A client user keeps models.RoleMSPClient, and nobody is given it. An account that holds it without a client takes p.GroupRole.
func (s *UsersStore) ApplyOidcRoleSync(ctx context.Context, id string, p OidcLoginProfile, role string, refused AuditEntry) (OidcRoleSyncResult, error) {
	var stored OidcRoleSyncResult
	var guard error
	err := adminPgxTx(ctx, s.db, func(tx pgx.Tx, q *db.Queries) error {
		b, err := q.GetUserByIDForUpdate(ctx, id)
		if err != nil {
			return err
		}
		mapped := role
		if p.OnlyKeepsSuperadmin && role == "superadmin" && b.Role != "superadmin" {
			mapped = "user"
		}
		stored = OidcRoleSyncResult{Role: b.Role, IsActive: b.IsActive, PreviousRole: b.Role, MappedRole: mapped}
		if !b.IsActive {
			return nil
		}
		if b.Role == models.RoleMSPClient {
			if mapped, err = reservedRoleAfterSSO(ctx, tx, id, p.GroupRole); err != nil {
				return err
			}
		} else if mapped == models.RoleMSPClient {
			mapped = b.Role
		}
		stored.MappedRole = mapped
		guard, err = oidcRoleSyncGuard(ctx, q, b, mapped, s.signInPolicy)
		if err != nil {
			return err
		}
		if guard == nil {
			if err := q.UpdateUserOidcProfile(ctx, db.UpdateUserOidcProfileParams{
				AvatarUrl:     p.AvatarURL,
				FirstName:     p.FirstName,
				LastName:      p.LastName,
				VerifiedEmail: p.VerifiedEmail,
				Role:          mapped,
				ID:            id,
			}); err != nil || b.Role == mapped {
				return err
			}
			if err := q.RevokeAllSessionsForUser(ctx, id); err != nil {
				return err
			}
			_, err := revokeUserMCPGrantsTx(ctx, q, MCPAuditEntry{UserID: id, ActorID: id, Detail: "role_changed", IP: refused.IPAddress})
			return err
		}
		if err := q.UpdateUserOidcProfileKeepRole(ctx, db.UpdateUserOidcProfileKeepRoleParams{
			AvatarUrl:     p.AvatarURL,
			FirstName:     p.FirstName,
			LastName:      p.LastName,
			VerifiedEmail: p.VerifiedEmail,
			ID:            id,
		}); err != nil {
			return err
		}
		md := map[string]any{}
		for k, v := range refused.Metadata {
			md[k] = v
		}
		md["stored_role"], md["mapped_role"], md["reason"] = b.Role, mapped, guard.Error()
		refused.Metadata = md
		refused.TargetUserID = id
		return insertAuditLog(ctx, q, refused)
	})
	if err != nil {
		return OidcRoleSyncResult{}, err
	}
	if guard != nil {
		return stored, guard
	}
	if stored.IsActive {
		stored.Role = stored.MappedRole
	}
	return stored, nil
}

// RecordOidcLoginKeepRole records an SSO login, keeping the role, and returns the role and activation read under the lock.
func (s *UsersStore) RecordOidcLoginKeepRole(ctx context.Context, id string, p OidcLoginProfile) (OidcRoleSyncResult, error) {
	var stored OidcRoleSyncResult
	err := s.inAdminTx(ctx, func(q *db.Queries) error {
		b, err := q.GetUserByIDForUpdate(ctx, id)
		if err != nil {
			return err
		}
		stored = OidcRoleSyncResult{Role: b.Role, IsActive: b.IsActive, PreviousRole: b.Role}
		if !b.IsActive {
			return nil
		}
		return q.UpdateUserOidcProfileKeepRole(ctx, db.UpdateUserOidcProfileKeepRoleParams{
			AvatarUrl:     p.AvatarURL,
			FirstName:     p.FirstName,
			LastName:      p.LastName,
			VerifiedEmail: p.VerifiedEmail,
			ID:            id,
		})
	})
	if err != nil {
		return OidcRoleSyncResult{}, err
	}
	return stored, nil
}

func reservedRoleAfterSSO(ctx context.Context, tx pgx.Tx, userID, groupRole string) (string, error) {
	hook := clientscope.Installed()
	if groupRole == "" || hook == nil {
		return models.RoleMSPClient, nil
	}
	belongs, err := hook.BelongsToClient(ctx, tx.QueryRow, userID)
	if err != nil || belongs {
		return models.RoleMSPClient, err
	}
	return groupRole, nil
}

func oidcRoleSyncGuard(ctx context.Context, q *db.Queries, b db.User, role string, policy SignInPolicyFunc) (refusal, err error) {
	if b.Role == "superadmin" && role != "superadmin" {
		n, cerr := q.CountSuperadmins(ctx)
		if cerr != nil {
			return nil, cerr
		}
		if n <= 1 {
			return ErrLastSuperadmin, nil
		}
	}
	if isAdminRole(b.Role) && !isAdminRole(role) {
		n, cerr := q.CountAdmins(ctx)
		if cerr != nil {
			return nil, cerr
		}
		if n <= 1 {
			return ErrLastAdmin, nil
		}
	}
	if b.Role == "superadmin" && role != "superadmin" {
		if werr := superadminCanSignIn(ctx, q, policy, wayInChange{notSuperadmin: b.ID}); werr != nil {
			if errors.Is(werr, ErrLastWayIn) {
				return werr, nil
			}
			return nil, werr
		}
	}
	return nil, nil
}

type wayInChange struct {
	notSuperadmin string
	noPortal      string
}

// superadminCanSignIn runs inside the admin-set lock against the state after the write.
func superadminCanSignIn(ctx context.Context, q *db.Queries, policy SignInPolicyFunc, ch wayInChange) error {
	if policy == nil {
		return nil
	}
	row, err := q.GetFirstSettings(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	st := dbSettingToModel(row)
	p := policy(ctx, &st)
	if !p.Applies {
		return nil
	}
	rows, err := q.ListActiveSuperadminSignIns(ctx)
	if err != nil {
		return err
	}
	for _, u := range rows {
		switch {
		case u.ID == ch.notSuperadmin:
		case !p.LocalAuthOff && u.HasPassword:
			return nil
		case !p.LocalAuthOff && st.PortalSigninEnabled && u.HasPortal && u.ID != ch.noPortal:
			return nil
		case p.SSOUsable && p.SSOMatches != nil && u.OidcSub != nil && u.OidcProvider != nil && p.SSOMatches(*u.OidcProvider):
			return nil
		}
	}
	return ErrLastWayIn
}

func lockExpected(ctx context.Context, q *db.Queries, id string, expect AdminEditExpect, caller CallerExpect, newRole string) (db.User, error) {
	target, err := q.GetUserByIDForUpdate(ctx, id)
	if err != nil {
		return db.User{}, err
	}
	if target.Role != expect.Role || target.IsActive != expect.IsActive {
		return db.User{}, ErrUserChanged
	}
	if err := lockCaller(ctx, q, caller, target.Role, newRole); err != nil {
		return db.User{}, err
	}
	return target, nil
}

// lockCaller returns ErrCallerChanged unless the caller is still signed in, active in their role and still authorised. An empty targetRole means nobody is acted on yet.
func lockCaller(ctx context.Context, q *db.Queries, caller CallerExpect, targetRole, newRole string) error {
	if err := lockSignedIn(ctx, q, caller); err != nil {
		return err
	}
	if caller.Role == "superadmin" || caller.StillAuthorised == nil {
		return nil
	}
	check := RoleCheck{TargetRole: targetRole, NewRole: newRole}
	var err error
	if check.Caller, err = rolePermissionsForShare(ctx, q, caller.Role); err != nil {
		return err
	}
	if check.Caller == nil {
		return ErrCallerChanged
	}
	if targetRole != "" {
		if check.Target, err = rolePermissionsForShare(ctx, q, targetRole); err != nil {
			return err
		}
	}
	if newRole != "" {
		if check.New, err = rolePermissionsForShare(ctx, q, newRole); err != nil {
			return err
		}
	}
	if !caller.StillAuthorised(check) {
		return ErrCallerChanged
	}
	return nil
}

func lockSignedIn(ctx context.Context, q *db.Queries, caller CallerExpect) error {
	c, err := q.GetUserRoleForShare(ctx, caller.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrCallerChanged
	}
	if err != nil {
		return err
	}
	if !c.IsActive || c.Role != caller.Role {
		return ErrCallerChanged
	}
	_, err = q.LockAccountLinkSession(ctx, db.LockAccountLinkSessionParams{SessionID: caller.SessionID, UserID: caller.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrCallerChanged
	}
	if err != nil {
		return err
	}
	return nil
}

func rolePermissionsForShare(ctx context.Context, q *db.Queries, role string) (*models.RolePermission, error) {
	r, err := q.GetRolePermissionsForShare(ctx, role)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	m := dbRolePermissionToModel(r)
	return &m, nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func isAdminRole(role string) bool {
	return role == "admin" || role == "superadmin"
}

func (s *UsersStore) inAdminTx(ctx context.Context, fn func(*db.Queries) error) error {
	return adminTx(ctx, s.db, fn)
}

func adminTx(ctx context.Context, p database.DBProvider, fn func(*db.Queries) error) error {
	return adminPgxTx(ctx, p, func(_ pgx.Tx, q *db.Queries) error { return fn(q) })
}

func adminPgxTx(ctx context.Context, p database.DBProvider, fn func(pgx.Tx, *db.Queries) error) error {
	d := p.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := d.Queries.WithTx(tx)
	if err := q.LockAdminSet(ctx); err != nil {
		return err
	}
	if err := fn(tx, q); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
