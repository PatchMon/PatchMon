package store

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

const adminEditRounds = 50

func adminEditFromRead(ctx context.Context, s *UsersStore, caller *models.User, id string, ch AdminUserChanges) (retries int, err error) {
	for {
		cur, err := s.GetByID(ctx, id)
		if err != nil {
			return retries, err
		}
		_, _, err = s.ApplyAdminEdit(ctx, id, AdminEditExpect{Role: cur.Role, IsActive: cur.IsActive}, CallerExpect{ID: caller.ID, Role: caller.Role}, ch)
		if !errors.Is(err, ErrUserChanged) {
			return retries, err
		}
		retries++
	}
}

func runPair(t *testing.T, a, b func() error) {
	t.Helper()
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, f := range []func() error{a, b} {
		wg.Add(1)
		go func(i int, f func() error) {
			defer wg.Done()
			errs[i] = f()
		}(i, f)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestApplyAdminEditConcurrentEditsKeepBothChanges(t *testing.T) {
	ctx := context.Background()
	s := NewUsersStore(pgtest.Open(t))
	actor := seedUser(t, s, "user", true)
	retries := 0
	for range adminEditRounds {
		u := seedUser(t, s, "user", true)
		name, email := u.Username+"r", "new-"+u.Email
		runPair(t,
			func() error {
				_, err := adminEditFromRead(ctx, s, actor, u.ID, AdminUserChanges{Username: &name})
				return err
			},
			func() error {
				_, err := adminEditFromRead(ctx, s, actor, u.ID, AdminUserChanges{Email: &email})
				return err
			},
		)
		got, err := s.GetByID(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Username != name || got.Email != email {
			t.Fatalf("rename vs email: username=%q email=%q, want %q %q", got.Username, got.Email, name, email)
		}

		v := seedUser(t, s, "user", true)
		vname := v.Username + "r"
		var r1, r2 int
		runPair(t,
			func() error {
				var err error
				r1, err = adminEditFromRead(ctx, s, actor, v.ID, AdminUserChanges{Username: &vname})
				return err
			},
			func() error {
				var err error
				r2, err = adminEditFromRead(ctx, s, actor, v.ID, AdminUserChanges{IsActive: boolp(false)})
				return err
			},
		)
		retries += r1 + r2
		got, err = s.GetByID(ctx, v.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Username != vname || got.IsActive {
			t.Fatalf("rename vs deactivate: username=%q is_active=%v, want %q false", got.Username, got.IsActive, vname)
		}
	}
	t.Logf("ErrUserChanged retries across %d rounds: %d", adminEditRounds, retries)
}

func TestApplyAdminEditRacingSelfServiceKeepsBoth(t *testing.T) {
	ctx := context.Background()
	s := NewUsersStore(pgtest.Open(t))
	actor := seedUser(t, s, "user", true)
	for range adminEditRounds {
		u := seedUser(t, s, "user", true)
		first := "Self"
		runPair(t,
			func() error {
				_, err := adminEditFromRead(ctx, s, actor, u.ID, AdminUserChanges{Role: strp("host_manager"), IsActive: boolp(false)})
				return err
			},
			func() error { return s.UpdateProfile(ctx, u.ID, ProfileChanges{SetFirstName: true, FirstName: &first}) },
		)
		got, err := s.GetByID(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Role != "host_manager" || got.IsActive || got.FirstName == nil || *got.FirstName != first {
			t.Fatalf("admin vs profile: role=%q is_active=%v first_name=%v", got.Role, got.IsActive, got.FirstName)
		}

		v := seedUser(t, s, "user", true)
		name, theme, colour := v.Username+"r", "light", "ocean"
		runPair(t,
			func() error {
				_, err := adminEditFromRead(ctx, s, actor, v.ID, AdminUserChanges{Username: &name})
				return err
			},
			func() error { return s.UpdatePreferences(ctx, v.ID, &theme, &colour, nil) },
		)
		got, err = s.GetByID(ctx, v.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Username != name || got.ThemePreference == nil || *got.ThemePreference != theme || got.ColorTheme == nil || *got.ColorTheme != colour {
			t.Fatalf("admin vs preferences: username=%q theme=%v colour=%v", got.Username, got.ThemePreference, got.ColorTheme)
		}
	}
}

func TestApplyAdminEditRacingSelfServiceOverlappingColumnsKeepsBoth(t *testing.T) {
	ctx := context.Background()
	s := NewUsersStore(pgtest.Open(t))
	actor := seedUser(t, s, "user", true)
	for range adminEditRounds {
		u := seedUser(t, s, "user", true)
		email, first := "admin-"+u.Email, "Self"
		runPair(t,
			func() error {
				_, err := adminEditFromRead(ctx, s, actor, u.ID, AdminUserChanges{Email: &email})
				return err
			},
			func() error { return s.UpdateProfile(ctx, u.ID, ProfileChanges{SetFirstName: true, FirstName: &first}) },
		)
		got, err := s.GetByID(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Email != email || got.FirstName == nil || *got.FirstName != first {
			t.Fatalf("admin email vs self first_name: email=%q first_name=%v", got.Email, got.FirstName)
		}

		v := seedUser(t, s, "user", true)
		vemail, vfirst := "self-"+v.Email, "Admin"
		runPair(t,
			func() error {
				_, err := adminEditFromRead(ctx, s, actor, v.ID, AdminUserChanges{FirstName: &vfirst})
				return err
			},
			func() error { return s.UpdateProfile(ctx, v.ID, ProfileChanges{Email: &vemail}) },
		)
		got, err = s.GetByID(ctx, v.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Email != vemail || got.FirstName == nil || *got.FirstName != vfirst {
			t.Fatalf("admin first_name vs self email: email=%q first_name=%v", got.Email, got.FirstName)
		}
	}
}

func TestApplyAdminEditWritesOnlyGivenColumns(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	s := NewUsersStore(d)
	u := seedUser(t, s, "user", true)
	theme, colour := "light", "ocean"
	if err := s.UpdatePreferences(ctx, u.ID, &theme, &colour, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdatePassword(ctx, u.ID, "hash-kept"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, `UPDATE users SET first_name = 'Keep', tfa_enabled = true, tfa_secret = 'sec', oidc_sub = $2 WHERE id = $1`, u.ID, "sub-"+u.ID); err != nil {
		t.Fatal(err)
	}
	before, after, err := s.ApplyAdminEdit(ctx, u.ID, AdminEditExpect{Role: "user", IsActive: true}, CallerExpect{ID: u.ID, Role: "user"}, AdminUserChanges{Email: strp("changed-" + u.Email)})
	if err != nil {
		t.Fatal(err)
	}
	if before.Email != u.Email || after.Email != "changed-"+u.Email {
		t.Fatalf("before.email=%q after.email=%q", before.Email, after.Email)
	}
	got, err := s.GetByID(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Username != u.Username || got.FirstName == nil || *got.FirstName != "Keep" ||
		got.ThemePreference == nil || *got.ThemePreference != theme || got.ColorTheme == nil || *got.ColorTheme != colour ||
		got.PasswordHash == nil || *got.PasswordHash != "hash-kept" || !got.TfaEnabled || got.TfaSecret == nil || *got.TfaSecret != "sec" ||
		got.OidcSub == nil || *got.OidcSub != "sub-"+u.ID {
		t.Fatalf("columns outside the edit changed: %+v", got)
	}
}

func TestApplyAdminEditRefusesStaleAuthorisation(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	s := NewUsersStore(d)
	actor := seedUser(t, s, "admin", true)
	for _, change := range []string{`role = 'admin'`, `is_active = false`} {
		u := seedUser(t, s, "user", true)
		if _, err := d.Exec(ctx, `UPDATE users SET `+change+` WHERE id = $1`, u.ID); err != nil {
			t.Fatal(err)
		}
		_, _, err := s.ApplyAdminEdit(ctx, u.ID, AdminEditExpect{Role: "user", IsActive: true}, CallerExpect{ID: actor.ID, Role: "admin"}, AdminUserChanges{Username: strp(u.Username + "x"), Role: strp("host_manager")})
		if !errors.Is(err, ErrUserChanged) {
			t.Fatalf("%s: err = %v, want ErrUserChanged", change, err)
		}
		got, err := s.GetByID(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Username != u.Username || got.Role == "host_manager" {
			t.Fatalf("%s: refused edit was written: %+v", change, got)
		}
	}
}

func TestApplyAdminEditMapsUniqueViolation(t *testing.T) {
	ctx := context.Background()
	s := NewUsersStore(pgtest.Open(t))
	taken := seedUser(t, s, "user", true)
	u := seedUser(t, s, "user", true)
	for _, ch := range []AdminUserChanges{{Username: &taken.Username}, {Email: &taken.Email}} {
		if err := adminEdit(ctx, s, taken, u, ch); !errors.Is(err, ErrUsernameOrEmailTaken) {
			t.Fatalf("err = %v, want ErrUsernameOrEmailTaken", err)
		}
	}
}

func TestApplyAdminEditConcurrentMutualDeactivationKeepsOneAdmin(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	s := NewUsersStore(d)
	cases := []struct {
		role    string
		ch      AdminUserChanges
		want    error
		counter func(context.Context) (int, error)
	}{
		{"admin", AdminUserChanges{IsActive: boolp(false)}, ErrLastAdmin, s.CountAdmins},
		{"superadmin", AdminUserChanges{Role: strp("admin")}, ErrLastSuperadmin, s.CountSuperadmins},
		{"superadmin", AdminUserChanges{IsActive: boolp(false)}, ErrLastSuperadmin, s.CountSuperadmins},
	}
	for _, c := range cases {
		for range adminEditRounds {
			if _, err := d.Exec(ctx, `DELETE FROM users`); err != nil {
				t.Fatal(err)
			}
			a := seedUser(t, s, c.role, true)
			b := seedUser(t, s, c.role, true)
			var wg sync.WaitGroup
			errs := make([]error, 2)
			for i, pair := range [][2]*models.User{{a, b}, {b, a}} {
				wg.Add(1)
				go func(i int, caller, target *models.User) {
					defer wg.Done()
					errs[i] = adminEdit(ctx, s, caller, target, c.ch)
				}(i, pair[0], pair[1])
			}
			wg.Wait()
			assertOneSucceeded(t, errs, c.want, ErrUserChanged)
			if n, err := c.counter(ctx); err != nil || n != 1 {
				t.Fatalf("%s %+v: remaining = %d, %v; want 1", c.role, c.ch, n, err)
			}
		}
	}
}

func TestApplyAdminEditRefusesStaleCaller(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	s := NewUsersStore(d)
	for _, change := range []string{`UPDATE users SET role = 'user' WHERE id = $1`, `UPDATE users SET is_active = false WHERE id = $1`, `DELETE FROM users WHERE id = $1`} {
		caller := seedUser(t, s, "admin", true)
		u := seedUser(t, s, "user", true)
		if _, err := d.Exec(ctx, change, caller.ID); err != nil {
			t.Fatal(err)
		}
		if err := adminEdit(ctx, s, caller, u, AdminUserChanges{Username: strp(u.Username + "x")}); !errors.Is(err, ErrUserChanged) {
			t.Fatalf("%s: edit err = %v, want ErrUserChanged", change, err)
		}
		if err := deleteAs(ctx, s, caller, u); !errors.Is(err, ErrUserChanged) {
			t.Fatalf("%s: delete err = %v, want ErrUserChanged", change, err)
		}
		got, err := s.GetByID(ctx, u.ID)
		if err != nil {
			t.Fatalf("%s: target gone: %v", change, err)
		}
		if got.Username != u.Username {
			t.Fatalf("%s: refused edit was written", change)
		}
	}
}

func TestDeleteKeepingAdminRefusesStaleTarget(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	s := NewUsersStore(d)
	caller := seedUser(t, s, "admin", true)
	for _, change := range []string{`role = 'superadmin'`, `is_active = false`} {
		u := seedUser(t, s, "user", true)
		if _, err := d.Exec(ctx, `UPDATE users SET `+change+` WHERE id = $1`, u.ID); err != nil {
			t.Fatal(err)
		}
		if err := deleteAs(ctx, s, caller, u); !errors.Is(err, ErrUserChanged) {
			t.Fatalf("%s: err = %v, want ErrUserChanged", change, err)
		}
		if _, err := s.GetByID(ctx, u.ID); err != nil {
			t.Fatalf("%s: refused delete removed the user: %v", change, err)
		}
	}
}

func TestMutualAdminActionsWithSpareSuperadminAllowAtMostOne(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	s := NewUsersStore(d)
	ops := map[string]func(caller, target *models.User) error{
		"deactivate": func(caller, target *models.User) error {
			return adminEdit(ctx, s, caller, target, AdminUserChanges{IsActive: boolp(false)})
		},
		"delete": func(caller, target *models.User) error { return deleteAs(ctx, s, caller, target) },
	}
	for name, op := range ops {
		for range adminEditRounds {
			if _, err := d.Exec(ctx, `DELETE FROM users`); err != nil {
				t.Fatal(err)
			}
			s1 := seedUser(t, s, "superadmin", true)
			s2 := seedUser(t, s, "superadmin", true)
			seedUser(t, s, "superadmin", true)
			var wg sync.WaitGroup
			errs := make([]error, 2)
			for i, pair := range [][2]*models.User{{s1, s2}, {s2, s1}} {
				wg.Add(1)
				go func(i int, caller, target *models.User) {
					defer wg.Done()
					errs[i] = op(caller, target)
				}(i, pair[0], pair[1])
			}
			wg.Wait()
			assertOneSucceeded(t, errs, ErrUserChanged, pgx.ErrNoRows)
			if n, err := s.CountSuperadmins(ctx); err != nil || n != 2 {
				t.Fatalf("%s: active superadmins = %d, %v; want 2", name, n, err)
			}
		}
	}
}
