package store

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func oidcLogin(ctx context.Context, s *UsersStore, u *models.User, role string) (string, error) {
	given := "Given"
	res, err := s.ApplyOidcRoleSync(ctx, u.ID, OidcLoginProfile{LastLogin: time.Now(), FirstName: &given}, role,
		AuditEntry{Event: "oidc_role_sync_refused", ActorUserID: u.ID})
	return res.Role, err
}

func refusedAudits(t *testing.T, d *database.DB, id string) int {
	t.Helper()
	var n int
	if err := d.RawQueryRow(context.Background(),
		`SELECT COUNT(*) FROM audit_logs WHERE event = 'oidc_role_sync_refused' AND target_user_id = $1 AND success = false`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestOidcRoleSyncKeepsLastSuperadminAndRecordsLogin(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	s := NewUsersStore(d)
	super := seedUser(t, s, "superadmin", true)
	seedUser(t, s, "admin", true)

	role, err := oidcLogin(ctx, s, super, "admin")
	if !errors.Is(err, ErrLastSuperadmin) || role != "superadmin" {
		t.Fatalf("demote last superadmin: role=%q err=%v, want superadmin ErrLastSuperadmin", role, err)
	}
	got, err := s.GetByID(ctx, super.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Role != "superadmin" || got.LastLogin == nil || got.FirstName == nil || *got.FirstName != "Given" {
		t.Fatalf("stored row = role %q last_login %v first_name %v; want role kept and login recorded", got.Role, got.LastLogin, got.FirstName)
	}
	if n := refusedAudits(t, d, super.ID); n != 1 {
		t.Fatalf("refusal audit rows = %d, want 1", n)
	}
}

func TestOidcRoleSyncKeepsLastAdminWithoutSuperadmin(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	s := NewUsersStore(d)
	admin := seedUser(t, s, "admin", true)
	seedUser(t, s, "superadmin", false)

	role, err := oidcLogin(ctx, s, admin, "user")
	if !errors.Is(err, ErrLastAdmin) || role != "admin" {
		t.Fatalf("demote last admin: role=%q err=%v, want admin ErrLastAdmin", role, err)
	}
	if got, _ := s.GetByID(ctx, admin.ID); got == nil || got.Role != "admin" {
		t.Fatalf("refused demotion was applied: %+v", got)
	}
	if n := refusedAudits(t, d, admin.ID); n != 1 {
		t.Fatalf("refusal audit rows = %d, want 1", n)
	}
}

func TestOidcRoleSyncAppliesWhenAnotherAdministratorRemains(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	s := NewUsersStore(d)
	a := seedUser(t, s, "superadmin", true)
	seedUser(t, s, "superadmin", true)
	plain := seedUser(t, s, "user", true)

	if role, err := oidcLogin(ctx, s, a, "user"); err != nil || role != "user" {
		t.Fatalf("demote with a spare superadmin: role=%q err=%v, want user nil", role, err)
	}
	if role, err := oidcLogin(ctx, s, plain, "admin"); err != nil || role != "admin" {
		t.Fatalf("promote: role=%q err=%v, want admin nil", role, err)
	}
	for _, id := range []string{a.ID, plain.ID} {
		if n := refusedAudits(t, d, id); n != 0 {
			t.Fatalf("refusal audit rows for applied sync = %d, want 0", n)
		}
	}
	if got, _ := s.GetByID(ctx, a.ID); got == nil || got.Role != "user" {
		t.Fatalf("demotion not stored: %+v", got)
	}
}

func TestOidcRoleSyncConcurrentDemotionsKeepOneSuperadmin(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	s := NewUsersStore(d)
	for range 25 {
		if _, err := d.Exec(ctx, `UPDATE users SET is_active = false`); err != nil {
			t.Fatal(err)
		}
		a := seedUser(t, s, "superadmin", true)
		b := seedUser(t, s, "superadmin", true)
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, u := range []*models.User{a, b} {
			wg.Add(1)
			go func(i int, u *models.User) {
				defer wg.Done()
				_, errs[i] = oidcLogin(ctx, s, u, "user")
			}(i, u)
		}
		wg.Wait()
		assertOneSucceeded(t, errs, ErrLastSuperadmin)
		if n, _ := s.CountSuperadmins(ctx); n != 1 {
			t.Fatalf("active superadmins = %d, want 1", n)
		}
	}
}

func TestOidcRoleSyncLeavesInactiveUserUnchanged(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	s := NewUsersStore(d)
	seedUser(t, s, "superadmin", true)
	inactive := seedUser(t, s, "superadmin", false)

	res, err := s.ApplyOidcRoleSync(ctx, inactive.ID, OidcLoginProfile{LastLogin: time.Now()}, "user", AuditEntry{Event: "oidc_role_sync_refused"})
	if err != nil || res.IsActive || res.Role != "superadmin" {
		t.Fatalf("inactive user: %+v %v, want stored superadmin, inactive, nil", res, err)
	}
	got, err := s.GetByID(ctx, inactive.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Role != "superadmin" || got.LastLogin != nil {
		t.Fatalf("inactive user was written: role %q last_login %v", got.Role, got.LastLogin)
	}
}

func TestOidcRoleSyncAuditMetadataCannotBeOverridden(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	s := NewUsersStore(d)
	super := seedUser(t, s, "superadmin", true)
	refused := AuditEntry{Event: "oidc_role_sync_refused", Metadata: map[string]any{"stored_role": "forged", "mapped_role": "forged", "reason": "forged", "extra": "kept"}}
	if _, err := s.ApplyOidcRoleSync(ctx, super.ID, OidcLoginProfile{LastLogin: time.Now()}, "user", refused); !errors.Is(err, ErrLastSuperadmin) {
		t.Fatalf("err = %v, want ErrLastSuperadmin", err)
	}
	var details string
	if err := d.RawQueryRow(ctx, `SELECT details FROM audit_logs WHERE event = 'oidc_role_sync_refused' AND target_user_id = $1`, super.ID).Scan(&details); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"stored_role":"superadmin"`, `"mapped_role":"user"`, `"reason":"` + ErrLastSuperadmin.Error() + `"`, `"extra":"kept"`} {
		if !strings.Contains(details, want) {
			t.Fatalf("details %s missing %s", details, want)
		}
	}
}
