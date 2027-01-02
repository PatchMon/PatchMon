package servertest

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/hibiken/asynq"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
	"github.com/PatchMon/PatchMon/server-source-code/internal/testnet"
)

// startCloud is start for PatchMon Cloud: acme is a registered context, main the default one.
func (in *install) startCloud() *process {
	in.t.Helper()
	undo := hostctx.EnableWorkspaces()
	undo()
	hostctx.EnableMultiContextChecks()
	in.t.Cleanup(undo)
	log := slog.New(slog.DiscardHandler)
	modules := "patching,compliance"
	reg := hostctxtest.Registry(in.t, &hostctx.Entry{ID: "c1", Slug: "acme", Host: acme, Modules: &modules, DatabaseURL: "postgresql://u:p@127.0.0.1:1/acme"})
	p := &process{install: in, agents: agentregistry.New(), client: asynq.NewClient(in.redis), inspector: asynq.NewInspector(in.redis)}
	in.t.Cleanup(func() { _ = p.client.Close(); _ = p.inspector.Close() })
	p.h = server.NewRouter(context.Background(), in.cfg, in.dbs[""], in.rdb, p.agents, p.client, p.inspector, reg, hostctxtest.PoolCache(reg, in.dbs),
		hostctx.NewRedisCache(reg, in.rdb, 0, log), notifications.NewEmitter(p.client, in.rdb, log), log, nil, nil)
	return p
}

func (in *install) reload(env map[string]string) {
	in.t.Helper()
	for k, v := range env {
		in.t.Setenv(k, v)
	}
	cfg, err := config.Load()
	if err != nil {
		in.t.Fatal(err)
	}
	in.cfg = cfg
}

// kindOfContext is a server and the way into one of its contexts.
type kindOfContext struct {
	name    string
	v       via
	env     map[string]string
	started func(*install) *process
}

var (
	cloudEnv   = map[string]string{"REGISTRY_DATABASE_URL": "postgresql://registry"}
	managedEnv = map[string]string{"REGISTRY_DATABASE_URL": "postgresql://registry", "ADMIN_MODE": "on"}

	kindsOfContext = []kindOfContext{
		{"plain", byProxy, nil, func(in *install) *process { return in.start(false) }},
		{"cloud", inAcme, cloudEnv, (*install).startCloud},
		{"cloud default", byLAN, cloudEnv, (*install).startCloud},
		{"managed cloud", inAcme, managedEnv, (*install).startCloud},
		{"managed cloud default", byLAN, managedEnv, (*install).startCloud},
		{"main", byProxy, nil, func(in *install) *process { return in.start(true) }},
		{"workspace", inAcme, nil, func(in *install) *process { return in.start(true) }},
	}
)

func inEachContext(t *testing.T, env map[string]string, check func(t *testing.T, kind string, p *process, v via, token string)) {
	t.Helper()
	for _, k := range kindsOfContext {
		t.Run(k.name, func(t *testing.T) {
			in := newInstall(t)
			all := maps.Clone(k.env)
			if all == nil {
				all = map[string]string{}
			}
			maps.Copy(all, env)
			in.reload(all)
			p := k.started(in)
			check(t, k.name, p, k.v, p.token(k.v))
		})
	}
}

type marketing struct{ asked atomic.Int64 }

func (m *marketing) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != "marketing.9.technology" {
		return nil, fmt.Errorf("no request to %s in a test", r.URL.Host)
	}
	m.asked.Add(1)
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
}

// noMarketing answers for the newsletter's server, so that no test reaches it.
func noMarketing(t *testing.T) *marketing {
	m := &marketing{}
	t.Cleanup(testnet.Stub(m))
	return m
}

func TestPagesOfWhoRunsTheServer(t *testing.T) {
	letters := noMarketing(t)
	type answers struct {
		version, newsletter, adminMode, signup bool
		metrics, automation, env, corsSetting  int
		variables                              string
		donate                                 bool
		tenant                                 string
		workspace                              bool
		letters                                int64
		signupKept                             bool
	}
	ok, no := http.StatusOK, http.StatusForbidden
	operator := answers{version: true, newsletter: true, signup: true, metrics: ok, automation: ok, env: ok, corsSetting: ok, variables: "all", donate: true,
		tenant: `"" "" * false`, letters: 2, signupKept: true}
	inCloud := operator
	inCloud.version, inCloud.signup, inCloud.signupKept = false, false, false
	inCloud.tenant = `"acme.example.test" "acme" patching,compliance true`
	cloudDefault := operator
	cloudDefault.version, cloudDefault.signup, cloudDefault.signupKept = false, false, false
	managed := answers{adminMode: true, metrics: no, automation: no, env: ok, corsSetting: no, variables: "REBOOTS_ENABLED TIMEZONE", tenant: inCloud.tenant, letters: 3}
	managedDefault := managed
	managedDefault.tenant = operator.tenant
	inWorkspace := answers{metrics: no, automation: no, env: no, corsSetting: no, variables: "REBOOTS_ENABLED TIMEZONE", tenant: operator.tenant, workspace: true}
	want := map[string]answers{"plain": operator, "main": operator, "cloud": inCloud, "cloud default": cloudDefault,
		"managed cloud": managed, "managed cloud default": managedDefault, "workspace": inWorkspace}

	inEachContext(t, map[string]string{"METRICS_API_URL": "http://127.0.0.1:1"}, func(t *testing.T, kind string, p *process, v via, token string) {
		address := addressOf(v)
		p.exec(address, `UPDATE settings SET signup_enabled = true, show_github_version_on_login = true`)
		p.cfg.Version = "9.8.7"
		read := func(path string) map[string]any {
			t.Helper()
			rec := p.send(v, http.MethodGet, path, token, "")
			var out map[string]any
			if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
				t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
			}
			return out
		}
		code := func(method, path, body string) int { return p.send(v, method, path, token, body).Code }
		same := func(what string, codes ...int) int {
			t.Helper()
			if slices.Min(codes) != slices.Max(codes) {
				t.Errorf("%s: %v", what, codes)
			}
			return codes[0]
		}

		login, public, me := read("/api/v1/settings/login-settings"), read("/api/v1/settings/public"), read("/api/v1/me/context")
		tenant := me["tenant"].(map[string]any)
		got := answers{
			version:    login["current_version"] == "9.8.7" && login["show_github_version_on_login"] == true,
			newsletter: login["show_newsletter"] == true,
			adminMode:  login["admin_mode"] == true,
			signup:     login["signup_enabled"] == true,
			tenant:     fmt.Sprintf("%q %q %v %v", tenant["host"], tenant["slug"], tenant["modules"], tenant["multi_context"]),
			workspace:  login["workspace"] == true,
		}
		for name, page := range map[string]map[string]any{"public": public, "me": me} {
			if (page["admin_mode"] == true) != got.adminMode || (page["workspace"] == true) != got.workspace {
				t.Errorf("%s settings do not say the same: %v %v", name, page["admin_mode"], page["workspace"])
			}
		}
		if _, there := login["workspace"]; there != got.workspace {
			t.Error("the workspace flag is only for a workspace")
		}
		got.metrics = same("metrics", code("GET", "/api/v1/metrics", ""), code("PUT", "/api/v1/metrics", `{"metrics_enabled":false}`), code("POST", "/api/v1/metrics/regenerate-id", ""))
		if sent := code("POST", "/api/v1/metrics/send-now", ""); (sent == no) != (got.metrics == no) {
			t.Errorf("send metrics now: %d", sent)
		}
		if c := code("POST", "/api/v1/automation/trigger/session-cleanup", ""); c != ok {
			t.Errorf("a job for the context itself: %d", c)
		}
		got.automation = same("automation", code("GET", "/api/v1/automation/overview", ""), code("GET", "/api/v1/automation/stats", ""), code("GET", "/api/v1/automation/jobs/session-cleanup", ""))
		got.env = code("GET", "/api/v1/settings/env-config", "")
		names := []string{}
		for _, item := range read("/api/v1/settings/environment")["variables"].([]any) {
			names = append(names, item.(map[string]any)["key"].(string))
		}
		slices.Sort(names)
		if got.variables = strings.Join(names, " "); len(names) > 30 {
			got.variables = "all"
		}
		got.corsSetting = same("server settings", code("PATCH", "/api/v1/settings/environment/CORS_ORIGIN", `{"value":"https://`+proxyName+`"}`), code("PATCH", "/api/v1/settings/environment/LOG_LEVEL", `{"value":"debug"}`))
		if c := code("PATCH", "/api/v1/settings/environment/TIMEZONE", `{"value":"Europe/Paris"}`); c != ok {
			t.Errorf("the context's own time zone: %d", c)
		}
		got.donate = strings.Contains(p.send(v, http.MethodGet, "/api/v1/community/links", "", "").Body.String(), "buymeacoffee")

		before := letters.asked.Load()
		subscribed := same("newsletter", code("POST", "/api/v1/marketing/subscribe", `{"name":"A","email":"a@example.test"}`), code("POST", "/api/v1/auth/subscribe-newsletter", ""))
		if (subscribed == ok) == got.workspace {
			t.Errorf("newsletter: %d", subscribed)
		}
		if c := code("POST", "/api/v1/auth/admin/users", `{"username":"second","email":"second@example.test","password":"Long-Pass-9!x","role":"user"}`); c != http.StatusCreated {
			t.Fatalf("new user: %d", c)
		}
		if want[kind].letters > 2 {
			eventually(t, "the new user is on the newsletter", func() bool { return p.count(address, `users WHERE username = 'second' AND newsletter_subscribed`) == 1 })
		} else {
			time.Sleep(50 * time.Millisecond)
		}
		got.letters = letters.asked.Load() - before

		signup := p.send(v, http.MethodPost, "/api/v1/auth/signup", "", `{"firstName":"A","lastName":"B","username":"newbie","email":"newbie@example.test","password":"Long-Pass-9!x"}`).Code
		if open := strings.Contains(p.send(v, http.MethodGet, "/api/v1/auth/signup-enabled", "", "").Body.String(), "true"); (signup == http.StatusCreated) != open || open != want[kind].signup {
			t.Errorf("sign-up: %d, the page says %v", signup, open)
		}
		p.exec(address, `UPDATE settings SET signup_enabled = false`)
		for _, key := range []string{"signup_enabled", "signupEnabled"} {
			if c := code("PATCH", "/api/v1/settings", `{"`+key+`":true}`); c != ok {
				t.Errorf("save settings: %d", c)
			}
		}
		got.signupKept = p.count(address, `settings WHERE signup_enabled`) == 1

		if got != want[kind] {
			t.Errorf("\n got %+v\nwant %+v", got, want[kind])
		}
	})
}

func TestMCPInEachContext(t *testing.T) {
	issuers := map[string]string{"plain": "https://" + proxyName, "main": "https://" + proxyName, "cloud": "https://" + acme, "managed cloud": "https://" + acme, "workspace": "https://" + acme}
	env := map[string]string{"MCP_ENABLED": "true", "MCP_ISSUER_URL": "https://" + proxyName, "MCP_SECRET": strings.Repeat("k", 40)}
	inEachContext(t, env, func(t *testing.T, kind string, p *process, v via, token string) {
		issuer := issuers[kind]
		pages := []string{"/.well-known/oauth-authorization-server", "/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp"}
		for _, path := range append(pages, "/mcp") {
			if rec := p.send(v, http.MethodGet, path, "", ""); rec.Code != http.StatusNotFound {
				t.Errorf("%s before it is switched on: %d", path, rec.Code)
			}
		}
		rec := p.send(v, http.MethodPut, "/api/v1/mcp/settings", token, `{"enabled":true,"patching_write_enabled":true}`)
		if issuer == "" {
			if rec.Code != http.StatusNotFound {
				t.Errorf("Cloud's default context: %d %s", rec.Code, rec.Body)
			}
			p.exec(addressOf(v), `INSERT INTO mcp_settings (id, enabled) VALUES (1, true) ON CONFLICT (id) DO UPDATE SET enabled = true`)
		} else if rec.Code != http.StatusOK {
			t.Fatalf("switch on: %d %s", rec.Code, rec.Body)
		}
		for _, path := range pages {
			rec := p.send(v, http.MethodGet, path, "", "")
			if want := issuer != ""; (rec.Code == http.StatusOK) != want || want && !strings.Contains(rec.Body.String(), `"`+issuer) {
				t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
			}
		}
		for _, path := range []string{"/mcp", "/oauth/token", "/oauth/revoke"} {
			if rec := p.send(v, http.MethodPost, path, "", ""); (rec.Code == http.StatusNotFound) != (issuer == "") {
				t.Errorf("POST %s: %d %s", path, rec.Code, rec.Body)
			}
		}
		if rec := p.send(v, http.MethodGet, "/api/v1/mcp/status", token, ""); issuer != "" && !strings.Contains(rec.Body.String(), `"mcp_url":"`+issuer+`/mcp"`) {
			t.Errorf("status: %d %s", rec.Code, rec.Body)
		}
	})
}

// operatorEnv is every setting of the server, each with a value that is not its default.
var operatorEnv = map[string]string{
	"CORS_ORIGIN": "https://" + proxyName + ",http://" + lanName + ",https://operator.example.test", "CORS_ORIGINS": "https://operator.example.test", "FRONTEND_URL": "https://operator.example.test",
	"PORT": "4999", "SERVER_PROTOCOL": "https", "SERVER_HOST": "operator.example.test", "SERVER_PORT": "4999", "VITE_API_URL": "https://operator.example.test", "TZ": "Asia/Tokyo", "TIMEZONE": "Asia/Tokyo",
	"DB_CONNECTION_LIMIT": "41", "DB_POOL_TIMEOUT": "42", "DB_CONNECT_TIMEOUT": "43", "DB_IDLE_TIMEOUT": "444", "DB_MAX_LIFETIME": "1845", "DB_TRANSACTION_LONG_TIMEOUT": "46000",
	"DB_TRANSACTION_MAX_WAIT": "47000", "DB_TRANSACTION_TIMEOUT": "48000", "PM_DB_CONN_MAX_ATTEMPTS": "47", "PM_DB_CONN_WAIT_INTERVAL": "4", "HOST_POOL_MAX_CONNS": "9",
	"REDIS_HOST": "operator-redis", "REDIS_PORT": "6399", "REDIS_USER": "operator-redis-user", "REDIS_PASSWORD": "operator-redis-password", "REDIS_DB": "7", "REDIS_TLS": "true", "REDIS_TLS_VERIFY": "false",
	"REDIS_TLS_CA": "/operator/ca.pem", "REDIS_CONNECT_TIMEOUT_MS": "60001", "REDIS_COMMAND_TIMEOUT_MS": "60001",
	"LOG_LEVEL": "debug", "ENABLE_LOGGING": "true", "ENABLE_PPROF": "true", "PPROF_PORT": "6099", "MEMSTATS_INTERVAL_SEC": "99", "TRUST_PROXY": "true", "TRUSTED_PROXY_RANGES": "10.99.0.0/16", "ENABLE_HSTS": "true",
	"RATE_LIMIT_MAX": "10001", "RATE_LIMIT_WINDOW_MS": "900001", "AUTH_RATE_LIMIT_MAX": "10001", "AUTH_RATE_LIMIT_WINDOW_MS": "600001", "AGENT_RATE_LIMIT_MAX": "1001", "AGENT_RATE_LIMIT_WINDOW_MS": "60001",
	"PASSWORD_RATE_LIMIT_MAX": "51", "PASSWORD_RATE_LIMIT_WINDOW_MS": "900001", "AGENT_REPORTS_RETENTION_DAYS": "31", "PATCH_RUN_STALL_TIMEOUT_MIN": "31",
	"JSON_BODY_LIMIT": "7mb", "AGENT_UPDATE_BODY_LIMIT": "8mb", "AGENT_PING_BODY_LIMIT": "9kb", "COMPLIANCE_BODY_LIMIT": "33mb",
	"JWT_EXPIRES_IN": "2h", "MAX_LOGIN_ATTEMPTS": "9", "LOCKOUT_DURATION_MINUTES": "19", "MAX_TFA_ATTEMPTS": "9", "TFA_LOCKOUT_DURATION_MINUTES": "39", "TFA_REMEMBER_ME_EXPIRES_IN": "9d", "TFA_MAX_REMEMBER_SESSIONS": "9",
	"SESSION_INACTIVITY_TIMEOUT_MINUTES": "99", "AUTH_BROWSER_SESSION_COOKIES": "true", "DEFAULT_USER_ROLE": "operator", "SESSION_SECRET": "operator-session-secret-0123456789", "OUTBOUND_BLOCK_PRIVATE_ADDRESSES": "true",
	"METRICS_API_URL": "http://127.0.0.1:1/operator", "BILLING_SERVICE_URL": "http://operator-billing:1", "BILLING_PORTAL_URL": "https://operator-billing.example.test", "BILLING_INTERNAL_SECRET": "operator-billing-secret",
	"PATCHMON_LICENSE_SERVER_URL": "http://127.0.0.1:1", "PATCHMON_LICENSE_FILE": "/operator/licence.json", "PATCHMON_LICENSE_UPGRADE_URL": "https://operator.example.test/upgrade",
	"CVEAPI_URL": "http://127.0.0.1:1/operator", "CVEAPI_API_KEY": "operator-cveapi-key", "PATCHMON_SSH_KNOWN_HOSTS": "/nonexistent/operator/known_hosts", "SSG_CONTENT_DIR": "/nonexistent/operator/ssg",
	"OIDC_ENABLED": "true", "OIDC_ISSUER_URL": "http://127.0.0.1:1/operator", "OIDC_CLIENT_ID": "operator", "OIDC_CLIENT_SECRET": "operator-oidc-secret", "OIDC_REDIRECT_URI": "https://operator.example.test/api/v1/auth/oidc/callback",
	"OIDC_SCOPES": "openid operator", "OIDC_BUTTON_TEXT": "operator", "OIDC_AUTO_CREATE_USERS": "true", "OIDC_DEFAULT_ROLE": "operator", "OIDC_SYNC_ROLES": "true", "OIDC_SESSION_TTL": "601",
	"OIDC_ADMIN_GROUP": "operator", "OIDC_SUPERADMIN_GROUP": "operator", "OIDC_HOST_MANAGER_GROUP": "operator", "OIDC_READONLY_GROUP": "operator", "OIDC_USER_GROUP": "operator",
	"OIDC_ENFORCE_HTTPS": "false", "OIDC_TRUST_UNVERIFIED_EMAIL": "true", "OIDC_POST_LOGOUT_URI": "https://operator.example.test/bye",
	"PORTAL_HANDOFF_PUBLIC_KEYS": "k1=11qYAYKxCrfVS_7TyWQHOg7hcvPapiMlrwIaaPcHURo", "PORTAL_HANDOFF_ISSUER": "https://portal.operator.example.test", "PORTAL_HANDOFF_URL": "https://portal.operator.example.test/sign-in",
	"MCP_ISSUER_URL": "https://operator.example.test", "MCP_SECRET": strings.Repeat("o", 40), "MCP_CLIENTS": `[{"client_id":"operator","client_name":"operator","redirect_uris":["https://operator.example.test/callback"]}]`,
	"MCP_OAUTH_RATE_LIMIT_MAX": "3001", "MCP_OAUTH_RATE_LIMIT_WINDOW_MS": "600001",
	"ENV_FILE": "/nonexistent/operator.env", "AGENTS_DIR": "/nonexistent/operator/agents", "AGENT_BINARIES_DIR": "/nonexistent/operator/agents",
}

// shownInAWorkspace are the settings of the server that a workspace may know of, with the reason. All others on main's environment page must be in operatorEnv.
var shownInAWorkspace = map[string]string{
	"DATABASE_URL": "a change moves main to another database, so the test cannot set it", "JWT_SECRET": "a change ends every session", "AI_ENCRYPTION_KEY": "a change makes stored secrets unreadable", "APP_ENV": "the test needs development",
	"PASSWORD_MIN_LENGTH": "the form for a new password states the rule", "PASSWORD_REQUIRE_UPPERCASE": "as above", "PASSWORD_REQUIRE_LOWERCASE": "as above", "PASSWORD_REQUIRE_NUMBER": "as above", "PASSWORD_REQUIRE_SPECIAL": "as above",
	"REBOOTS_ENABLED": "it only blocks, and people must see why nothing reboots",
}

// pages is every page that answers GET, with and without a session.
func (p *process) pages(v via, token string) map[string]string {
	p.t.Helper()
	out := map[string]string{}
	err := chi.Walk(p.h.(chi.Routes), func(method, pattern string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		path := strings.NewReplacer("{hostId}", hostOne, "{hostID}", hostOne, "{id}", hostOne, "{apiId}", "api-1", "{queueName}", "session-cleanup").Replace(pattern)
		if method != http.MethodGet || strings.ContainsAny(path, "{*") || strings.HasSuffix(path, "/ws") || strings.HasSuffix(path, "/stream") || strings.HasSuffix(path, "/tfa/setup") {
			return nil
		}
		for name, as := range map[string]string{pattern: token, pattern + " without a session": ""} {
			rec := p.send(v, method, path, as, "")
			out[name] = fmt.Sprintf("%d %s", rec.Code, scrub(ordered(rec)))
		}
		return nil
	})
	if err != nil {
		p.t.Fatal(err)
	}
	return out
}

func ordered(rec *httptest.ResponseRecorder) string {
	var v any
	if json.Unmarshal(rec.Body.Bytes(), &v) != nil {
		return rec.Body.String()
	}
	b, _ := json.Marshal(inOrder(v))
	return string(b)
}

func differing(a, b map[string]string) []string {
	var out []string
	for name := range a {
		if a[name] != b[name] {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// The answers a workspace gives must not depend on the server's settings, its queue or anything in main.
func TestNothingOfTheServerShowsInAWorkspace(t *testing.T) {
	in := newInstall(t)
	in.reload(map[string]string{"MCP_ENABLED": "true", "MCP_ISSUER_URL": "https://" + proxyName, "MCP_SECRET": strings.Repeat("k", 40)})
	for address := range in.dbs {
		in.exec(address, `INSERT INTO mcp_settings (id, enabled) VALUES (1, true) ON CONFLICT (id) DO UPDATE SET enabled = true`)
	}
	quiet := in.start(true)
	token, mainToken := quiet.token(inAcme), quiet.token(byProxy)
	quiet.pages(inAcme, token)
	quiet.pages(byProxy, mainToken)
	mainBefore, before := quiet.pages(byProxy, mainToken), quiet.pages(inAcme, token)
	if again := quiet.pages(inAcme, token); len(differing(before, again)) != 0 {
		t.Fatalf("pages that differ from one request to the next: %v", differing(before, again))
	}

	in.reload(operatorEnv)
	in.exec("", `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, last_update, api_id, api_key, status)
		VALUES ('33333333-3333-4333-8333-333333333333', 'operator', 'linux', '1', NOW(), NOW(), 'api-main', $1, 'active')`, apiKey("", "api-main"))
	in.exec("", `UPDATE settings SET server_host = 'operator.example.test', timezone = 'Asia/Tokyo', metrics_anonymous_id = 'operator', log_level = 'debug', max_login_attempts = 9`)
	busy := in.start(true)
	if a, code := busy.dial(byProxy, "api-main", apiKey("", "api-main")); a == nil {
		t.Fatalf("main's agent: %d", code)
	}
	eventually(t, "main has an agent", func() bool { return busy.connected(byProxy, mainToken) == 1 })
	for range 3 {
		busy.enqueue(queue.NewSessionCleanupTask(""))
	}
	after := busy.pages(inAcme, token)
	if len(before) < 300 || len(after) != len(before) {
		t.Errorf("%d pages before, %d after", len(before), len(after))
	}
	for _, page := range differing(before, after) {
		t.Errorf("%s\n before %.400s\n after  %.400s", page, before[page], after[page])
	}
	for page, answer := range after {
		if strings.Contains(answer, "operator") || strings.Contains(answer, "PatchMon Cloud") {
			t.Errorf("%s: %.400s", page, answer)
		}
	}
	var environment struct{ Variables []struct{ Key string } }
	rec := busy.send(byProxy, http.MethodGet, "/api/v1/settings/environment", mainToken, "")
	if err := json.Unmarshal(rec.Body.Bytes(), &environment); err != nil || len(environment.Variables) < 30 {
		t.Fatalf("main's settings: %d %s", rec.Code, rec.Body)
	}
	for _, v := range environment.Variables {
		if operatorEnv[v.Key] == "" && shownInAWorkspace[v.Key] == "" {
			t.Errorf("%s: add it to operatorEnv, so that this test finds a page that shows it to a workspace", v.Key)
		}
		rec := busy.send(inAcme, http.MethodPatch, "/api/v1/settings/environment/"+v.Key, token, `{"value":"10gb"}`)
		if own := v.Key == "TIMEZONE" || v.Key == "REBOOTS_ENABLED"; (rec.Code == http.StatusForbidden) == own {
			t.Errorf("a workspace sets %s: %d %s", v.Key, rec.Code, rec.Body)
		}
	}
	mainPages := differing(mainBefore, busy.pages(byProxy, mainToken))
	for _, page := range []string{"/api/v1/settings/environment", "/api/v1/settings/env-config", "/api/v1/automation/stats", "/api/v1/ws/status/summary", "/api/v1/auth/oidc/config", "/api/v1/auth/oidc/settings", "/api/v1/mcp/clients", "/api/v1/settings/public", "/api/v1/license/status", "/api/v1/hosts/read-only-summary"} {
		if !slices.Contains(mainPages, page) {
			t.Errorf("%s must show the change on main, or this test sees nothing: %v", page, mainPages)
		}
	}
}
