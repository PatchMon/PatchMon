package server

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/pquerna/otp/totp"
	goredis "github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink"
	"github.com/PatchMon/PatchMon/server-source-code/internal/auth/portalhandoff"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/testnet"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

// These tests pin what signing in does without the account link. They use nothing that came with it, so they also run on older
// commits: with SIGN_IN_TRANSCRIPT=<dir> each writes what it saw, and the files of two commits can be compared.

const (
	pathsHost     = "acme.example.test"
	pathsAlias    = "patch.customer.test"
	pathsIssuer   = "https://portal.example.invalid"
	pathsPassword = "Sign-In-Paths-9!"
	pathsNew      = "Sign-In-Paths-New-9!"
	pathsBackup   = "ABC234"
)

type signInRig struct {
	t        *testing.T
	h        http.Handler
	d        *database.DB
	mr       *miniredis.Miniredis
	contexts bool
	idp      *fakeIdP
	discord  *discordStub
	portal   ed25519.PrivateKey
	secret   string
	hashes   map[int]string
	queue    *asynq.Inspector
	seen     []string
}

type signInRigOptions struct {
	contexts bool
	link     string
	portal   bool
	ssoHost  string
	d        *database.DB
	// notify gives the router an emitter, and the rig the queue it fills.
	notify bool
}

// discordStub answers for discord.com, which the Discord client reaches through the default transport.
type discordStub struct {
	next http.RoundTripper
	mu   sync.Mutex
	id   string
	mail string
}

func (d *discordStub) as(id, mail string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.id, d.mail = id, mail
}

func (d *discordStub) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != "discord.com" {
		return d.next.RoundTrip(r)
	}
	d.mu.Lock()
	body := `{"id":"` + d.id + `","username":"discord` + d.id + `","email":"` + d.mail + `","verified":true}`
	d.mu.Unlock()
	if strings.HasSuffix(r.URL.Path, "/oauth2/token") {
		body = `{"access_token":"at","token_type":"Bearer"}`
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func newSignInRig(t *testing.T, o signInRigOptions) *signInRig {
	t.Helper()
	r := &signInRig{t: t, contexts: o.contexts, hashes: map[int]string{}, idp: newFakeIdP(t), discord: &discordStub{next: testnet.Current()}}
	t.Cleanup(testnet.Stub(r.discord))
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	r.portal = priv
	if o.ssoHost == "" {
		o.ssoHost = pathsHost
	}
	env := map[string]string{
		"ENV_FILE": "/nonexistent", "DATABASE_URL": pgtest.URL(t), "JWT_SECRET": "router-test-secret-0123456789abcdef", "AI_ENCRYPTION_KEY": "router-test-encryption-key-0123456",
		"APP_ENV": "development", "CORS_ORIGIN": "http://example.com", "AUTH_RATE_LIMIT_MAX": "1000", "MAX_LOGIN_ATTEMPTS": "5", "LOCKOUT_DURATION_MINUTES": "15", "MAX_TFA_ATTEMPTS": "5", "TFA_LOCKOUT_DURATION_MINUTES": "30", "ACCOUNT_LINK": o.link, "ACCOUNT_LINK_URL": pathsIssuer,
		"OIDC_ENABLED": "true", "OIDC_ISSUER_URL": r.idp.srv.URL, "OIDC_CLIENT_ID": "patchmon", "OIDC_CLIENT_SECRET": "oidc-secret", "OIDC_ENFORCE_HTTPS": "false",
		"OIDC_REDIRECT_URI": "https://" + o.ssoHost + "/api/v1/auth/oidc/callback", "OIDC_AUTO_CREATE_USERS": "true",
		"PORTAL_HANDOFF_PUBLIC_KEYS": "", "PORTAL_HANDOFF_ISSUER": "", "PORTAL_HANDOFF_URL": "",
	}
	if o.portal {
		env["PORTAL_HANDOFF_PUBLIC_KEYS"] = "k1=" + base64.RawURLEncoding.EncodeToString(pub)
		env["PORTAL_HANDOFF_ISSUER"], env["PORTAL_HANDOFF_URL"] = pathsIssuer, pathsIssuer+"/patchmon/sign-in"
	}
	for k, v := range env {
		t.Setenv(k, v)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	enc, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	if r.d = o.d; r.d == nil {
		r.d = pgtest.OpenEmpty(t)
	}
	r.mr = miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: r.mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	resolver := &hostctx.DBResolver{Default: r.d}
	var reg *hostctx.Registry
	var pools *hostctx.PoolCache
	if o.contexts {
		cfg.RegistryDatabaseURL = "postgres://registry"
		reg = hostctxtest.Registry(t, &hostctx.Entry{ID: "c1", Slug: "acme", Host: pathsHost, DatabaseURL: "postgresql://u:p@127.0.0.1:1/acme", Aliases: []string{pathsAlias}})
		pools = hostctxtest.PoolCache(reg, map[string]*database.DB{pathsHost: r.d})
	}
	keyring, err := license.CompiledKeyring()
	if err != nil {
		t.Fatal(err)
	}
	lic := license.NewService(store.NewLicenseStore(resolver), keyring, reg, license.ConfigFromEnv(o.contexts, o.contexts, "2.2.0"), nil)
	links := accountlink.NewService(accountlink.ConfigFrom(cfg, reg), store.NewAccountLinkStore(resolver), lic, store.NewAuditLogsStore(resolver), enc, &hostctx.RedisResolver{Default: rdb}, nil)
	var emit *notifications.Emitter
	if o.notify {
		client := asynq.NewClient(asynq.RedisClientOpt{Addr: r.mr.Addr()})
		r.queue = asynq.NewInspector(asynq.RedisClientOpt{Addr: r.mr.Addr()})
		t.Cleanup(func() { _, _ = client.Close(), r.queue.Close() })
		emit = notifications.NewEmitter(client, rdb, nil)
	}
	r.h, _ = NewRouters(context.Background(), cfg, r.d, rdb, nil, nil, nil, reg, pools, nil, emit, nil, nil, lic, links)
	if r.secret, _, err = util.GenerateTOTPSecret("PatchMon", "test"); err != nil {
		t.Fatal(err)
	}
	secret, err := enc.Encrypt("discord-secret")
	if err != nil {
		t.Fatal(err)
	}
	r.exec(`UPDATE settings SET signup_enabled = true, discord_oauth_enabled = true, discord_client_id = '123', discord_client_secret = $1, discord_redirect_uri = $2`,
		secret, "https://"+o.ssoHost+"/api/v1/auth/discord/callback")
	return r
}

func (r *signInRig) exec(sql string, args ...any) {
	r.t.Helper()
	if _, err := r.d.Exec(context.Background(), sql, args...); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
}

func (r *signInRig) value(sql string, args ...any) string {
	r.t.Helper()
	var v *string
	if err := r.d.RawQueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
	if v == nil {
		return ""
	}
	return *v
}

func bcryptHash(t *testing.T, password string, cost int) string {
	t.Helper()
	b, err := bcrypt.GenerateFromPassword([]byte(password), cost)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type account struct {
	name, role                string
	cost                      int
	twoFactor, noPassword     bool
	sso, discord, portal, set string
}

func (a account) mail() string { return a.name + "@example.test" }

func (r *signInRig) account(a account) string {
	r.t.Helper()
	ctx, users := context.Background(), store.NewUsersStore(r.d)
	u := &models.User{ID: uuid.NewString(), Username: a.name, Email: a.mail(), Role: "user", IsActive: true}
	if a.role != "" {
		u.Role = a.role
	}
	if !a.noPassword {
		h := r.hashes[a.cost]
		if h == "" {
			h = bcryptHash(r.t, pathsPassword, cmp.Or(a.cost, 12))
			r.hashes[a.cost] = h
		}
		u.PasswordHash = &h
	}
	if err := users.Create(ctx, u); err != nil {
		r.t.Fatal(err)
	}
	if a.twoFactor {
		hashed, err := util.HashBackupCodes([]string{pathsBackup})
		if err != nil {
			r.t.Fatal(err)
		}
		codes := util.EncodeBackupCodesJSON(hashed)
		r.exec(`UPDATE users SET tfa_enabled = true, tfa_secret = $2, tfa_backup_codes = $3 WHERE id = $1`, u.ID, r.secret, codes)
	}
	if a.sso != "" {
		r.exec(`UPDATE users SET oidc_sub = $2, oidc_provider = $3 WHERE id = $1`, u.ID, a.sso, r.idp.srv.URL)
	}
	if a.discord != "" {
		r.exec(`UPDATE users SET discord_id = $2, discord_username = 'discord' WHERE id = $1`, u.ID, a.discord)
	}
	if a.portal != "" {
		r.exec(`UPDATE users SET portal_subject = $2 WHERE id = $1`, u.ID, a.portal)
	}
	if a.set != "" {
		r.exec(`UPDATE users SET `+a.set+` WHERE id = $1`, u.ID)
	}
	return u.ID
}

func (r *signInRig) code() string {
	r.t.Helper()
	c, err := totp.GenerateCode(r.secret, time.Now().UTC())
	if err != nil {
		r.t.Fatal(err)
	}
	return c
}

type browser struct {
	r       *signInRig
	host    string
	device  string
	headers map[string]string
	cookies map[string]*http.Cookie
}

func (r *signInRig) browser(device string) *browser {
	b := &browser{r: r, device: device, cookies: map[string]*http.Cookie{}}
	if r.contexts {
		b.host = pathsHost
	}
	return b
}

func (b *browser) do(method, path string, body any) *httptest.ResponseRecorder {
	b.r.t.Helper()
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, path, strings.NewReader(string(raw)))
	req.RemoteAddr = "198.51.100.9:40000"
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) Firefox/140.0")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if b.host != "" {
		req.Header.Set("X-Forwarded-Host", b.host)
	}
	if b.device != "" {
		req.Header.Set("X-Device-ID", b.device)
	}
	for k, v := range b.headers {
		req.Header.Set(k, v)
	}
	for _, c := range b.cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	b.r.h.ServeHTTP(rec, req)
	for _, c := range rec.Result().Cookies() {
		if c.MaxAge < 0 {
			delete(b.cookies, c.Name)
		} else {
			b.cookies[c.Name] = &http.Cookie{Name: c.Name, Value: c.Value}
		}
	}
	return rec
}

func (b *browser) login(name, password string) *httptest.ResponseRecorder {
	return b.do(http.MethodPost, "/api/v1/auth/login", map[string]any{"username": name, "password": password})
}

func (b *browser) verify(first *httptest.ResponseRecorder, code string, remember bool) *httptest.ResponseRecorder {
	b.r.t.Helper()
	return b.do(http.MethodPost, "/api/v1/auth/verify-tfa", map[string]any{"token": code, "tfa_ticket": jsonField(b.r.t, first, "tfaTicket"), "remember_me": remember})
}

func jsonField(t *testing.T, rec *httptest.ResponseRecorder, name string) string {
	t.Helper()
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	v, _ := out[name].(string)
	if v == "" {
		t.Fatalf("no %s: %d %s", name, rec.Code, rec.Body)
	}
	return v
}

func (b *browser) provider(start string) string {
	b.r.t.Helper()
	rec := b.do(http.MethodGet, start, nil)
	to, err := url.Parse(rec.Header().Get("Location"))
	if err != nil || rec.Code != http.StatusFound || to.Query().Get("state") == "" {
		b.r.t.Fatalf("%s: %d %s %s", start, rec.Code, rec.Header().Get("Location"), rec.Body)
	}
	b.r.idp.mu.Lock()
	b.r.idp.nonce = to.Query().Get("nonce")
	b.r.idp.mu.Unlock()
	return to.Query().Get("state")
}

func (b *browser) sso(sub, mail string) *httptest.ResponseRecorder {
	b.r.idp.sub, b.r.idp.email = sub, mail
	return b.do(http.MethodGet, "/api/v1/auth/oidc/callback?code=c&state="+url.QueryEscape(b.provider("/api/v1/auth/oidc/login")), nil)
}

func (b *browser) discord(id, mail string) *httptest.ResponseRecorder {
	b.r.discord.as(id, mail)
	return b.do(http.MethodGet, "/api/v1/auth/discord/callback?code=c&state="+url.QueryEscape(b.provider("/api/v1/auth/discord/login")), nil)
}

func (b *browser) portal(sub, mail string, owner bool) *httptest.ResponseRecorder {
	b.r.t.Helper()
	return b.backFromPortal(b.provider("/api/v1/auth/portal/login"), sub, mail, owner)
}

func (b *browser) backFromPortal(nonce, sub, mail string, owner bool) *httptest.ResponseRecorder {
	b.r.t.Helper()
	now := time.Now().Unix()
	head, _ := json.Marshal(map[string]string{"alg": portalhandoff.Algorithm, "kid": "k1", "typ": portalhandoff.TokenType})
	claims, _ := json.Marshal(portalhandoff.Claims{Issuer: pathsIssuer, Audience: "acme", Subject: sub, Email: mail, GivenName: "Ada", FamilyName: "Lovelace",
		Nonce: nonce, ID: "jti-" + uuid.NewString(), IssuedAt: now, Expiry: now + 60, Owner: owner})
	input := base64.RawURLEncoding.EncodeToString(head) + "." + base64.RawURLEncoding.EncodeToString(claims)
	return b.do(http.MethodPost, "/api/v1/auth/portal/callback", map[string]any{"assertion": input + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(b.r.portal, []byte(input)))})
}

func isSignedIn(rec *httptest.ResponseRecorder) bool {
	for _, c := range rec.Result().Cookies() {
		if c.Name == "token" && c.Value != "" && c.MaxAge >= 0 {
			return true
		}
	}
	return false
}

func (r *signInRig) sessions(id string) string {
	r.t.Helper()
	return r.value(`SELECT COALESCE(string_agg(concat_ws(' ', 'logins='||login_count, 'device='||COALESCE(device_id,''), 'revoked='||is_revoked, 'remember='||tfa_remember_me,
		'bypass='||COALESCE(tfa_bypass_until::text,''), 'ip='||COALESCE(ip_address,''), 'last='||COALESCE(last_login_ip,''), 'days='||round(extract(epoch FROM expires_at - authenticated_at)/86400),
		'token_hash='||COALESCE(access_token_hash,''), 'fresh='||(authenticated_at > NOW() - interval '1 minute')), '; ' ORDER BY created_at, id), '') FROM user_sessions WHERE user_id = $1`, id)
}

func (r *signInRig) live(id string) string {
	return r.value(`SELECT COUNT(*)::text FROM user_sessions WHERE user_id = $1 AND NOT is_revoked`, id)
}

var scrubbers = []struct {
	re *regexp.Regexp
	to string
}{
	{regexp.MustCompile(`eyJ[\w-]+\.[\w-]+\.[\w-]+`), "JWT"},
	{regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`), "ID"},
	{regexp.MustCompile(`\d{4}-\d\d-\d\d[T ][\d:.]+(Z|[+-]\d\d:?\d\d)?`), "TIME"},
	{regexp.MustCompile(`http://127\.0\.0\.1:\d+`), "IDP"},
	{regexp.MustCompile(`[0-9a-f]{64}`), "HEX"},
	{regexp.MustCompile(`[A-Za-z0-9_-]{43}`), "RANDOM"},
	{regexp.MustCompile(`tfa:used:ID:\d+`), "tfa:used:ID:STEP"},
	{regexp.MustCompile(`"(remaining_seconds|retry_after)":\d+`), `"$1":N`},
}

func scrub(v string) string {
	for _, s := range scrubbers {
		v = s.re.ReplaceAllString(v, s.to)
	}
	return v
}

// note adds an answer, and what it left behind, to the transcript.
func (r *signInRig) note(what, id string, rec *httptest.ResponseRecorder) {
	r.t.Helper()
	line := func(f string, a ...any) { r.seen = append(r.seen, scrub(fmt.Sprintf(f, a...))) }
	line("== %s", what)
	line("status %d location %q", rec.Code, rec.Header().Get("Location"))
	line("retry after %d minutes", (retryAfter(rec)+59)/60)
	line("body %s", strings.TrimSpace(rec.Body.String()))
	cookies := []string{}
	for _, c := range rec.Result().Cookies() {
		cookies = append(cookies, fmt.Sprintf("cookie %s set=%v path=%s age=%d http=%v secure=%v same=%d", c.Name, c.Value != "", c.Path, c.MaxAge/60, c.HttpOnly, c.Secure, c.SameSite))
	}
	slices.Sort(cookies)
	for _, c := range cookies {
		line("%s", c)
	}
	const audits = `SELECT COALESCE(string_agg(line, '; ' ORDER BY line), '') FROM (SELECT event||' '||success||' '||COALESCE(details,'')||' x'||COUNT(*) AS line FROM audit_logs GROUP BY event, success, details) a`
	got, still := r.value(audits), 0
	for range 100 {
		time.Sleep(20 * time.Millisecond)
		if now := r.value(audits); now != got {
			got, still = now, 0
		} else if still++; still == 10 {
			break
		}
	}
	line("audit %s", got)
	if id != "" {
		line("sessions %s", r.sessions(id))
		line("user %s", r.value(`SELECT concat_ws(' ', role, is_active, 'last='||(last_login IS NOT NULL), 'cost='||COALESCE(substr(password_hash, 5, 2),''), 'tfa='||tfa_enabled, 'due='||tfa_enrolment_required,
			'change='||password_change_required, 'sso='||COALESCE(oidc_sub,''), 'discord='||COALESCE(discord_id,''), 'portal='||COALESCE(portal_subject,'')) FROM users WHERE id = $1`, id))
		line("devices %s", r.value(`SELECT COUNT(*)::text FROM user_trusted_devices WHERE user_id = $1 AND NOT is_revoked`, id))
	}
	keys := []string{}
	for _, k := range r.mr.Keys() {
		if strings.Contains(k, "login:") || strings.Contains(k, "tfa:lockout:") || strings.Contains(k, "tfa:failed:") {
			v, _ := r.mr.Get(k)
			keys = append(keys, scrub(fmt.Sprintf("%s=%s for %d minutes", k, v, int(r.mr.TTL(k).Minutes()+0.99))))
		}
	}
	slices.Sort(keys)
	line("lockout %s", strings.Join(keys, " "))
}

func retryAfter(rec *httptest.ResponseRecorder) int {
	n, _ := strconv.Atoi(rec.Header().Get("Retry-After"))
	return n
}

func (r *signInRig) lockedFor(prefix string, want time.Duration) {
	r.t.Helper()
	for _, k := range r.mr.Keys() {
		if strings.Contains(k, prefix) {
			if ttl := r.mr.TTL(k); ttl > want || ttl < want-time.Minute {
				r.t.Errorf("%s lasts %v, want %v", prefix, ttl, want)
			}
			return
		}
	}
	r.t.Errorf("no %s", prefix)
}

func (r *signInRig) next() {
	r.exec(`DELETE FROM audit_logs`)
	r.mr.FlushAll()
}

func (r *signInRig) write(name string) {
	dir := os.Getenv("SIGN_IN_TRANSCRIPT")
	if dir == "" {
		return
	}
	if err := os.WriteFile(filepath.Join(dir, name+".txt"), []byte(strings.Join(r.seen, "\n")+"\n"), 0o600); err != nil {
		r.t.Error(err)
	}
}

func (r *signInRig) wantIn(what, id, sessions string, rec *httptest.ResponseRecorder) {
	r.t.Helper()
	if !isSignedIn(rec) || rec.Code >= 400 {
		r.t.Errorf("%s: %d %s %s", what, rec.Code, rec.Header().Get("Location"), rec.Body)
	}
	if n := r.live(id); n != sessions {
		r.t.Errorf("%s: %s live sessions, want %s", what, n, sessions)
	}
	r.note(what, id, rec)
}

func (r *signInRig) wantOut(what, id string, status int, rec *httptest.ResponseRecorder) {
	r.t.Helper()
	if isSignedIn(rec) || rec.Code != status {
		r.t.Errorf("%s: %d %s %s, want %d", what, rec.Code, rec.Header().Get("Location"), rec.Body, status)
	}
	r.note(what, id, rec)
}

func (r *signInRig) idOf(name string) string {
	r.t.Helper()
	return r.value(`SELECT id FROM users WHERE username = $1`, name)
}

// midway runs change after signIn has read and checked the user and before it can write anything about them.
func (r *signInRig) midway(id, change string, args []any, signIn func() *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	tx, err := r.d.Begin(ctx)
	if err != nil {
		r.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, sql := range strings.Split(change, ";") {
		if _, err := tx.Exec(ctx, sql, append([]any{id}, args...)...); err != nil {
			r.t.Fatalf("%s: %v", sql, err)
		}
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- signIn() }()
	for r.value(`SELECT COUNT(*)::text FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`) == "0" {
		select {
		case rec := <-done:
			r.t.Fatalf("the sign-in did not wait for the user row: %d %s", rec.Code, rec.Body)
		case <-ctx.Done():
			r.t.Fatal("the sign-in never reached the user row")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err := tx.Commit(ctx); err != nil {
		r.t.Fatal(err)
	}
	select {
	case rec := <-done:
		return rec
	case <-ctx.Done():
		r.t.Fatal("the sign-in never finished")
		return nil
	}
}

func signInPaths(r *signInRig) {
	pw := func(name string) map[string]any {
		return map[string]any{"firstName": "Ana", "lastName": "Ruiz", "username": name, "email": name + "@example.test", "password": pathsPassword}
	}
	rec := r.browser("d0").do(http.MethodPost, "/api/v1/auth/setup-admin", pw("boss"))
	boss := r.idOf("boss")
	r.wantIn("first-run setup", boss, "1", rec)
	r.next()

	rec = r.browser("d0").do(http.MethodPost, "/api/v1/auth/signup", pw("signup"))
	if r.contexts {
		if rec.Code != http.StatusForbidden || isSignedIn(rec) {
			r.t.Errorf("sign-up: %d %s", rec.Code, rec.Body)
		}
		r.wantUsers("sign-up", "superadmin/1")
	} else {
		id := r.idOf("signup")
		if rec.Code != http.StatusCreated || r.live(id) != "1" {
			r.t.Errorf("sign-up: %d %s", rec.Code, rec.Body)
		}
		r.note("sign-up", id, rec)
	}
	r.next()

	id := r.account(account{name: "plain"})
	b := r.browser("d1")
	r.wantOut("wrong password", id, 401, b.login("plain", "wrong"))
	r.wantOut("unknown user", "", 401, b.login("nobody", "wrong"))
	r.wantIn("password", id, "1", b.login("plain", pathsPassword))
	r.wantIn("password, same device again", id, "1", b.login("plain", pathsPassword))
	r.wantIn("password, by email on another device", id, "2", r.browser("d2").login("plain@example.test", pathsPassword))
	r.next()
	last := b.login("plain", "wrong")
	for range 9 {
		if last.Code == http.StatusTooManyRequests {
			break
		}
		last = b.login("plain", "wrong")
	}
	r.wantOut("locked out", id, 429, last)
	r.lockedFor("login:lockout:", 15*time.Minute)
	last = b.login("plain", pathsPassword)
	if s := retryAfter(last); s > 15*60 || s < 14*60 {
		r.t.Errorf("Retry-After %d", s)
	}
	r.wantOut("right password while locked out", id, 429, last)
	r.next()

	id = r.account(account{name: "gone", set: "is_active = false"})
	r.wantOut("deactivated", id, 401, r.browser("d1").login("gone", pathsPassword))
	r.next()

	id = r.account(account{name: "tfa", twoFactor: true})
	b = r.browser("d1")
	first := b.login("tfa", pathsPassword)
	r.wantOut("password with 2FA", id, 200, first)
	r.wantOut("wrong code", id, 401, b.verify(first, "000000", false))
	r.wantIn("app code, remembered", id, "1", b.verify(b.login("tfa", pathsPassword), r.code(), true))
	r.wantIn("trusted device", id, "1", b.login("tfa", pathsPassword))
	b = r.browser("d2")
	r.wantIn("backup code", id, "2", b.verify(b.login("tfa", pathsPassword), pathsBackup, false))
	b = r.browser("d3")
	r.wantOut("backup code a second time", id, 401, b.verify(b.login("tfa", pathsPassword), pathsBackup, false))
	r.next()

	id = r.account(account{name: "tfalock", twoFactor: true})
	b = r.browser("d1")
	for range 10 {
		if last = b.verify(b.login("tfalock", pathsPassword), "000000", false); last.Code == http.StatusTooManyRequests {
			break
		}
	}
	r.wantOut("too many wrong codes", id, 429, last)
	r.lockedFor("tfa:lockout:", 30*time.Minute)
	r.wantOut("right code while locked out", id, 429, b.verify(b.login("tfalock", pathsPassword), r.code(), false))
	r.next()

	id = r.account(account{name: "sso", noPassword: true, sso: "sub-1"})
	b = r.browser("d1")
	r.wantIn("SSO", id, "1", b.sso("sub-1", "sso@example.test"))
	r.wantIn("SSO, same browser again", id, "1", b.sso("sub-1", "sso@example.test"))
	rec = r.browser("d1").sso("sub-new", "fresh@example.test")
	r.wantIn("SSO makes the account", r.value(`SELECT id FROM users WHERE oidc_sub = 'sub-new'`), "1", rec)
	r.next()
	id = r.account(account{name: "owner"})
	b = r.browser("d1")
	r.wantOut("SSO needs the owner", id, 302, b.sso("sub-2", "owner@example.test"))
	r.wantIn("owner confirms SSO", id, "1", b.do(http.MethodPost, "/api/v1/auth/oidc/link", map[string]any{"password": pathsPassword}))
	r.next()

	id = r.account(account{name: "bymail", noPassword: true})
	r.wantIn("SSO linked by email alone", id, "1", r.browser("d1").sso("sub-3", "bymail@example.test"))
	r.next()
	id = r.account(account{name: "again", sso: "sub-4"})
	r.browser("d1").sso("sub-4", "again@example.test")
	admin := r.browser("d0")
	admin.login("boss", pathsPassword)
	rec = admin.do(http.MethodPost, "/api/v1/auth/admin/users/"+id+"/unlink-oidc", nil)
	if rec.Code != http.StatusOK || r.value(`SELECT oidc_sub FROM users WHERE id = $1`, id) != "" {
		r.t.Errorf("SSO unlink: %d %s", rec.Code, rec.Body)
	}
	r.note("SSO unlinked by an admin", id, rec)
	r.wantIn("SSO linked again after the unlink", id, "1", r.browser("d1").sso("sub-5", "again@example.test"))
	r.next()

	id = r.account(account{name: "adopt", noPassword: true})
	r.wantOut("Discord does not adopt an account by email", id, 302, r.browser("d1").discord("99", "adopt@example.test"))
	if got := r.value(`SELECT discord_id FROM users WHERE id = $1`, id); got != "" {
		r.t.Errorf("Discord id %q", got)
	}
	r.next()

	id = r.account(account{name: "disc", noPassword: true, discord: "77"})
	b = r.browser("d1")
	r.wantIn("Discord", id, "1", b.discord("77", "disc@example.test"))
	r.wantIn("Discord, same browser again", id, "1", b.discord("77", "disc@example.test"))
	rec = r.browser("d1").discord("88", "discnew@example.test")
	if made := r.value(`SELECT COALESCE((SELECT id FROM users WHERE discord_id = '88'), '')`); r.contexts {
		if made != "" || isSignedIn(rec) {
			r.t.Errorf("Discord made the account %q: %d %s", made, rec.Code, rec.Header().Get("Location"))
		}
	} else {
		r.wantIn("Discord makes the account", made, "1", rec)
	}
	r.next()

	for name, start := range map[string]string{"oidc": "/api/v1/auth/oidc/", "discord": "/api/v1/auth/discord/"} {
		b = r.browser("d1")
		b.provider(start + "login")
		var answers [2]string
		for i, state := range []string{"zzz.billing.x", "own.billing.x"} {
			rec := b.do(http.MethodGet, start+"callback?code=c&state="+state, nil)
			answers[i] = fmt.Sprint(rec.Code, rec.Header().Get("Location"), len(rec.Result().Cookies()))
		}
		if answers[0] != answers[1] || b.cookies[name+"_state"] == nil {
			r.t.Errorf("%s: a state starting with own. was treated differently: %v", name, answers)
		}
	}
	r.next()

	id = r.account(account{name: "forced", set: "password_change_required = true"})
	b = r.browser("d1")
	r.wantIn("password that must be changed", id, "1", b.login("forced", pathsPassword))
	r.wantOut("another page before the change", id, 403, b.do(http.MethodGet, "/api/v1/hosts", nil))
	rec = b.do(http.MethodPut, "/api/v1/auth/change-password", map[string]any{"currentPassword": pathsPassword, "newPassword": pathsNew})
	if rec.Code != 200 {
		r.t.Errorf("forced change: %d %s", rec.Code, rec.Body)
	}
	r.note("forced password change", id, rec)
	r.wantIn("password after the forced change", id, "1", b.login("forced", pathsNew))
	r.next()

	id = r.account(account{name: "reset"})
	b = r.browser("d1")
	r.wantIn("before the reset", id, "1", b.login("reset", pathsPassword))
	admin.login("boss", pathsPassword)
	rec = admin.do(http.MethodPost, "/api/v1/auth/admin/users/"+id+"/reset-password", map[string]any{"newPassword": pathsNew})
	if rec.Code != 200 || r.live(id) != "0" {
		r.t.Errorf("reset: %d %s", rec.Code, rec.Body)
	}
	r.note("reset by an admin", id, rec)
	r.wantOut("old password after the reset", id, 401, b.login("reset", pathsPassword))
	r.wantIn("new password after the reset", id, "1", b.login("reset", pathsNew))
	r.next()

	id = r.account(account{name: "weak", cost: bcrypt.MinCost})
	r.wantIn("password hash upgrade", id, "1", r.browser("d1").login("weak", pathsPassword))
	if cost := r.value(`SELECT substr(password_hash, 5, 2) FROM users WHERE id = $1`, id); cost != "12" {
		r.t.Errorf("hash cost %s", cost)
	}
	r.next()
	id = r.account(account{name: "weaktwo", cost: bcrypt.MinCost})
	rec = r.midway(id, `UPDATE users SET password_hash = $2 WHERE id = $1`, []any{bcryptHash(r.t, pathsPassword, 12)},
		func() *httptest.ResponseRecorder { return r.browser("d1").login("weaktwo", pathsPassword) })
	r.wantIn("the hash was upgraded by a second sign-in meanwhile", id, "1", rec)
	r.next()
	id = r.account(account{name: "setup"})
	rec = r.midway(id, `UPDATE users SET tfa_secret = $2 WHERE id = $1`, []any{r.secret},
		func() *httptest.ResponseRecorder { return r.browser("d1").login("setup", pathsPassword) })
	r.wantIn("2FA set-up was started meanwhile", id, "1", rec)
	r.next()
}

func portalPaths(r *signInRig) {
	rec := r.browser("d0").portal("contact:1", "owner@example.test", true)
	r.wantIn("portal makes the first user", r.value(`SELECT id FROM users WHERE portal_subject = 'contact:1'`), "1", rec)
	r.next()

	id := r.account(account{name: "bound", noPassword: true, portal: "contact:2"})
	b := r.browser("d1")
	r.wantIn("portal", id, "1", b.portal("contact:2", "bound@example.test", false))
	r.wantIn("portal, same browser again", id, "1", b.portal("contact:2", "bound@example.test", false))
	r.wantOut("portal, unknown person", id, 403, r.browser("d1").portal("contact:9", "nobody@example.test", false))
	r.next()

	id = r.account(account{name: "ptfa", twoFactor: true, portal: "contact:3"})
	b = r.browser("d1")
	first := b.portal("contact:3", "ptfa@example.test", false)
	r.wantOut("portal with 2FA", id, 200, first)
	r.wantIn("portal with 2FA, app code, remembered", id, "1", b.verify(first, r.code(), true))
	r.wantIn("portal on a trusted device", id, "1", b.portal("contact:3", "ptfa@example.test", false))
	r.next()

	id = r.account(account{name: "ptake"})
	b = r.browser("d1")
	r.wantOut("portal needs the owner", id, 200, b.portal("contact:4", "ptake@example.test", false))
	r.wantIn("owner confirms the portal", id, "1", b.do(http.MethodPost, "/api/v1/auth/oidc/link", map[string]any{"password": pathsPassword}))
}

func TestSignInWithoutTheAccountLink(t *testing.T) {
	for name, o := range map[string]signInRigOptions{
		"contexts-link-off":   {contexts: true, link: "off"},
		"self-hosted-link-on": {link: "on"},
		"self-hosted":         {link: "off"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newSignInRig(t, o)
			signInPaths(r)
			r.write(name)
		})
	}
	t.Run("portal-link-off", func(t *testing.T) {
		r := newSignInRig(t, signInRigOptions{contexts: true, link: "off", portal: true})
		portalPaths(r)
		r.write("portal-link-off")
	})
}
