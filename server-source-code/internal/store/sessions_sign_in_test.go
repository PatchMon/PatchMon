package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestSignInNeedsWhatWasChecked(t *testing.T) {
	ctx := context.Background()
	for name, sql := range map[string]string{
		"password changed": `UPDATE users SET password_hash = 'x' WHERE id = $1`,
		"2FA turned off":   `UPDATE users SET tfa_enabled = false WHERE id = $1`,
		"2FA replaced":     `UPDATE users SET tfa_secret = 'other' WHERE id = $1`,
		"SSO removed":      `UPDATE users SET oidc_sub = NULL WHERE id = $1`,
		"another Discord":  `UPDATE users SET discord_id = 'e' WHERE id = $1`,
		"portal removed":   `UPDATE users SET portal_subject = NULL WHERE id = $1`,
		"deactivated":      `UPDATE users SET is_active = false WHERE id = $1`,
		"deleted":          `DELETE FROM users WHERE id = $1`,
	} {
		f := newLinkFixture(t)
		f.exec(`UPDATE users SET tfa_enabled = true, tfa_secret = 's', oidc_sub = 'a', discord_id = 'd', portal_subject = 'contact:1' WHERE id = $1`, f.user.ID)
		u, err := f.users.GetByID(ctx, f.user.ID)
		if err != nil {
			t.Fatal(err)
		}
		sessions := NewSessionsStore(f.d)
		if _, err := sessions.SignIn(ctx, u, NewSession{RefreshToken: uuid.NewString(), ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
			t.Fatalf("unchanged: %v", err)
		}
		f.exec(sql, f.user.ID)
		if s, err := sessions.SignIn(ctx, u, NewSession{RefreshToken: uuid.NewString(), ExpiresAt: time.Now().Add(time.Hour)}); !errors.Is(err, ErrSignInChanged) || s != nil {
			t.Errorf("%s: %+v, %v", name, s, err)
		}
	}
}
func TestStartingTwoFactorSetUpDoesNotStopASignIn(t *testing.T) {
	ctx := context.Background()
	f := newLinkFixture(t)
	u, err := f.users.GetByID(ctx, f.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE users SET tfa_secret = 's' WHERE id = $1`, f.user.ID)
	if _, err := NewSessionsStore(f.d).SignIn(ctx, u, NewSession{RefreshToken: uuid.NewString(), ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Error(err)
	}
}

func TestSignInReturnsTheRoleUnderTheLock(t *testing.T) {
	ctx := context.Background()
	f := newLinkFixture(t)
	u, err := f.users.GetByID(ctx, f.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE users SET role = 'user', tfa_enrolment_required = true, password_change_required = true WHERE id = $1`, f.user.ID)
	sessions := NewSessionsStore(f.d)
	if _, err := sessions.SignIn(ctx, u, NewSession{RefreshToken: uuid.NewString(), ExpiresAt: time.Now().Add(time.Hour), OnlyRole: "admin"}); !errors.Is(err, ErrSignInChanged) || u.Role != "admin" {
		t.Errorf("a sign-in only for the old role: %v, role %s", err, u.Role)
	}
	if _, err := sessions.SignIn(ctx, u, NewSession{RefreshToken: uuid.NewString(), ExpiresAt: time.Now().Add(time.Hour)}); err != nil || u.Role != "user" || !u.TfaEnrolmentRequired || !u.PasswordChangeRequired {
		t.Errorf("%v, user %+v", err, u)
	}
}

func TestATrustedDeviceThatCannotBeSavedDoesNotStopTheSignIn(t *testing.T) {
	ctx := context.Background()
	f := newLinkFixture(t)
	u, err := f.users.GetByID(ctx, f.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	sessions := NewSessionsStore(f.d)
	for i, fails := range []bool{false, true} {
		out, err := sessions.SignIn(ctx, u, NewSession{RefreshToken: uuid.NewString(), ExpiresAt: time.Now().Add(time.Hour),
			TrustDevice: &CreateTrustedDeviceParams{UserID: u.ID, TokenHash: "same", ExpiresAt: time.Now().Add(time.Hour)}})
		if err != nil || (out.TrustErr != nil) != fails {
			t.Fatalf("sign-in %d: %+v, %v", i, out, err)
		}
		if n := f.count(`SELECT COUNT(*) FROM user_sessions WHERE id = $1 AND NOT is_revoked`, out.Session.ID); n != 1 {
			t.Errorf("sign-in %d left %d sessions", i, n)
		}
	}
	if n := f.count(`SELECT COUNT(*) FROM user_trusted_devices WHERE user_id = $1`, u.ID); n != 1 {
		t.Errorf("%d devices", n)
	}
}
