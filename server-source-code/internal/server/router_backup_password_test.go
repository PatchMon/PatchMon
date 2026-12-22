package server

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/pquerna/otp/totp"
	goredis "github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

const backupPassword = "Router-Test-Pass-9!"

type backupPasswordRig struct {
	t   *testing.T
	cfg *config.Config
	dbs map[string]*database.DB
	h   http.Handler
}

func newBackupPasswordRig(t *testing.T, portalURL string, slugs ...string) *backupPasswordRig {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENV_FILE", "/nonexistent")
	t.Setenv("DATABASE_URL", pgtest.URL(t))
	t.Setenv("JWT_SECRET", "router-test-secret-0123456789abcdef")
	t.Setenv("AI_ENCRYPTION_KEY", "router-test-encryption-key-0123456")
	t.Setenv("APP_ENV", "development")
	t.Setenv("CORS_ORIGIN", "http://example.com")
	t.Setenv("PORTAL_HANDOFF_PUBLIC_KEYS", "k1="+base64.RawURLEncoding.EncodeToString(pub))
	t.Setenv("PORTAL_HANDOFF_ISSUER", portalURL)
	t.Setenv("PORTAL_HANDOFF_URL", portalURL+"/patchmon/sign-in")
	for _, k := range []string{"OIDC_ISSUER_URL", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET", "OIDC_REDIRECT_URI", "OIDC_SCOPES", "OIDC_ENABLED", "OIDC_DISABLE_LOCAL_AUTH"} {
		t.Setenv(k, "")
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	r := &backupPasswordRig{t: t, cfg: cfg, dbs: map[string]*database.DB{}}
	var entries []*hostctx.Entry
	for _, slug := range slugs {
		host := slug + ".example.test"
		r.dbs[host] = pgtest.OpenEmpty(t)
		entries = append(entries, &hostctx.Entry{ID: slug, Slug: slug, Host: host, DatabaseURL: "postgresql://u:p@127.0.0.1:1/" + slug})
	}
	def := pgtest.OpenEmpty(t)
	r.dbs[""] = def
	reg := hostctxtest.Registry(t, entries...)
	r.h = NewRouter(context.Background(), cfg, def, rdb, nil, nil, nil, reg, hostctxtest.PoolCache(reg, r.dbs), nil, nil, nil, nil, nil)
	return r
}

func (r *backupPasswordRig) portalUser(host, name, tfaSecret string) *models.User {
	r.t.Helper()
	ctx, d := context.Background(), r.dbs[host]
	users := store.NewUsersStore(d)
	u := &models.User{ID: uuid.NewString(), Username: name, Email: name + ".person@example.test", Role: "superadmin", IsActive: true}
	if err := users.Create(ctx, u); err != nil {
		r.t.Fatal(err)
	}
	if _, err := d.Exec(ctx, `UPDATE users SET portal_subject = $1 WHERE id = $2`, "contact:"+name, u.ID); err != nil {
		r.t.Fatal(err)
	}
	if tfaSecret != "" {
		codes := "[]"
		if err := users.UpdateTfaSecret(ctx, u.ID, &tfaSecret); err != nil {
			r.t.Fatal(err)
		}
		if err := users.UpdateTfaEnabledRevoking(ctx, u.ID, &codes, store.AccessRevocation{}); err != nil {
			r.t.Fatal(err)
		}
	}
	return u
}

func (r *backupPasswordRig) session(host string, u *models.User) string {
	r.t.Helper()
	sess, err := store.NewSessionsStore(r.dbs[host]).Create(context.Background(), u.ID, uuid.NewString(), uuid.NewString(), "192.0.2.10", "test", "", "", time.Now().Add(time.Hour), false, nil)
	if err != nil {
		r.t.Fatal(err)
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub": u.ID, "role": u.Role, "typ": "access", "sessionId": sess.ID, "jti": uuid.NewString(),
		"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
	}).SignedString([]byte(r.cfg.JWTSecret))
	if err != nil {
		r.t.Fatal(err)
	}
	return token
}

func (r *backupPasswordRig) call(host, method, path, token string, body any, want int) map[string]any {
	r.t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		r.t.Fatal(err)
	}
	req := httptest.NewRequest(method, path, strings.NewReader(string(b)))
	req.RemoteAddr = "192.0.2.10:1234"
	req.Header.Set("Content-Type", "application/json")
	if host != "" {
		req.Header.Set("X-Forwarded-Host", host)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	r.h.ServeHTTP(rec, req)
	if rec.Code != want {
		r.t.Fatalf("%s %s: %d %s, want %d", method, path, rec.Code, rec.Body.String(), want)
	}
	out := map[string]any{}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		r.t.Fatalf("%s %s: %v", method, path, err)
	}
	return out
}

func (r *backupPasswordRig) reminder(host, token string) bool {
	r.t.Helper()
	user, _ := r.call(host, http.MethodGet, "/api/v1/auth/profile", token, nil, http.StatusOK)["user"].(map[string]any)
	shown, ok := user["show_backup_password_reminder"].(bool)
	if !ok {
		r.t.Fatalf("no show_backup_password_reminder in %v", user)
	}
	return shown
}

func TestRouterBackupPasswordWorksWithThePortalUnreachable(t *testing.T) {
	const host = "acme.example.test"
	for _, portal := range []string{"refuses connections", "counts connections"} {
		for _, twoFactor := range []bool{false, true} {
			name := portal + ", no 2FA"
			if twoFactor {
				name = portal + ", 2FA"
			}
			t.Run(name, func(t *testing.T) {
				var hits atomic.Int64
				srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
				if portal == "refuses connections" {
					srv.Close()
				} else {
					defer srv.Close()
				}
				r := newBackupPasswordRig(t, srv.URL, "acme")
				secret := ""
				if twoFactor {
					var err error
					if secret, _, err = util.GenerateTOTPSecret("PatchMon", "test"); err != nil {
						t.Fatal(err)
					}
				}
				code := func(at time.Time) string {
					c, err := totp.GenerateCode(secret, at.UTC())
					if err != nil {
						t.Fatal(err)
					}
					return c
				}
				u := r.portalUser(host, "owner", secret)
				session := r.session(host, u)
				if !r.reminder(host, session) {
					t.Fatal("reminder not shown before the password is set")
				}
				set := map[string]string{"newPassword": backupPassword}
				if twoFactor {
					set["token"] = code(time.Now())
				}
				r.call(host, http.MethodPut, "/api/v1/auth/change-password", session, set, http.StatusOK)
				if r.reminder(host, session) {
					t.Fatal("reminder still shown after the password is set")
				}

				if cfg := r.call(host, http.MethodGet, "/api/v1/auth/oidc/config", "", nil, http.StatusOK); cfg["disableLocalAuth"] != false {
					t.Fatalf("sign-in page would hide the password form: %v", cfg)
				}
				if cfg := r.call(host, http.MethodGet, "/api/v1/auth/portal/config", "", nil, http.StatusOK); cfg["setupViaPortal"] != false {
					t.Fatalf("sign-in page would hide the password form: %v", cfg)
				}
				r.call(host, http.MethodGet, "/api/v1/settings/login-settings", "", nil, http.StatusOK)

				step := 30 * time.Second
				for _, identifier := range []string{u.Email, strings.ToUpper(u.Email), u.Username} {
					res := r.call(host, http.MethodPost, "/api/v1/auth/login", "", map[string]string{"username": identifier, "password": backupPassword}, http.StatusOK)
					if !twoFactor {
						if res["token"] == nil || res["token"] == "" {
							t.Fatalf("%s: no token: %v", identifier, res)
						}
						r.call(host, http.MethodGet, "/api/v1/auth/profile", res["token"].(string), nil, http.StatusOK)
						continue
					}
					if res["requiresTfa"] != true || res["token"] != nil {
						t.Fatalf("%s: %v", identifier, res)
					}
					if identifier == u.Username {
						continue
					}
					res = r.call(host, http.MethodPost, "/api/v1/auth/verify-tfa", "", map[string]any{"username": identifier, "token": code(time.Now().Add(step)), "tfa_ticket": res["tfaTicket"]}, http.StatusOK)
					if res["token"] == nil || res["token"] == "" {
						t.Fatalf("%s: no token after 2FA: %v", identifier, res)
					}
					step += 30 * time.Second
				}
				if n := hits.Load(); n != 0 {
					t.Fatalf("%d requests reached the client portal", n)
				}
			})
		}
	}
}

func TestRouterBackupPasswordReminderPerContext(t *testing.T) {
	const acme, beta = "acme.example.test", "beta.example.test"
	r := newBackupPasswordRig(t, "http://127.0.0.1:1", "acme", "beta")
	enc, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	secret, err := enc.Encrypt("s3cret")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.dbs[beta].Exec(context.Background(), `UPDATE settings SET oidc_enabled = true, oidc_disable_local_auth = true, oidc_issuer_url = 'https://idp.example.invalid',
		oidc_client_id = 'patchmon', oidc_client_secret = $1, oidc_redirect_uri = 'https://beta.example.test/api/v1/auth/oidc/callback'`, secret); err != nil {
		t.Fatal(err)
	}
	owner, other := r.portalUser(acme, "owner", ""), r.portalUser(acme, "other", "")
	betaOwner, local := r.portalUser(beta, "owner", ""), r.portalUser("", "owner", "")
	ownerSession, otherSession := r.session(acme, owner), r.session(acme, other)

	if !r.reminder(acme, ownerSession) || !r.reminder(acme, otherSession) {
		t.Fatal("not shown where password sign-in is on")
	}
	if r.reminder(beta, r.session(beta, betaOwner)) {
		t.Fatal("shown where password sign-in is off")
	}
	if r.reminder("", r.session("", local)) {
		t.Fatal("shown without a context")
	}

	r.call(acme, http.MethodPatch, "/api/v1/user/preferences", ownerSession, map[string]any{"ui_style": "classic"}, http.StatusOK)
	r.call(acme, http.MethodPatch, "/api/v1/user/preferences", ownerSession, map[string]any{"backup_password_reminder_dismissed": true}, http.StatusOK)
	r.call(acme, http.MethodPatch, "/api/v1/user/preferences", ownerSession, map[string]any{"reduce_motion": true}, http.StatusOK)
	if r.reminder(acme, ownerSession) || r.reminder(acme, r.session(acme, owner)) {
		t.Fatal("shown again after it was dismissed")
	}
	prefs := r.call(acme, http.MethodGet, "/api/v1/user/preferences", ownerSession, nil, http.StatusOK)
	if prefs["ui_style"] != "classic" || prefs["reduce_motion"] != true {
		t.Fatalf("dismissal lost other preferences: %v", prefs)
	}
	if !r.reminder(acme, otherSession) {
		t.Fatal("one user's dismissal hid it for another")
	}
}
