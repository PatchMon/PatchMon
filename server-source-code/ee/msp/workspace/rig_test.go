package workspace

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	goredis "github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp"
	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace/engine"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	mainHost     = "patch.example.test"
	acmeHost     = "acme.example.test"
	testPassword = "Workspace-Test-Pass-9!"
)

// built is the api of the router made last.
var built *api

func TestMain(m *testing.M) {
	server.RegisterModuleRoutes(server.ModuleRoutes{User: func(r chi.Router, d server.ModuleDeps) {
		built = newAPI(d)
		built.routes(r)
	}})
	msp.Register(nil)
	os.Exit(pgtest.Main(m))
}

type rig struct {
	t       *testing.T
	d       *database.DB
	cfg     *config.Config
	src     *flakySource
	ws      *engine.Workspaces
	lic     *license.Service
	h       http.Handler
	api     *api
	queue   *asynq.Client
	tokens  map[string]string
	keyring licfmt.Keyring
	// hold stores a licence that began age ago and runs for 30 days, without the checks of an upload.
	hold func(modules []string, plan string, age time.Duration)
}

type flakySource struct {
	*Source
	fails atomic.Bool
}

func (s *flakySource) Workspaces(ctx context.Context) ([]engine.Workspace, error) {
	if s.fails.Load() {
		return nil, errors.New("read failed")
	}
	return s.Source.Workspaces(ctx)
}

type rigOptions struct {
	off, unlicensed bool
	// modules and plan replace those of the licence. clients adds client logins.
	modules []string
	plan    string
	clients bool
	// origins is the CORS_ORIGIN the server started with, when a test needs the workspaces to know it.
	origins string
}

func newRig(t *testing.T, o rigOptions) *rig {
	t.Helper()
	pgtest.URL(t)
	d := pgtest.OpenEmpty(t)
	ctx := context.Background()
	var name string
	if err := d.RawQueryRow(ctx, `SELECT current_database()`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(os.Getenv(pgtest.EnvURL))
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	mr := miniredis.RunT(t)
	for k, v := range map[string]string{"ENV_FILE": "/nonexistent", "DATABASE_URL": u.String(), "JWT_SECRET": "router-test-secret-0123456789abcdef",
		"AI_ENCRYPTION_KEY": "router-test-encryption-key-0123456", "APP_ENV": "development", "CORS_ORIGIN": "https://" + mainHost, "RATE_LIMIT_MAX": "1000000",
		"AUTH_RATE_LIMIT_MAX": "1000000", "MSP_WORKSPACES_ENABLED": "true", "HOST_POOL_MIN_CONNS": "0", "DB_CONNECT_TIMEOUT": "5",
		"REDIS_HOST": mr.Host(), "REDIS_PORT": mr.Port(), "REDIS_PASSWORD": "", "REDIS_USER": "", "REDIS_DB": "0"} {
		t.Setenv(k, v)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, d: d, cfg: cfg, src: &flakySource{Source: NewSource(d, cfg)}, tokens: map[string]string{}}
	log := slog.New(slog.DiscardHandler)
	var pools *hostctx.PoolCache
	if !o.off {
		if r.ws, err = engine.NewWorkspaces(ctx, r.src, cfg, engine.Main{DB: d, Origins: o.origins}, log); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(hostctx.EnableWorkspaces())
		pools = r.ws.Pools()
	}
	t.Cleanup(r.dropAll)
	hash, err := bcrypt.GenerateFromPassword([]byte(testPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	h := string(hash)
	for i, name := range []string{"root", "boss", "reader"} {
		role := []string{"superadmin", "admin", "readonly"}[i]
		if err := store.NewUsersStore(d).Create(ctx, &models.User{ID: uuid.NewString(), Username: name, Email: name + "@example.test", Role: role, IsActive: true, PasswordHash: &h}); err != nil {
			t.Fatal(err)
		}
	}
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	r.queue = asynq.NewClient(asynq.RedisClientOpt{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close(); _ = r.queue.Close() })
	r.lic, r.keyring, r.hold = licence(t, d, r.ws, !o.unlicensed)
	if o.modules != nil {
		r.hold(o.modules, o.plan, time.Hour)
	}
	if o.clients {
		clientscope.Install(msp.NewScopeHook(r.lic))
		t.Cleanup(func() { clientscope.Install(nil) })
	}
	r.h = server.NewRouter(ctx, cfg, d, rdb, nil, r.queue, nil, nil, pools, nil, nil, log, nil, r.lic)
	r.api = built
	r.api.checks.probe = r.through(func(req *http.Request) { req.Header.Set("X-Forwarded-Host", req.Host) })
	return r
}

// through sends the server's own request for an address check through a proxy.
func (r *rig) through(proxy func(*http.Request)) func(context.Context, string) (string, error) {
	return func(ctx context.Context, link string) (string, error) {
		req, err := probeRequest(ctx, link)
		if err != nil {
			return "", err
		}
		proxy(req)
		rec := httptest.NewRecorder()
		r.h.ServeHTTP(rec, req)
		return rec.Body.String(), nil
	}
}

// The licence of main. Every value of it must be found again if it shows somewhere.
const (
	licensee      = "Example Ltd"
	licenceMacs   = 4711
	licenceHosts  = 5123
	licenceIDs    = "00000000000000000000000001"
	licenceKeyEnd = "Q7XK"
)

func licence(t *testing.T, d *database.DB, ws *engine.Workspaces, active bool) (*license.Service, licfmt.Keyring, func([]string, string, time.Duration)) {
	t.Helper()
	var serving hostctx.Workspaces
	var normal database.DBProvider = d
	if ws != nil {
		ws.CountWith(Elsewhere(d, ws, slog.New(slog.DiscardHandler)))
		serving, normal = ws, hostctx.NormalDB(d)
	}
	ctx := hostctx.WithMain(context.Background(), serving)
	st := store.NewLicenseStore(normal)
	id, err := st.InstallIdentity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	kr, err := licfmt.NewKeyring(licfmt.Key{Kid: "off-unit", Class: licfmt.ClassOffline, PublicKey: pub})
	if err != nil {
		t.Fatal(err)
	}
	svc := license.NewService(st, kr, nil, license.Config{UpgradeURL: "https://" + mainHost + "/upgrade"}, nil)
	svc.ServeWorkspaces(serving)
	license.RegisterModule("msp", "MSP mode", "")
	license.RegisterModule("msp_clients", "Client logins", "")
	license.RegisterModule("pmvas", "CVE scanning", "")
	license.RegisterLimit(license.LimitInfo{Key: "pmvas", Label: license.CombinedHostsLabel, Module: "pmvas", External: true,
		Usage: func(ctx context.Context, tx store.SeatTx) (int, error) { return tx.MacOrVulnHosts(ctx) }})
	hosts := licenceHosts
	token := func(mode string, modules []string, plan string, age time.Duration) string {
		start := time.Now().UTC().Truncate(time.Second).Add(-age)
		end := start.Add(720 * time.Hour)
		tok, err := licfmt.Sign("off-unit", &licfmt.Payload{Customer: licensee, CustomerID: "cus_" + licenceIDs, DocID: "ldoc_" + licenceIDs,
			LicenceID: "lic_" + licenceIDs, InstallID: id.InstallID, Issued: start, NotBefore: start, Expires: end,
			TermEnd: end, GraceDays: 14, MaxHosts: &hosts, Mode: mode, Modules: modules, Limits: map[string]int{"pmvas": licenceMacs}, Plan: plan, V: licfmt.Version, OverLimit: licfmt.OverLimitWarn}, priv)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	hold := func(modules []string, plan string, age time.Duration) {
		t.Helper()
		if _, err := d.Exec(ctx, `UPDATE license_state SET revision = revision + 1, source = 'online', token = $1`, token(licfmt.ModeOnline, modules, plan, age)); err != nil {
			t.Fatal(err)
		}
		svc.EvictHost("")
	}
	if active {
		if err := svc.Upload(ctx, "", token(licfmt.ModeOffline, []string{"core", "msp", "pmvas"}, "community", time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	return svc, kr, hold
}

// dropAll removes what the test created on the database server.
func (r *rig) dropAll() {
	ctx := context.Background()
	rows, err := r.d.Queries.ListWorkspaces(ctx)
	if err != nil {
		r.t.Error(err)
	}
	for _, row := range rows {
		if err := (cluster{r.d}).drop(ctx, row.DatabaseName); err != nil {
			r.t.Error(err)
		}
	}
}

func (r *rig) send(host, token, method, path string, body any) *httptest.ResponseRecorder {
	r.t.Helper()
	raw := ""
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			r.t.Fatal(err)
		}
		raw = string(b)
	}
	req := httptest.NewRequest(method, path, strings.NewReader(raw))
	req.Host = "patchmon:3000"
	if host != "" {
		req.Header.Set("X-Forwarded-Host", host)
		req.Header.Set("X-Forwarded-Proto", "https")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	r.h.ServeHTTP(rec, req)
	return rec
}

func (r *rig) login(host, user, password string) (token string, rec *httptest.ResponseRecorder) {
	rec = r.send(host, "", http.MethodPost, "/api/v1/auth/login", map[string]string{"username": user, "password": password})
	var out struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out.Token, rec
}

// as sends a request to main's API as one of its users.
func (r *rig) as(user, method, path string, body any) *httptest.ResponseRecorder {
	r.t.Helper()
	if r.tokens[user] == "" {
		token, rec := r.login(mainHost, user, testPassword)
		if token == "" {
			r.t.Fatalf("sign in as %s: %d %s", user, rec.Code, rec.Body)
		}
		r.tokens[user] = token
	}
	return r.send(mainHost, r.tokens[user], method, "/api/v1/msp/workspaces"+path, body)
}

type answer struct {
	Server    serverBody      `json:"server"`
	CanManage bool            `json:"can_manage"`
	List      []workspaceBody `json:"workspaces"`
	Workspace workspaceBody   `json:"workspace"`
	Password  string          `json:"password"`
	Code      string          `json:"code"`
	Error     string          `json:"error"`
	Check     struct {
		ID, Address, State, Link, Problem, Message string
	} `json:"check"`
}

func (r *rig) want(rec *httptest.ResponseRecorder, status int, code string) answer {
	r.t.Helper()
	var a answer
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil || rec.Code != status || a.Code != code {
		r.t.Fatalf("answer %d %s, want %d %q", rec.Code, rec.Body, status, code)
	}
	return a
}

func (r *rig) checked(address string) string {
	r.t.Helper()
	a := r.want(r.as("root", http.MethodPost, "/address-checks", map[string]string{"address": address}), http.StatusOK, "")
	if a.Check.State != "passed" {
		r.t.Fatalf("check of %s: %+v", address, a.Check)
	}
	return a.Check.ID
}

func createBody(name, address, check string) map[string]any {
	return map[string]any{"name": name, "address": address, "check_id": check,
		"administrator": map[string]string{"first_name": "Ana", "last_name": "Ruiz", "username": "ana", "email": "ana@example.test"}}
}

func (r *rig) create(name, address string) answer {
	r.t.Helper()
	return r.want(r.as("root", http.MethodPost, "", createBody(name, address, r.checked(address))), http.StatusAccepted, "")
}

// settled waits until nothing runs for the workspace any more.
func (r *rig) settled(id string) workspaceBody {
	r.t.Helper()
	for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		w := r.want(r.as("root", http.MethodGet, "/"+id, nil), http.StatusOK, "").Workspace
		if w.Creation == nil || !w.Creation.Running {
			return w
		}
	}
	r.t.Fatal("the creation does not end")
	return workspaceBody{}
}

func (r *rig) active(name, address string) (workspaceBody, string) {
	r.t.Helper()
	a := r.create(name, address)
	w := r.settled(a.Workspace.ID)
	if w.State != active || !w.Served {
		r.t.Fatalf("not active: %+v %+v", w, w.Creation)
	}
	return w, a.Password
}

func (r *rig) count(sql string, args ...any) (n int) {
	r.t.Helper()
	if err := r.d.RawQueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		r.t.Fatal(err)
	}
	return n
}

func (r *rig) onServer(id string) (databases, roles int) {
	r.t.Helper()
	const name = `(SELECT database_name FROM msp_workspaces WHERE id = $1)`
	return r.count(`SELECT COUNT(*) FROM pg_database WHERE datname = `+name, id), r.count(`SELECT COUNT(*) FROM pg_roles WHERE rolname = `+name, id)
}
