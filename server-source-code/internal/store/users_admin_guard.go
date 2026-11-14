package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

var (
	// ErrSetupCompleted means first-run setup has already created a user on this install.
	ErrSetupCompleted = errors.New("first-run setup already completed")
	// ErrLastSuperadmin means the change would leave no active superadmin.
	ErrLastSuperadmin = errors.New("change would leave no active superadmin")
	// ErrLastAdmin means the change would leave no active admin or superadmin.
	ErrLastAdmin = errors.New("change would leave no active admin")
	// ErrUserChanged means the user's role or activation changed after the edit was authorised.
	ErrUserChanged = errors.New("user was changed concurrently")
	// ErrUsernameOrEmailTaken means another user already has the username or email.
	ErrUsernameOrEmailTaken = errors.New("username or email already exists")
)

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
	return s.createFirst(ctx, u, audit, func(q *db.Queries) error {
		return q.CreateUser(ctx, userParams(u))
	})
}

// CreateFirstOidcUser is CreateFirstAdmin for a user created on first SSO login.
func (s *UsersStore) CreateFirstOidcUser(ctx context.Context, u *models.User, oidcSub, oidcProvider string, avatarURL *string, audit AuditEntry) error {
	return s.createFirst(ctx, u, audit, func(q *db.Queries) error {
		return q.CreateOidcUser(ctx, oidcUserParams(u, oidcSub, oidcProvider, avatarURL))
	})
}

func (s *UsersStore) createFirst(ctx context.Context, u *models.User, audit AuditEntry, insert func(*db.Queries) error) error {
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

// CallerExpect is the acting user and the role their request was authorised with.
type CallerExpect struct {
	ID   string
	Role string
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

// ApplyAdminEdit writes only the columns in ch to a locked row, returning
// ErrUserChanged if the target no longer matches expect or the caller is no
// longer active with caller.Role, and ErrLastSuperadmin or ErrLastAdmin if it
// removes the last active administrator.
func (s *UsersStore) ApplyAdminEdit(ctx context.Context, id string, expect AdminEditExpect, caller CallerExpect, ch AdminUserChanges) (before, after *models.User, err error) {
	var b, a db.User
	err = s.inAdminTx(ctx, func(q *db.Queries) error {
		var err error
		b, err = lockExpected(ctx, q, id, expect, caller)
		if err != nil {
			return err
		}
		a, err = q.UpdateUserAdminFields(ctx, db.UpdateUserAdminFieldsParams{
			Username:  ch.Username,
			Email:     ch.Email,
			FirstName: ch.FirstName,
			LastName:  ch.LastName,
			Role:      ch.Role,
			IsActive:  ch.IsActive,
			ID:        id,
		})
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				return ErrUsernameOrEmailTaken
			}
			return err
		}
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
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	bm, am := dbUserToModel(b), dbUserToModel(a)
	return &bm, &am, nil
}

// DeleteKeepingAdmin deletes a user, refusing with ErrUserChanged, ErrLastSuperadmin
// or ErrLastAdmin under the same lock and checks as ApplyAdminEdit.
func (s *UsersStore) DeleteKeepingAdmin(ctx context.Context, id string, expect AdminEditExpect, caller CallerExpect) error {
	return s.inAdminTx(ctx, func(q *db.Queries) error {
		target, err := lockExpected(ctx, q, id, expect, caller)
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
		return q.DeleteUser(ctx, id)
	})
}

func lockExpected(ctx context.Context, q *db.Queries, id string, expect AdminEditExpect, caller CallerExpect) (db.User, error) {
	target, err := q.GetUserByIDForUpdate(ctx, id)
	if err != nil {
		return db.User{}, err
	}
	if target.Role != expect.Role || target.IsActive != expect.IsActive {
		return db.User{}, ErrUserChanged
	}
	c, err := q.GetUserRoleForShare(ctx, caller.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return db.User{}, ErrUserChanged
	}
	if err != nil {
		return db.User{}, err
	}
	if !c.IsActive || c.Role != caller.Role {
		return db.User{}, ErrUserChanged
	}
	return target, nil
}

func isAdminRole(role string) bool {
	return role == "admin" || role == "superadmin"
}

func (s *UsersStore) inAdminTx(ctx context.Context, fn func(*db.Queries) error) error {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := d.Queries.WithTx(tx)
	if err := q.LockAdminSet(ctx); err != nil {
		return err
	}
	if err := fn(q); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
