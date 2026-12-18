package store

import (
	"context"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestStaleSettingsWriteKeepsTheWayInColumns(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	policy := func(_ context.Context, s *models.Settings) SignInPolicy {
		sso := s.OidcEnabled && s.OidcIssuerURL != nil
		return SignInPolicy{Applies: true, LocalAuthOff: sso && s.OidcDisableLocalAuth, SSOUsable: sso, SSOMatches: func(string) bool { return true }}
	}
	settings := NewSettingsStore(d).WithSignInPolicy(policy)
	users := NewUsersStore(d).WithSignInPolicy(policy)
	owner := seedUser(t, users, "superadmin", true)
	ssoAdmin := seedUser(t, users, "superadmin", true)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := d.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE users SET password_hash = 'x' WHERE id = $1`, owner.ID)
	exec(`UPDATE users SET oidc_sub = 'idp|s', oidc_provider = 'https://idp.example.test' WHERE id = $1`, ssoAdmin.ID)
	exec(`UPDATE settings SET oidc_enabled = true, oidc_issuer_url = 'https://idp.example.test', oidc_client_id = 'pm', oidc_client_secret = 's',
		oidc_redirect_uri = 'https://acme.example.test/cb', oidc_disable_local_auth = true`)

	stale, err := settings.GetFirst(ctx)
	if err != nil {
		t.Fatal(err)
	}

	fresh, err := settings.GetFirst(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fresh.OidcDisableLocalAuth = false
	if err := settings.UpdateOidcKeepingWayIn(ctx, fresh); err != nil {
		t.Fatal(err)
	}
	role := "admin"
	if _, _, err := users.ApplyAdminEdit(ctx, ssoAdmin.ID, AdminEditExpect{Role: "superadmin", IsActive: true}, CallerExpect{ID: owner.ID, Role: "superadmin"}, AdminUserChanges{Role: &role}); err != nil {
		t.Fatal(err)
	}
	if err := settings.SetPortalSigninEnabled(ctx, fresh.ID, false, AuditEntry{Event: "portal_signin_setting_changed", ActorUserID: owner.ID}); err != nil {
		t.Fatal(err)
	}

	latest := "9.9.9"
	stale.LatestVersion = &latest
	if err := settings.Update(ctx, stale); err != nil {
		t.Fatal(err)
	}
	after, err := settings.GetFirst(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after.OidcDisableLocalAuth || after.PortalSigninEnabled {
		t.Fatalf("stale write undid a guarded change: disable_local_auth=%v portal_signin_enabled=%v", after.OidcDisableLocalAuth, after.PortalSigninEnabled)
	}
	if after.LatestVersion == nil || *after.LatestVersion != latest {
		t.Fatalf("stale write lost its own column: %v", after.LatestVersion)
	}
}
