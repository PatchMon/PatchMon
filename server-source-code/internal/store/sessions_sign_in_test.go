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
		if _, err := sessions.SignIn(ctx, u, uuid.NewString(), "", "", "", "", time.Now().Add(time.Hour)); err != nil {
			t.Fatalf("unchanged: %v", err)
		}
		f.exec(sql, f.user.ID)
		if s, err := sessions.SignIn(ctx, u, uuid.NewString(), "", "", "", "", time.Now().Add(time.Hour)); !errors.Is(err, ErrSignInChanged) || s != nil {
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
	if _, err := NewSessionsStore(f.d).SignIn(ctx, u, uuid.NewString(), "", "", "", "", time.Now().Add(time.Hour)); err != nil {
		t.Error(err)
	}
}
