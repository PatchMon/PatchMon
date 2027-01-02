package msp_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	goredis "github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"

	"github.com/PatchMon/PatchMon/server-source-code/ee"
	"github.com/PatchMon/PatchMon/server-source-code/ee/msp"
	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace/engine"
	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace/engine/enginetest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink"
	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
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
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

const testPassword = "Client-Scope-Pass-9!"

var (
	registerOnce   sync.Once
	registeredHook clientscope.Hook
)

type rig struct {
	t     testing.TB
	h     http.Handler
	d     *database.DB
	hook  clientscope.Hook
	lic   *license.Service
	reg   *agentregistry.Registry
	queue *asynq.Inspector
	redis *miniredis.Miniredis
	hash  string
	alpha *owner
	beta  *owner
	mu    sync.Mutex
	fails []string
	// main is the context of main, on a server with a workspace.
	main context.Context
}

type rigOptions struct {
	modules []string
	noRole  bool
	noHook  bool
	// workspace, when set, is served at workspaceAddress, and r.d is main.
	workspace *database.DB
}

const workspaceAddress = "acme.example.test"

func newRig(t testing.TB, o rigOptions) *rig {
	t.Helper()
	for k, v := range map[string]string{
		"ENV_FILE": "/nonexistent", "DATABASE_URL": "postgres://unused.invalid/unused", "JWT_SECRET": "router-test-secret-0123456789abcdef",
		"AI_ENCRYPTION_KEY": "router-test-encryption-key-0123456", "APP_ENV": "development", "CORS_ORIGIN": "http://a.example.com",
		"RATE_LIMIT_MAX": "10000000", "AUTH_RATE_LIMIT_MAX": "10000000", "PASSWORD_RATE_LIMIT_MAX": "10000000", "AGENT_RATE_LIMIT_MAX": "10000000",
		"MCP_ENABLED": "true", "MCP_ISSUER_URL": "http://localhost:3000", "MCP_SECRET": strings.Repeat("k", 40),
		"MCP_CLIENTS": `[{"client_id":"test","client_name":"Test app","redirect_uris":["http://127.0.0.1:8089/callback"]}]`,
	} {
		t.Setenv(k, v)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	d := pgtest.OpenEmpty(t)
	registerOnce.Do(func() { ee.Register(nil); registeredHook = clientscope.Installed() })
	lic := signedLicence(t, d, o.modules)
	hook := msp.NewScopeHook(lic)
	t.Cleanup(func() { msp.ResetPools(hook) })
	r := &rig{t: t, d: d, hook: hook, lic: lic, reg: agentregistry.New()}
	msp.OnQueryError(hook, func(sql string, err error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.fails = append(r.fails, err.Error()+" in "+strings.Join(strings.Fields(sql), " "))
	})
	clientscope.Install(hook)
	if o.noHook {
		clientscope.Install(nil)
	}
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	qo := asynq.RedisClientOpt{Addr: mr.Addr()}
	qc, qi := asynq.NewClient(qo), asynq.NewInspector(qo)
	t.Cleanup(func() { _ = qc.Close(); _ = qi.Close() })
	r.queue, r.redis = qi, mr
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	enc, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	links := accountlink.NewService(accountlink.ConfigFrom(cfg, nil), store.NewAccountLinkStore(d), r.lic, store.NewAuditLogsStore(d), enc, &hostctx.RedisResolver{Default: rdb}, log)
	var pools *hostctx.PoolCache
	if o.workspace != nil {
		row := engine.Workspace{ID: "a", Address: workspaceAddress, State: engine.WorkspaceActive, DatabaseURL: "postgresql://u:p@127.0.0.1:1/a"}
		pools = enginetest.Workspaces(t, enginetest.NewSource(row), map[string]*database.DB{workspaceAddress: o.workspace}).Pools()
		r.main = hostctx.WithMain(context.Background(), pools.Workspaces())
	}
	r.h, _ = server.NewRouters(context.Background(), cfg, d, rdb, r.reg, qc, qi, nil, pools, nil, nil, log, nil, r.lic, links)
	hash, err := bcrypt.GenerateFromPassword([]byte(testPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	r.hash = string(hash)
	if !o.noRole {
		if st, err := msp.EnsureRole(context.Background(), d); err != nil || st.State != "ready" {
			t.Fatalf("client role: %+v %v", st, err)
		}
	}
	return r
}

func signedLicence(t testing.TB, d *database.DB, modules []string) *license.Service {
	t.Helper()
	ctx := context.Background()
	st := store.NewLicenseStore(d)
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
	svc := license.NewService(st, kr, nil, license.Config{}, nil)
	if len(modules) == 0 {
		return svc
	}
	now := time.Now().UTC().Truncate(time.Second)
	hosts := 5000
	limits := map[string]int{}
	if slices.Contains(modules, "pmvas") {
		limits["pmvas_scans_day"] = 5
	}
	tok, err := licfmt.Sign("off-unit", &licfmt.Payload{
		Customer: "Example Ltd", CustomerID: "cus_00000000000000000000000001", DocID: "ldoc_00000000000000000000000001",
		LicenceID: "lic_00000000000000000000000001", InstallID: id.InstallID,
		Issued: now.Add(-time.Hour), NotBefore: now.Add(-time.Hour), Expires: now.Add(30 * 24 * time.Hour), TermEnd: now.Add(30 * 24 * time.Hour),
		GraceDays: 14, MaxHosts: &hosts, Mode: licfmt.ModeOffline, Modules: append([]string{"core"}, modules...), Plan: "community", V: licfmt.Version, OverLimit: licfmt.OverLimitWarn, Limits: limits,
	}, priv)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Upload(ctx, "", tok); err != nil {
		t.Fatal(err)
	}
	return svc
}

func (r *rig) exec(sql string, args ...any) {
	r.t.Helper()
	if _, err := r.d.Exec(context.Background(), sql, args...); err != nil {
		r.t.Fatalf("%v in %.300s", err, sql)
	}
}

func (r *rig) insert(table string, row map[string]any) {
	r.t.Helper()
	cols := make([]string, 0, len(row))
	for c := range row {
		cols = append(cols, c)
	}
	sort.Strings(cols)
	marks, vals := make([]string, len(cols)), make([]any, len(cols))
	for i, c := range cols {
		marks[i], vals[i] = fmt.Sprintf("$%d", i+1), row[c]
	}
	r.exec("INSERT INTO "+table+" ("+strings.Join(cols, ", ")+") VALUES ("+strings.Join(marks, ", ")+")", vals...)
}

func (r *rig) user(name, role, clientID string) (id string) {
	r.t.Helper()
	first := name + "-first"
	u := &models.User{ID: uuid.NewString(), Username: name, Email: name + "@example.com", FirstName: &first, Role: "user", IsActive: true, PasswordHash: &r.hash}
	if err := store.NewUsersStore(r.d).Create(context.Background(), u); err != nil {
		r.t.Fatal(err)
	}
	stored := role
	if clientID != "" {
		stored = models.RoleMSPClient
	}
	r.exec(`UPDATE users SET role = $1 WHERE id = $2`, stored, u.ID)
	if clientID != "" {
		r.insert("msp_client_users", map[string]any{"user_id": u.ID, "client_id": clientID, "role": role})
	}
	return u.ID
}

func (r *rig) login(name string) string {
	r.t.Helper()
	rec := r.do("", http.MethodPost, "/api/v1/auth/login", `{"username":"`+name+`","password":"`+testPassword+`"}`)
	var resp struct {
		Token string `json:"token"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &resp) != nil || resp.Token == "" {
		r.t.Fatalf("login %s: %d %s", name, rec.Code, rec.Body.String())
	}
	return resp.Token
}

func (r *rig) do(token, method, path, body string) *httptest.ResponseRecorder {
	r.t.Helper()
	req := httptest.NewRequest(method, "http://a.example.com"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	r.h.ServeHTTP(rec, req)
	return rec
}

func (r *rig) queryErrors() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.fails
	r.fails = nil
	return out
}
