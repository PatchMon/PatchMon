package handler

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/internal/auth/portalhandoff"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

const (
	portalTestIssuer = "https://portal.example.test"
	portalTestURL    = "https://portal.example.test/patchmon/handoff"
	portalTestSlug   = "acme"
	portalTestHost   = "acme.cloud.example.test"
)

type portalFixture struct {
	t      *testing.T
	ctx    context.Context
	d      *database.DB
	mr     *miniredis.Miniredis
	users  *store.UsersStore
	auth   *AuthHandler
	ph     *PortalHandoffHandler
	oh     *OidcHandler
	priv   ed25519.PrivateKey
	secret string
	enc    *util.Encryption
	seq    int
	mu     sync.Mutex
}

func newPortalFixture(t *testing.T) *portalFixture {
	t.Helper()
	d := pgtest.OpenEmpty(t)
	users := store.NewUsersStore(d)
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	rr := &hostctx.RedisResolver{Default: rdb}
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		JWTSecret:               "portal-handoff-test-secret-0123456789",
		PortalHandoffPublicKeys: "k1=" + base64.RawURLEncoding.EncodeToString(pub),
		PortalHandoffIssuer:     portalTestIssuer,
		PortalHandoffURL:        portalTestURL,
	}
	auth := &AuthHandler{cfg: cfg, users: users, sessions: store.NewSessionsStore(d), pendingLogin: store.NewPendingLoginStore(rr),
		loginLockout: store.NewLoginLockoutStore(rr, nil, 3, 15), tfaLockout: store.NewTfaLockoutStore(rr, nil, 3, 15), tfaReplay: store.NewTfaReplayStore(rr)}
	auth.WithAudit(store.NewAuditLogsStore(d))
	enc := testEncryption(t)
	users.WithSignInPolicy(SignInPolicy(cfg, enc)).WithFirstUserRule(FirstUserRule(cfg, true))
	ph := NewPortalHandoffHandler(cfg, nil, store.NewPortalHandoffStore(rr), store.NewOidcSessionStore(rr), users, store.NewSettingsStore(d).WithSignInPolicy(SignInPolicy(cfg, enc)), auth, nil)
	oh := (&OidcHandler{cfg: &config.Config{}, users: users, auth: auth, oidcStore: store.NewOidcSessionStore(rr), entries: map[string]*oidcContextEntry{}}).WithPortalHandoff(ph)
	secret, _, err := util.GenerateTOTPSecret("PatchMon", "test")
	if err != nil {
		t.Fatal(err)
	}
	ctx := hostctx.WithEntry(context.Background(), &hostctx.Entry{Slug: portalTestSlug, Host: portalTestHost})
	return &portalFixture{t: t, ctx: ctx, d: d, mr: mr, users: users, auth: auth, ph: ph, oh: oh, priv: priv, secret: secret, enc: enc}
}

func (f *portalFixture) redis() *redis.Client {
	rdb := redis.NewClient(&redis.Options{Addr: f.mr.Addr()})
	f.t.Cleanup(func() { _ = rdb.Close() })
	return rdb
}

func (f *portalFixture) encrypted(plaintext string) string {
	f.t.Helper()
	v, err := f.enc.Encrypt(plaintext)
	if err != nil {
		f.t.Fatal(err)
	}
	return v
}

func (f *portalFixture) create(username, email string, password, twoFactor, active bool) *models.User {
	f.t.Helper()
	u := &models.User{Username: username, Email: email, Role: "user", IsActive: active}
	if password {
		h := hardeningHash()
		u.PasswordHash = &h
	}
	if err := store.NewUsersStore(f.d).Create(f.ctx, u); err != nil {
		f.t.Fatal(err)
	}
	if twoFactor {
		codes := "[]"
		if err := f.users.UpdateTfaSecret(f.ctx, u.ID, &f.secret); err != nil {
			f.t.Fatal(err)
		}
		if err := f.users.UpdateTfaEnabledRevoking(f.ctx, u.ID, &codes, store.AccessRevocation{}); err != nil {
			f.t.Fatal(err)
		}
	}
	return u
}

func (f *portalFixture) bind(u *models.User, sub string) {
	f.t.Helper()
	if n, err := f.d.Exec(f.ctx, `UPDATE users SET portal_subject = $2 WHERE id = $1 AND portal_subject IS NULL`, u.ID, sub); err != nil || n != 1 {
		f.t.Fatalf("bind: %d %v", n, err)
	}
}

func (f *portalFixture) portalOff() {
	f.t.Helper()
	if _, err := f.d.Exec(f.ctx, `UPDATE settings SET portal_signin_enabled = false`); err != nil {
		f.t.Fatal(err)
	}
}

func (f *portalFixture) reload(id string) *models.User {
	f.t.Helper()
	u, err := f.users.GetByID(f.ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return u
}

// login runs GET /auth/portal/login and returns the state cookie.
func (f *portalFixture) login(ctx context.Context) *http.Cookie {
	f.t.Helper()
	rec := httptest.NewRecorder()
	f.ph.Login(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/portal/login", nil).WithContext(ctx))
	if rec.Code != http.StatusFound {
		f.t.Fatalf("login: %d %s", rec.Code, rec.Body.String())
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		f.t.Fatal(err)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name != portalStateCookie {
			continue
		}
		if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != portalCookiePath || c.Domain != "" || c.MaxAge != int(portalStateTTL.Seconds()) {
			f.t.Fatalf("state cookie attributes: %+v", c)
		}
		if loc.Scheme+"://"+loc.Host+loc.Path != portalTestURL || loc.Query().Get("ctx") != hostctx.EntryFromContext(ctx).Slug || loc.Query().Get("state") != c.Value {
			f.t.Fatalf("portal redirect %s", loc)
		}
		return c
	}
	f.t.Fatal("no state cookie")
	return nil
}

func (f *portalFixture) claims(sub, email, nonce string) portalhandoff.Claims {
	f.mu.Lock()
	f.seq++
	n := f.seq
	f.mu.Unlock()
	now := time.Now().Unix()
	return portalhandoff.Claims{Issuer: portalTestIssuer, Audience: portalTestSlug, Subject: sub, Email: email, GivenName: "Ada", FamilyName: "Lovelace",
		Nonce: nonce, ID: fmt.Sprintf("jti-%s-%06d", uuid.New().String()[:8], n), IssuedAt: now, Expiry: now + 60}
}

func (f *portalFixture) sign(c portalhandoff.Claims) string {
	f.t.Helper()
	h, err := json.Marshal(map[string]string{"alg": portalhandoff.Algorithm, "kid": "k1", "typ": portalhandoff.TokenType})
	if err != nil {
		f.t.Fatal(err)
	}
	p, err := json.Marshal(c)
	if err != nil {
		f.t.Fatal(err)
	}
	input := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(p)
	return input + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(f.priv, []byte(input)))
}

func (f *portalFixture) callback(ctx context.Context, cookie *http.Cookie, assertion string) *httptest.ResponseRecorder {
	b, _ := json.Marshal(map[string]string{"assertion": assertion})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/portal/callback", bytes.NewReader(b)).WithContext(ctx)
	req.RemoteAddr = "198.51.100.30:40000"
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	f.ph.Callback(rec, req)
	return rec
}

// handoff runs one full hand-off for the given claims; nonce is filled in from a fresh login.
func (f *portalFixture) handoff(c portalhandoff.Claims) *httptest.ResponseRecorder {
	f.t.Helper()
	cookie := f.login(f.ctx)
	c.Nonce = cookie.Value
	return f.callback(f.ctx, cookie, f.sign(c))
}

func (f *portalFixture) audit(event string) int {
	f.t.Helper()
	var n int
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if err := f.d.RawQueryRow(f.ctx, `SELECT count(*) FROM audit_logs WHERE event = $1`, event).Scan(&n); err != nil {
			f.t.Fatal(err)
		}
		if n > 0 {
			break
		}
	}
	return n
}

func (f *portalFixture) superadmins() int {
	f.t.Helper()
	var n int
	if err := f.d.RawQueryRow(f.ctx, `SELECT count(*) FROM users WHERE role = 'superadmin'`).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *portalFixture) userCount() int {
	f.t.Helper()
	n, err := f.users.Count(f.ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	return n
}

// portalSub is the portal's subject: contact id plus the first 22 characters of base64url(sha256(lower(trim(email)))).
func portalSub(id, email string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(email))))
	return "contact:" + id + "-" + base64.RawURLEncoding.EncodeToString(sum[:])[:22]
}

func pendingCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == oidcPendingLinkCookie && c.Value != "" {
			return c
		}
	}
	return nil
}

func signedIn(rec *httptest.ResponseRecorder) bool {
	return rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"redirect":"/?portal=success"`) && hasCookie(rec, "token") && hasCookie(rec, "refresh_token")
}

func portalStateCleared(rec *httptest.ResponseRecorder) bool {
	for _, c := range rec.Result().Cookies() {
		if c.Name == portalStateCookie && c.MaxAge < 0 {
			return true
		}
	}
	return false
}

func TestPortalHandoffIsOffWithoutEntryOrKeys(t *testing.T) {
	f := newPortalFixture(t)
	noEntry := context.Background()
	unconfigured := NewPortalHandoffHandler(&config.Config{JWTSecret: "x"}, nil, f.ph.handoff, f.ph.links, f.users, f.ph.settings, f.auth, nil)
	var nilHandler *PortalHandoffHandler
	cases := []struct {
		name string
		h    *PortalHandoffHandler
		ctx  context.Context
	}{
		{"no registry entry (header absent)", f.ph, noEntry},
		{"entry without a slug", f.ph, hostctx.WithEntry(context.Background(), &hostctx.Entry{Host: portalTestHost})},
		{"keys not configured", unconfigured, f.ctx},
		{"no redis, handler not built", nilHandler, f.ctx},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for name, serve := range map[string]http.HandlerFunc{"login": tc.h.Login, "callback": tc.h.Callback, "settings": tc.h.GetSettings, "update": tc.h.UpdateSettings} {
				rec := httptest.NewRecorder()
				serve(rec, httptest.NewRequest(http.MethodGet, "/", strings.NewReader(`{"assertion":"a.b.c"}`)).WithContext(tc.ctx))
				if rec.Code != http.StatusNotFound {
					t.Fatalf("%s: %d %s", name, rec.Code, rec.Body.String())
				}
			}
			rec := httptest.NewRecorder()
			tc.h.Config(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/portal/config", nil).WithContext(tc.ctx))
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"enabled":false`) || !strings.Contains(rec.Body.String(), `"setupViaPortal":false`) {
				t.Fatalf("config: %d %s", rec.Code, rec.Body.String())
			}
		})
	}
	if n := len(f.mr.Keys()); n != 0 {
		t.Fatalf("redis keys written while off: %d", n)
	}
}

func TestPortalHandoffSignIn(t *testing.T) {
	t.Run("config shows the button and first-run state", func(t *testing.T) {
		f := newPortalFixture(t)
		get := func() string {
			rec := httptest.NewRecorder()
			f.ph.Config(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/portal/config", nil).WithContext(f.ctx))
			return rec.Body.String()
		}
		if body := get(); !strings.Contains(body, `"enabled":true`) || !strings.Contains(body, `"setupViaPortal":true`) || !strings.Contains(body, `"buttonText":"Continue with your PatchMon account"`) {
			t.Fatalf("fresh: %s", body)
		}
		f.create("someone", "someone@example.test", true, false, true)
		if body := get(); !strings.Contains(body, `"setupViaPortal":false`) {
			t.Fatalf("after setup: %s", body)
		}
	})

	t.Run("state is stored per context and is single use", func(t *testing.T) {
		f := newPortalFixture(t)
		cookie := f.login(f.ctx)
		keys := f.mr.Keys()
		if len(keys) != 1 || !strings.HasPrefix(keys[0], "t:"+portalTestHost+":portal:state:") || strings.Contains(keys[0], cookie.Value) {
			t.Fatalf("state keys %v", keys)
		}
		if ttl := f.mr.TTL(keys[0]); ttl <= 0 || ttl > portalStateTTL {
			t.Fatalf("state ttl %v", ttl)
		}
		u := f.create("bound", "bound@example.test", true, false, true)
		f.bind(u, "contact:1")
		c := f.claims("contact:1", "bound@example.test", cookie.Value)
		if rec := f.callback(f.ctx, cookie, f.sign(c)); !signedIn(rec) || !portalStateCleared(rec) {
			t.Fatalf("first: %d %s", rec.Code, rec.Body.String())
		}
		c.ID += "-again"
		if rec := f.callback(f.ctx, cookie, f.sign(c)); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "expired") {
			t.Fatalf("state reused: %d %s", rec.Code, rec.Body.String())
		}
	})

	for minutes, want := range map[int]bool{16: true, 21: false} {
		t.Run(fmt.Sprintf("the portal answers after %d minutes", minutes), func(t *testing.T) {
			f := newPortalFixture(t)
			f.bind(f.create("bound", "bound@example.test", true, false, true), "contact:1")
			cookie := f.login(f.ctx)
			f.mr.FastForward(time.Duration(minutes) * time.Minute)
			rec := f.callback(f.ctx, cookie, f.sign(f.claims("contact:1", "bound@example.test", cookie.Value)))
			if signedIn(rec) != want || (!want && !strings.Contains(rec.Body.String(), "expired")) {
				t.Fatalf("%d %s", rec.Code, rec.Body.String())
			}
		})
	}

	t.Run("bound user signs in when the email matches, ASCII case ignored", func(t *testing.T) {
		f := newPortalFixture(t)
		u := f.create("bound", "Bound@Example.test", true, false, true)
		sub := portalSub("7", "bound@example.test")
		f.bind(u, sub)
		rec := f.handoff(f.claims(sub, "bound@example.test", ""))
		if !signedIn(rec) {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		if f.audit(auditEventPortalLogin) != 1 || f.reload(u.ID).LastLogin == nil {
			t.Fatal("login not recorded")
		}
	})

	t.Run("replayed assertion is refused", func(t *testing.T) {
		f := newPortalFixture(t)
		u := f.create("bound", "bound@example.test", false, false, true)
		f.bind(u, "contact:8")
		c := f.claims("contact:8", "bound@example.test", "")
		if rec := f.handoff(c); !signedIn(rec) {
			t.Fatalf("first: %d %s", rec.Code, rec.Body.String())
		}
		if rec := f.handoff(c); rec.Code != http.StatusUnauthorized || hasCookie(rec, "token") {
			t.Fatalf("replay: %d %s", rec.Code, rec.Body.String())
		}
		if f.audit(auditEventPortalLoginRefused) != 1 {
			t.Fatal("replay not audited")
		}
	})

	t.Run("nonce must equal this browser's state", func(t *testing.T) {
		f := newPortalFixture(t)
		u := f.create("bound", "bound@example.test", false, false, true)
		f.bind(u, "contact:9")
		attacker := f.login(f.ctx)
		victim := f.login(f.ctx)
		rec := f.callback(f.ctx, victim, f.sign(f.claims("contact:9", "bound@example.test", attacker.Value)))
		if rec.Code != http.StatusUnauthorized || hasCookie(rec, "token") {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("missing or unknown state cookie", func(t *testing.T) {
		f := newPortalFixture(t)
		u := f.create("bound", "bound@example.test", false, false, true)
		f.bind(u, "contact:10")
		issued := f.login(f.ctx)
		tok := f.sign(f.claims("contact:10", "bound@example.test", issued.Value))
		if rec := f.callback(f.ctx, nil, tok); rec.Code != http.StatusBadRequest || hasCookie(rec, "token") {
			t.Fatalf("missing: %d %s", rec.Code, rec.Body.String())
		}
		forged := &http.Cookie{Name: portalStateCookie, Value: "never-issued-by-this-context-000000000000"}
		if rec := f.callback(f.ctx, forged, f.sign(f.claims("contact:10", "bound@example.test", forged.Value))); rec.Code != http.StatusBadRequest || hasCookie(rec, "token") {
			t.Fatalf("unknown: %d %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("state issued by another context does not verify here", func(t *testing.T) {
		f := newPortalFixture(t)
		u := f.create("bound", "bound@example.test", false, false, true)
		f.bind(u, "contact:11")
		other := hostctx.WithEntry(context.Background(), &hostctx.Entry{Slug: "other", Host: "other.cloud.example.test"})
		cookie := f.login(other)
		c := f.claims("contact:11", "bound@example.test", cookie.Value)
		if rec := f.callback(f.ctx, cookie, f.sign(c)); rec.Code != http.StatusBadRequest {
			t.Fatalf("cross-context state: %d %s", rec.Code, rec.Body.String())
		}
		cookie = f.login(other)
		c = f.claims("contact:11", "bound@example.test", cookie.Value)
		if rec := f.callback(other, cookie, f.sign(c)); rec.Code != http.StatusUnauthorized {
			t.Fatalf("assertion for %s used at other: %d %s", portalTestSlug, rec.Code, rec.Body.String())
		}
	})

	t.Run("email match without own credential is bound at once", func(t *testing.T) {
		f := newPortalFixture(t)
		u := f.create("nocred", "NoCred@Example.test", false, false, true)
		rec := f.handoff(f.claims("contact:20", "nocred@example.test", ""))
		if !signedIn(rec) {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		if got := f.reload(u.ID).PortalSubject; got == nil || *got != "contact:20" {
			t.Fatalf("subject %v", got)
		}
		if f.audit(auditEventPortalLinked) != 1 {
			t.Fatal("link not audited")
		}
	})

	t.Run("email match with a password needs the owner's confirmation", func(t *testing.T) {
		f := newPortalFixture(t)
		u := f.create("owner", "owner@example.test", true, false, true)
		rec := f.handoff(f.claims("contact:21", "owner@example.test", ""))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"confirmLink":true`) || hasCookie(rec, "token") {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		if f.reload(u.ID).PortalSubject != nil {
			t.Fatal("bound before confirmation")
		}
		var pending *http.Cookie
		for _, c := range rec.Result().Cookies() {
			if c.Name == oidcPendingLinkCookie && c.Value != "" {
				pending = c
			}
		}
		if pending == nil {
			t.Fatal("no pending-link cookie")
		}
		get := httptest.NewRecorder()
		greq := httptest.NewRequest(http.MethodGet, oidcPendingLinkPath, nil).WithContext(f.ctx)
		greq.AddCookie(pending)
		f.oh.PendingLink(get, greq)
		if !strings.Contains(get.Body.String(), `"method":"portal"`) || !strings.Contains(get.Body.String(), `"requiresPassword":true`) {
			t.Fatalf("pending: %s", get.Body.String())
		}
		confirm := func(password string) *httptest.ResponseRecorder {
			b, _ := json.Marshal(map[string]string{"password": password})
			req := httptest.NewRequest(http.MethodPost, oidcPendingLinkPath, bytes.NewReader(b)).WithContext(f.ctx)
			req.RemoteAddr = "198.51.100.31:40000"
			req.AddCookie(pending)
			out := httptest.NewRecorder()
			f.oh.ConfirmPendingLink(out, req)
			return out
		}
		if out := confirm("wrong-password"); out.Code != http.StatusUnauthorized || f.reload(u.ID).PortalSubject != nil {
			t.Fatalf("wrong password: %d %s", out.Code, out.Body.String())
		}
		if out := confirm(hardeningPassword); !signedIn(out) {
			t.Fatalf("confirm: %d %s", out.Code, out.Body.String())
		}
		if got := f.reload(u.ID).PortalSubject; got == nil || *got != "contact:21" {
			t.Fatalf("subject %v", got)
		}
		if f.audit(auditEventPortalLinkConfirmed) != 1 {
			t.Fatal("confirmation not audited")
		}
		if out := confirm(hardeningPassword); out.Code != http.StatusGone {
			t.Fatalf("second confirm: %d", out.Code)
		}
	})

	t.Run("pending confirmation is refused once portal sign-in is turned off", func(t *testing.T) {
		f := newPortalFixture(t)
		u := f.create("owner", "owner@example.test", true, false, true)
		rec := f.handoff(f.claims("contact:22", "owner@example.test", ""))
		var pending *http.Cookie
		for _, c := range rec.Result().Cookies() {
			if c.Name == oidcPendingLinkCookie && c.Value != "" {
				pending = c
			}
		}
		f.portalOff()
		b, _ := json.Marshal(map[string]string{"password": hardeningPassword})
		req := httptest.NewRequest(http.MethodPost, oidcPendingLinkPath, bytes.NewReader(b)).WithContext(f.ctx)
		req.AddCookie(pending)
		out := httptest.NewRecorder()
		f.oh.ConfirmPendingLink(out, req)
		if out.Code != http.StatusGone || f.reload(u.ID).PortalSubject != nil {
			t.Fatalf("%d %s", out.Code, out.Body.String())
		}
	})

	t.Run("2FA is still asked", func(t *testing.T) {
		f := newPortalFixture(t)
		u := f.create("tfa", "tfa@example.test", false, true, true)
		f.bind(u, "contact:30")
		rec := f.handoff(f.claims("contact:30", "tfa@example.test", ""))
		var body struct {
			RequiresTfa bool   `json:"requiresTfa"`
			Ticket      string `json:"tfaTicket"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK || !body.RequiresTfa || body.Ticket == "" || hasCookie(rec, "token") {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		if got, err := f.auth.pendingLogin.Consume(f.ctx, body.Ticket); err != nil || got.UserID != u.ID {
			t.Fatalf("ticket for %q: %v", got.UserID, err)
		}
	})

	t.Run("2FA account matched by email needs confirmation with the code", func(t *testing.T) {
		f := newPortalFixture(t)
		f.create("tfa", "tfa@example.test", false, true, true)
		rec := f.handoff(f.claims("contact:31", "tfa@example.test", ""))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"confirmLink":true`) || hasCookie(rec, "token") {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("refusals", func(t *testing.T) {
		f := newPortalFixture(t)
		inactiveBound := f.create("gone", "gone@example.test", false, false, false)
		f.bind(inactiveBound, "contact:40")
		f.create("idle", "idle@example.test", false, false, false)
		other := f.create("other", "other@example.test", false, false, true)
		f.bind(other, "contact:41")
		cases := []struct {
			name, sub, email string
			status           int
		}{
			{"bound but inactive", "contact:40", "gone@example.test", http.StatusForbidden},
			{"email match but inactive", "contact:42", "idle@example.test", http.StatusForbidden},
			{"email bound to another subject", "contact:43", "other@example.test", http.StatusForbidden},
			{"nobody has the email", "contact:44", "stranger@example.test", http.StatusForbidden},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				before := f.userCount()
				rec := f.handoff(f.claims(tc.sub, tc.email, ""))
				if rec.Code != tc.status || hasCookie(rec, "token") {
					t.Fatalf("%d %s", rec.Code, rec.Body.String())
				}
				if f.userCount() != before {
					t.Fatal("a user was created")
				}
			})
		}
		if got := f.reload(other.ID).PortalSubject; got == nil || *got != "contact:41" {
			t.Fatalf("existing binding changed: %v", got)
		}
	})

	t.Run("turned off", func(t *testing.T) {
		f := newPortalFixture(t)
		u := f.create("bound", "bound@example.test", false, false, true)
		f.bind(u, "contact:50")
		cookie := f.login(f.ctx)
		f.portalOff()
		if rec := f.callback(f.ctx, cookie, f.sign(f.claims("contact:50", "bound@example.test", cookie.Value))); rec.Code != http.StatusForbidden || hasCookie(rec, "token") {
			t.Fatalf("callback: %d %s", rec.Code, rec.Body.String())
		}
		rec := httptest.NewRecorder()
		f.ph.Login(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/portal/login", nil).WithContext(f.ctx))
		if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "/login?error=") {
			t.Fatalf("login: %d %s", rec.Code, rec.Header().Get("Location"))
		}
		cfg := httptest.NewRecorder()
		f.ph.Config(cfg, httptest.NewRequest(http.MethodGet, "/api/v1/auth/portal/config", nil).WithContext(f.ctx))
		if !strings.Contains(cfg.Body.String(), `"enabled":false`) {
			t.Fatalf("config: %s", cfg.Body.String())
		}
	})

	t.Run("refused while the instance only allows its own SSO", func(t *testing.T) {
		f := newPortalFixture(t)
		u := f.create("bound", "bound@example.test", false, false, true)
		f.bind(u, "contact:51")
		cookie := f.login(f.ctx)
		f.auth.cfg.OidcEnabled, f.auth.cfg.OidcDisableLocalAuth = true, true
		if rec := f.callback(f.ctx, cookie, f.sign(f.claims("contact:51", "bound@example.test", cookie.Value))); rec.Code != http.StatusForbidden || hasCookie(rec, "token") {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
	})
}

func TestPortalHandoffJTIIsConsumedOnceUnderConcurrency(t *testing.T) {
	f := newPortalFixture(t)
	u := f.create("bound", "bound@example.test", false, false, true)
	f.bind(u, "contact:60")
	const n = 12
	jti := "jti-concurrent-000000000001"
	cookies := make([]*http.Cookie, n)
	tokens := make([]string, n)
	for i := range n {
		cookies[i] = f.login(f.ctx)
		c := f.claims("contact:60", "bound@example.test", cookies[i].Value)
		c.ID = jti
		tokens[i] = f.sign(c)
	}
	codes := make([]int, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			codes[i] = f.callback(f.ctx, cookies[i], tokens[i]).Code
		}(i)
	}
	close(start)
	wg.Wait()
	ok := 0
	for _, c := range codes {
		switch c {
		case http.StatusOK:
			ok++
		case http.StatusUnauthorized:
		default:
			t.Fatalf("unexpected status %d in %v", c, codes)
		}
	}
	if ok != 1 {
		t.Fatalf("%d sign-ins from one assertion id: %v", ok, codes)
	}
}

func TestPortalHandoffOwnerBecomesFirstSuperadmin(t *testing.T) {
	t.Run("owner before setup", func(t *testing.T) {
		f := newPortalFixture(t)
		c := f.claims("contact:70", "Owner@Example.test", "")
		c.Owner = true
		rec := f.handoff(c)
		if !signedIn(rec) {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		u, err := f.users.GetByPortalSubject(f.ctx, "contact:70")
		if err != nil || u.Role != "superadmin" || !u.IsActive || u.Email != "owner@example.test" || u.PasswordHash != nil || u.FirstName == nil || *u.FirstName != "Ada" {
			t.Fatalf("owner %+v %v", u, err)
		}
		if done, err := f.users.SetupCompleted(f.ctx); err != nil || !done {
			t.Fatal("setup latch not set")
		}
		if f.audit(auditEventFirstUserCreated) != 1 {
			t.Fatal("first user not audited")
		}
		again := f.claims("contact:70", "owner@example.test", "")
		again.Owner = true
		if rec := f.handoff(again); !signedIn(rec) || f.userCount() != 1 {
			t.Fatalf("owner again: %d %s users=%d", rec.Code, rec.Body.String(), f.userCount())
		}
	})

	t.Run("owner ignored after setup", func(t *testing.T) {
		f := newPortalFixture(t)
		f.create("existing", "existing@example.test", true, false, true)
		c := f.claims("contact:71", "late-owner@example.test", "")
		c.Owner = true
		if rec := f.handoff(c); rec.Code != http.StatusForbidden || hasCookie(rec, "token") {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		if f.userCount() != 1 || f.superadmins() != 0 {
			t.Fatalf("users=%d superadmins=%d", f.userCount(), f.superadmins())
		}
	})

	t.Run("owner ignored once the latch is set with no users left", func(t *testing.T) {
		f := newPortalFixture(t)
		u := f.create("gone", "gone@example.test", true, false, true)
		if _, err := f.d.Exec(f.ctx, `INSERT INTO install_state (id, setup_completed_at) VALUES (1, CURRENT_TIMESTAMP) ON CONFLICT DO NOTHING`); err != nil {
			t.Fatal(err)
		}
		if _, err := f.d.Exec(f.ctx, `DELETE FROM users WHERE id = $1`, u.ID); err != nil {
			t.Fatal(err)
		}
		c := f.claims("contact:72", "owner@example.test", "")
		c.Owner = true
		if rec := f.handoff(c); rec.Code != http.StatusForbidden || f.userCount() != 0 {
			t.Fatalf("%d %s users=%d", rec.Code, rec.Body.String(), f.userCount())
		}
	})

	t.Run("non-ASCII owner email is stored as sent, so the next sign-in matches", func(t *testing.T) {
		f := newPortalFixture(t)
		sub := portalSub("74", "Zoë@Example.test")
		c := f.claims(sub, "Zoë@Example.test", "")
		c.Owner = true
		if rec := f.handoff(c); !signedIn(rec) {
			t.Fatalf("owner: %d %s", rec.Code, rec.Body.String())
		}
		u, err := f.users.GetByPortalSubject(f.ctx, sub)
		if err != nil || u.Email != "Zoë@Example.test" {
			t.Fatalf("owner %+v %v", u, err)
		}
		if rec := f.handoff(f.claims(sub, "Zoë@Example.test", "")); !signedIn(rec) {
			t.Fatalf("next sign-in: %d %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("not owner before setup creates nobody", func(t *testing.T) {
		f := newPortalFixture(t)
		if rec := f.handoff(f.claims("contact:73", "someone@example.test", "")); rec.Code != http.StatusForbidden || f.userCount() != 0 {
			t.Fatalf("%d %s users=%d", rec.Code, rec.Body.String(), f.userCount())
		}
	})

	for _, sameContact := range []bool{true, false} {
		t.Run(fmt.Sprintf("concurrent owner hand-offs, same contact %v", sameContact), func(t *testing.T) {
			f := newPortalFixture(t)
			const n = 10
			cookies := make([]*http.Cookie, n)
			tokens := make([]string, n)
			for i := range n {
				cookies[i] = f.login(f.ctx)
				sub, email := "contact:80", "owner@example.test"
				if !sameContact {
					sub, email = fmt.Sprintf("contact:8%d", i), fmt.Sprintf("owner%d@example.test", i)
				}
				c := f.claims(sub, email, cookies[i].Value)
				c.Owner = true
				tokens[i] = f.sign(c)
			}
			codes := make([]int, n)
			var wg sync.WaitGroup
			start := make(chan struct{})
			for i := range n {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					<-start
					codes[i] = f.callback(f.ctx, cookies[i], tokens[i]).Code
				}(i)
			}
			close(start)
			wg.Wait()
			if f.userCount() != 1 || f.superadmins() != 1 {
				t.Fatalf("users=%d superadmins=%d codes=%v", f.userCount(), f.superadmins(), codes)
			}
			ok := 0
			for _, c := range codes {
				if c == http.StatusOK {
					ok++
				} else if c != http.StatusForbidden {
					t.Fatalf("unexpected status in %v", codes)
				}
			}
			if sameContact && ok != n {
				t.Fatalf("same contact: every hand-off should sign in as the one owner: %v", codes)
			}
			if !sameContact && ok != 1 {
				t.Fatalf("different contacts: exactly one should become the owner: %v", codes)
			}
		})
	}
}

func TestSetupAdminClosedWhenPortalHandoffApplies(t *testing.T) {
	f := newPortalFixture(t)
	post := func(ctx context.Context, cfg *config.Config, username string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"firstName": "First", "lastName": "Admin", "username": username, "email": username + "@example.com", "password": hardeningPassword})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup-admin", bytes.NewReader(body)).WithContext(ctx)
		req.RemoteAddr = "198.51.100.32:40000"
		rec := httptest.NewRecorder()
		users := store.NewUsersStore(f.d).WithFirstUserRule(FirstUserRule(cfg, true))
		(&AuthHandler{cfg: cfg, users: users, sessions: store.NewSessionsStore(f.d)}).SetupAdmin(rec, req)
		return rec
	}
	if rec := post(f.ctx, f.auth.cfg, "intruder"); rec.Code != http.StatusForbidden || f.userCount() != 0 {
		t.Fatalf("context with hand-off: %d %s", rec.Code, rec.Body.String())
	}
	plain := &config.Config{JWTSecret: f.auth.cfg.JWTSecret}
	if rec := post(f.ctx, plain, "entry-without-handoff"); rec.Code != http.StatusCreated {
		t.Fatalf("context without hand-off keys: %d %s", rec.Code, rec.Body.String())
	}

	g := newPortalFixture(t)
	if rec := (func() *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"firstName": "First", "lastName": "Admin", "username": "selfhosted", "email": "selfhosted@example.com", "password": hardeningPassword})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup-admin", bytes.NewReader(body))
		req.RemoteAddr = "198.51.100.33:40000"
		rec := httptest.NewRecorder()
		users := store.NewUsersStore(g.d).WithFirstUserRule(FirstUserRule(g.auth.cfg, false))
		(&AuthHandler{cfg: g.auth.cfg, users: users, sessions: store.NewSessionsStore(g.d)}).SetupAdmin(rec, req)
		return rec
	})(); rec.Code != http.StatusCreated {
		t.Fatalf("self-hosted with the variables set but no registry entry: %d %s", rec.Code, rec.Body.String())
	}
}

func TestPortalSigninSwitchIsSuperadminOnly(t *testing.T) {
	f := newPortalFixture(t)
	super := f.create("super", "super@example.test", true, false, true)
	if _, err := f.d.Exec(f.ctx, `UPDATE users SET role = 'superadmin' WHERE id = $1`, super.ID); err != nil {
		t.Fatal(err)
	}
	admin := f.create("admin", "admin@example.test", true, false, true)
	if _, err := f.d.Exec(f.ctx, `UPDATE users SET role = 'admin' WHERE id = $1`, admin.ID); err != nil {
		t.Fatal(err)
	}
	put := func(userID, role string, enabled bool) *httptest.ResponseRecorder {
		ctx := context.WithValue(context.WithValue(f.ctx, middleware.UserIDKey, userID), middleware.UserRoleKey, role)
		req := httptest.NewRequest(http.MethodPut, "/api/v1/auth/portal/settings", strings.NewReader(fmt.Sprintf(`{"portal_signin_enabled":%v}`, enabled))).WithContext(ctx)
		rec := httptest.NewRecorder()
		f.ph.UpdateSettings(rec, req)
		return rec
	}
	enabled := func() bool {
		s, err := f.ph.settings.GetFirst(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		return s.PortalSigninEnabled
	}
	if !enabled() {
		t.Fatal("default should be on")
	}
	if rec := put(admin.ID, "admin", false); rec.Code != http.StatusForbidden || !enabled() {
		t.Fatalf("admin: %d", rec.Code)
	}
	if rec := put(admin.ID, "superadmin", false); rec.Code != http.StatusForbidden || !enabled() {
		t.Fatalf("token claims superadmin, row says admin: %d", rec.Code)
	}
	if rec := put(super.ID, "superadmin", false); rec.Code != http.StatusOK || enabled() {
		t.Fatalf("superadmin off: %d %s", rec.Code, rec.Body.String())
	}
	if f.audit(auditEventPortalSettingChanged) != 1 {
		t.Fatal("change not audited")
	}
	if _, err := f.d.Exec(f.ctx, `UPDATE users SET is_active = false WHERE id = $1`, super.ID); err != nil {
		t.Fatal(err)
	}
	if rec := put(super.ID, "superadmin", true); rec.Code != http.StatusForbidden || enabled() {
		t.Fatalf("deactivated superadmin: %d", rec.Code)
	}
}

func TestLoginSettingsSkipsTheWizardWhereSetupIsThroughThePortal(t *testing.T) {
	f := newPortalFixture(t)
	get := func(ctx context.Context, cfg *config.Config) string {
		h := &SettingsHandler{settings: store.NewSettingsStore(f.d), users: f.users, cfg: cfg}
		rec := httptest.NewRecorder()
		h.GetLoginSettings(rec, httptest.NewRequest(http.MethodGet, "/api/v1/settings/login-settings", nil).WithContext(ctx))
		if rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}
	const on, off = `"portal":{"canBypassWelcome":true}`, `"portal":{"canBypassWelcome":false}`
	if body := get(f.ctx, f.auth.cfg); !strings.Contains(body, on) {
		t.Fatalf("context with hand-off, no users: %s", body)
	}
	if body := get(context.Background(), f.auth.cfg); !strings.Contains(body, off) {
		t.Fatalf("no registry entry: %s", body)
	}
	if body := get(f.ctx, &config.Config{}); !strings.Contains(body, off) {
		t.Fatalf("variables not set: %s", body)
	}
	f.create("first", "first@example.test", false, false, true)
	if body := get(f.ctx, f.auth.cfg); !strings.Contains(body, off) || !strings.Contains(body, `"hasAdminUsers":true`) {
		t.Fatalf("after setup: %s", body)
	}
}

func TestPortalHandoffBoundUserEmailMustStillMatch(t *testing.T) {
	t.Run("changed PatchMon email asks the owner to confirm, then signs in without rebinding", func(t *testing.T) {
		f := newPortalFixture(t)
		u := f.create("owner", "owner@example.test", true, false, true)
		sub := portalSub("90", "owner@example.test")
		f.bind(u, sub)
		if _, err := f.d.Exec(f.ctx, `UPDATE users SET email = 'moved@example.test' WHERE id = $1`, u.ID); err != nil {
			t.Fatal(err)
		}
		rec := f.handoff(f.claims(sub, "owner@example.test", ""))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"confirmLink":true`) || hasCookie(rec, "token") {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		if f.audit(auditEventPortalLoginRefused) != 1 {
			t.Fatal("mismatch not audited")
		}
		pending := pendingCookie(rec)
		if pending == nil {
			t.Fatal("no pending-link cookie")
		}
		get := httptest.NewRecorder()
		greq := httptest.NewRequest(http.MethodGet, oidcPendingLinkPath, nil).WithContext(f.ctx)
		greq.AddCookie(pending)
		f.oh.PendingLink(get, greq)
		if get.Code != http.StatusOK || !strings.Contains(get.Body.String(), `"method":"portal"`) {
			t.Fatalf("pending: %d %s", get.Code, get.Body.String())
		}
		confirm := func(password string) *httptest.ResponseRecorder {
			b, _ := json.Marshal(map[string]string{"password": password})
			req := httptest.NewRequest(http.MethodPost, oidcPendingLinkPath, bytes.NewReader(b)).WithContext(f.ctx)
			req.RemoteAddr = "198.51.100.34:40000"
			req.AddCookie(pending)
			out := httptest.NewRecorder()
			f.oh.ConfirmPendingLink(out, req)
			return out
		}
		if out := confirm("wrong-password"); out.Code != http.StatusUnauthorized || hasCookie(out, "token") {
			t.Fatalf("wrong password: %d %s", out.Code, out.Body.String())
		}
		if out := confirm(hardeningPassword); !signedIn(out) {
			t.Fatalf("confirm: %d %s", out.Code, out.Body.String())
		}
		after := f.reload(u.ID)
		if after.PortalSubject == nil || *after.PortalSubject != sub || after.Email != "moved@example.test" {
			t.Fatalf("binding or email changed: %v %s", after.PortalSubject, after.Email)
		}
		if rec := f.handoff(f.claims(sub, "owner@example.test", "")); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"confirmLink":true`) {
			t.Fatalf("still mismatched, so still asks: %d %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("changed email on a user with no own credential is refused", func(t *testing.T) {
		f := newPortalFixture(t)
		u := f.create("nocred", "nocred@example.test", false, false, true)
		sub := portalSub("91", "nocred@example.test")
		f.bind(u, sub)
		if _, err := f.d.Exec(f.ctx, `UPDATE users SET email = 'moved@example.test' WHERE id = $1`, u.ID); err != nil {
			t.Fatal(err)
		}
		rec := f.handoff(f.claims(sub, "nocred@example.test", ""))
		if rec.Code != http.StatusForbidden || hasCookie(rec, "token") || pendingCookie(rec) != nil {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("non-ASCII addresses must match exactly", func(t *testing.T) {
		f := newPortalFixture(t)
		bound := f.create("jurgen", "jürgen@example.test", false, false, true)
		sub := portalSub("92", "jürgen@example.test")
		f.bind(bound, sub)
		if rec := f.handoff(f.claims(sub, "jürgen@example.test", "")); !signedIn(rec) {
			t.Fatalf("exact: %d %s", rec.Code, rec.Body.String())
		}
		if rec := f.handoff(f.claims(sub, "JÜRGEN@example.test", "")); rec.Code != http.StatusForbidden || hasCookie(rec, "token") {
			t.Fatalf("case differs outside ASCII: %d %s", rec.Code, rec.Body.String())
		}
		unbound := f.create("zoe", "zoë@example.test", false, false, true)
		if rec := f.handoff(f.claims(portalSub("93", "ZOË@example.test"), "ZOË@example.test", "")); rec.Code != http.StatusForbidden || hasCookie(rec, "token") {
			t.Fatalf("email match outside ASCII: %d %s", rec.Code, rec.Body.String())
		}
		if f.reload(unbound.ID).PortalSubject != nil {
			t.Fatal("bound on a non-ASCII case-folded match")
		}
	})
}

func TestPortalHandoffLoginKeepsThePortalURLQuery(t *testing.T) {
	f := newPortalFixture(t)
	cfg := *f.auth.cfg
	cfg.PortalHandoffURL = portalTestURL + "?region=uk-1"
	h := NewPortalHandoffHandler(&cfg, nil, f.ph.handoff, f.ph.links, f.users, f.ph.settings, f.auth, nil)
	rec := httptest.NewRecorder()
	h.Login(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/portal/login", nil).WithContext(f.ctx))
	loc, err := url.Parse(rec.Header().Get("Location"))
	if rec.Code != http.StatusFound || err != nil {
		t.Fatalf("%d %v", rec.Code, err)
	}
	var state string
	for _, c := range rec.Result().Cookies() {
		if c.Name == portalStateCookie {
			state = c.Value
		}
	}
	q := loc.Query()
	if loc.Scheme+"://"+loc.Host+loc.Path != portalTestURL || q.Get("region") != "uk-1" || q.Get("ctx") != portalTestSlug || state == "" || q.Get("state") != state || len(q) != 3 {
		t.Fatalf("redirect %s", loc)
	}
}

func (f *portalFixture) signedInAs(u *models.User) store.CallerExpect {
	return store.CallerExpect{ID: u.ID, SessionID: liveSession(f.t, f.ctx, f.d, u.ID), Role: f.reload(u.ID).Role}
}
