package handler

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

func TestDiscordTwoFactorFollowsTheLocalAuthPolicy(t *testing.T) {
	for name, tc := range map[string]struct {
		policy fixedLocalAuthPolicy
		want   int
	}{
		"local auth on":       {fixedLocalAuthPolicy{}, http.StatusOK},
		"local auth disabled": {fixedLocalAuthPolicy{disabled: true}, http.StatusForbidden},
		"SSO outage fallback": {fixedLocalAuthPolicy{fallback: "discovery returned HTTP 503"}, http.StatusForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSSOFallbackFixture(t, 1000)
			f.h.WithLocalAuthPolicy(fixedLocalAuthPolicy{})
			u, err := f.h.users.GetByUsernameOrEmail(context.Background(), f.superTFA)
			if err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/discord/callback", nil)
			req.Header.Set("X-Forwarded-Proto", "https")
			f.h.CompleteDiscordLogin(rec, req, u, "")
			var pending *http.Cookie
			for _, c := range rec.Result().Cookies() {
				if c.Name == "__Host-"+pendingTfaCookie {
					pending = c
				}
			}
			if pending == nil || !pending.Secure {
				t.Fatalf("cookie %+v, location %q", pending, rec.Header().Get("Location"))
			}

			f.h.WithLocalAuthPolicy(tc.policy)
			code, err := totp.GenerateCode(f.tfaSecret, time.Now().UTC())
			if err != nil {
				t.Fatal(err)
			}
			req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/verify-tfa", strings.NewReader(`{"token":"`+code+`"}`))
			req.Header.Set("X-Forwarded-Proto", "https")
			req.AddCookie(pending)
			rec = httptest.NewRecorder()
			f.h.VerifyTfa(rec, req)
			if rec.Code != tc.want || hasCookie(rec, "token") != (tc.want == http.StatusOK) {
				t.Errorf("%d %s, want %d", rec.Code, rec.Body, tc.want)
			}
			if logged := strings.Contains(f.logs.String(), "login succeeded") && strings.Contains(f.logs.String(), "method=discord"); tc.want == http.StatusOK && !logged {
				t.Errorf("logs:\n%s", f.logs)
			}
		})
	}
}

func TestDiscordTwoFactorNeedsTheTicketStore(t *testing.T) {
	logs := &bytes.Buffer{}
	h := &AuthHandler{cfg: &config.Config{}, log: slog.New(slog.NewTextHandler(logs, nil))}
	rec := httptest.NewRecorder()
	h.CompleteDiscordLogin(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/discord/callback", nil), &models.User{ID: "u1", TfaEnabled: true}, "")
	if rec.Header().Get("Location") != "/login?error=Unable+to+start+two-factor+verification" || len(rec.Result().Cookies()) != 0 {
		t.Errorf("%d %q %v", rec.Code, rec.Header().Get("Location"), rec.Result().Cookies())
	}
}

func TestLoginEventNamesTheMethod(t *testing.T) {
	h := &AuthHandler{}
	r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/verify-tfa", nil)
	for method, message := range map[string]string{
		"":        "User ana logged in successfully.",
		"discord": "User ana logged in via Discord.",
		"oidc":    "User ana logged in via OIDC.",
		"portal":  "User ana logged in via the client portal.",
	} {
		ev := h.loginEvent(r, &models.User{ID: "u1", Username: "ana", Role: "user"}, method)
		got, has := ev.Metadata["method"]
		if ev.Type != "user_login" || ev.Message != message || has != (method != "") || (has && got != method) {
			t.Errorf("%q: %+v", method, ev)
		}
	}
}
