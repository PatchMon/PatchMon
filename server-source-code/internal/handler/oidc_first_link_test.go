package handler

import (
	"context"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/auth/oidc"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestFirstSsoSignInNeverTakesOverAnAccountWithItsOwnCredential(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	users := store.NewUsersStore(d)
	oh := &OidcHandler{cfg: &config.Config{}, users: users, entries: map[string]*oidcContextEntry{"": {
		resolved: &config.ResolvedOidcConfig{IssuerURL: testIssuer, AutoCreateUsers: true, DefaultRole: "user",
			SyncRoles: true, AdminGroup: "admins"},
		configuredValid: true, expiresAt: time.Now().Add(time.Hour)}}}
	hash := "$2a$12$abcdefghijklmnopqrstuuJ3s4l3a9C1y8h3h0u7v1Z0hXJr8m0T6"
	tfa := true

	create := func(username, email string, password bool, twoFactor bool) *models.User {
		t.Helper()
		u := &models.User{Username: username, Email: email, Role: "user", IsActive: true}
		if password {
			u.PasswordHash = &hash
		}
		if err := users.Create(ctx, u); err != nil {
			t.Fatal(err)
		}
		if twoFactor {
			if _, err := d.Exec(ctx, `UPDATE users SET tfa_enabled = $2 WHERE id = $1`, u.ID, tfa); err != nil {
				t.Fatal(err)
			}
		}
		return u
	}
	signIn := func(sub, email string) (*models.User, string) {
		return oh.resolveOidcUser(ctx, &oidc.UserInfo{Issuer: testIssuer, Sub: sub, Email: email, EmailVerified: true,
			PreferredUsername: sub, Groups: []string{"admins"}})
	}
	unlinked := func(u *models.User) {
		t.Helper()
		after, err := users.GetByID(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		if after.OidcSub != nil || after.OidcProvider != nil || after.Role != u.Role {
			t.Errorf("%s: oidc_sub=%v provider=%v role=%s after a refused sign-in", u.Username, after.OidcSub, after.OidcProvider, after.Role)
		}
		var n int
		if err := d.RawQueryRow(ctx, `SELECT count(*) FROM users WHERE LOWER(email) = LOWER($1)`, after.Email).Scan(&n); err != nil || n != 1 {
			t.Errorf("%s: %d accounts with its email, want 1 (%v)", u.Username, n, err)
		}
	}

	t.Run("an account whose email was set to someone else's", func(t *testing.T) {
		mallory := create("mallory", "mallory@example.com", true, false)
		if rec := putProfile(&AuthHandler{users: users, cfg: &config.Config{}}, mallory.ID, map[string]any{"email": "ceo@corp.test"}); rec.Code != 200 {
			t.Fatalf("profile email change: %d %s", rec.Code, rec.Body.String())
		}
		mallory.Email = "ceo@corp.test"
		got, fail := signIn("ceo-sub", "ceo@corp.test")
		if got != nil || fail != oidcFirstLinkRefusedURL {
			t.Fatalf("got %v, %q; want a refusal", got, fail)
		}
		unlinked(mallory)
	})

	t.Run("a password account", func(t *testing.T) {
		u := create("pw", "pw@corp.test", true, false)
		if got, fail := signIn("pw-sub", "PW@corp.test"); got != nil || fail != oidcFirstLinkRefusedURL {
			t.Fatalf("got %v, %q", got, fail)
		}
		unlinked(u)
	})

	t.Run("a two-factor account without a password", func(t *testing.T) {
		u := create("totp", "totp@corp.test", false, true)
		if got, fail := signIn("totp-sub", "totp@corp.test"); got != nil || fail != oidcFirstLinkRefusedURL {
			t.Fatalf("got %v, %q", got, fail)
		}
		unlinked(u)
	})

	t.Run("an account with no credential of its own still links", func(t *testing.T) {
		u := create("nocred", "nocred@corp.test", false, false)
		got, fail := signIn("nocred-sub", "nocred@corp.test")
		if got == nil || got.ID != u.ID || fail != "" {
			t.Fatalf("got %v, %q", got, fail)
		}
		after, _ := users.GetByID(ctx, u.ID)
		if after.OidcSub == nil || *after.OidcSub != "nocred-sub" {
			t.Fatalf("not linked: %v", after.OidcSub)
		}
	})

	t.Run("an account already linked to the subject keeps signing in", func(t *testing.T) {
		u := &models.User{Username: "linked", Email: "linked@corp.test", Role: "user", IsActive: true, PasswordHash: &hash}
		if err := users.CreateOidcUser(ctx, u, "linked-sub", testIssuer, nil); err != nil {
			t.Fatal(err)
		}
		if got, fail := signIn("linked-sub", "linked@corp.test"); got == nil || got.ID != u.ID || fail != "" {
			t.Fatalf("got %v, %q", got, fail)
		}
	})

	t.Run("a new email is still auto-created", func(t *testing.T) {
		if got, fail := signIn("fresh-sub", "fresh@corp.test"); got == nil || fail != "" {
			t.Fatalf("got %v, %q", got, fail)
		}
	})
}

func TestHasOwnCredential(t *testing.T) {
	hash := "x"
	for _, tc := range []struct {
		name string
		u    models.User
		want bool
	}{
		{"password", models.User{PasswordHash: &hash}, true},
		{"two-factor", models.User{TfaEnabled: true}, true},
		{"neither", models.User{}, false},
	} {
		if got := hasOwnCredential(&tc.u); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}
