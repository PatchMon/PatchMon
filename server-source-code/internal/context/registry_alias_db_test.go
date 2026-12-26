package context

import (
	"bytes"
	stdctx "context"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/jackc/pgx/v5"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

const registryTenantsDDL = `
	DROP TABLE IF EXISTS tenant_domains;
	DROP TABLE IF EXISTS tenants;
	CREATE TABLE tenants (
		id TEXT PRIMARY KEY,
		slug TEXT NOT NULL UNIQUE,
		host TEXT NOT NULL UNIQUE,
		database_url TEXT,
		backend_url TEXT NOT NULL,
		status TEXT NOT NULL DEFAULT 'active',
		max_db_connections INT,
		min_db_connections INT,
		max_users INT,
		max_hosts INT,
		modules TEXT,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);
	INSERT INTO tenants (id, slug, host, database_url, backend_url, status) VALUES
		('c1', 'ctx1', 'ctx1.example.test', 'postgresql://u:p@127.0.0.1:1/one', 'http://b', 'active'),
		('c2', 'ctx2', 'ctx2.example.test', 'postgresql://u:p@127.0.0.1:1/two', 'http://b', 'active'),
		('c3', 'ctx3', 'ctx3.example.test', 'postgresql://u:p@127.0.0.1:1/three', 'http://b', 'suspended');`

const registryDomainsLegacyDDL = `
	CREATE TABLE tenant_domains (
		id          TEXT PRIMARY KEY DEFAULT gen_random_uuid()::text,
		tenant_id   TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
		domain      TEXT NOT NULL UNIQUE,
		domain_type TEXT NOT NULL DEFAULT 'subdomain',
		region      TEXT,
		verified    BOOLEAN NOT NULL DEFAULT TRUE,
		created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);
	INSERT INTO tenant_domains (tenant_id, domain, domain_type) VALUES ('c1', 'legacy.customer.test', 'custom');`

const registryDomainsStatusDDL = `
	ALTER TABLE tenant_domains ADD COLUMN status TEXT NOT NULL DEFAULT 'pending';`

func registryOn(t *testing.T, ddl ...string) (*Registry, *bytes.Buffer) {
	t.Helper()
	url := pgtest.URL(t)
	ctx := stdctx.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range ddl {
		if _, err := conn.Exec(ctx, s); err != nil {
			t.Fatalf("%v\n%s", err, s)
		}
	}
	_ = conn.Close(ctx)
	var buf bytes.Buffer
	r, err := NewRegistry(ctx, url, time.Hour, slog.New(slog.NewTextHandler(&buf, nil)))
	if err != nil {
		t.Fatalf("a registry without usable custom domain rows must still start: %v", err)
	}
	t.Cleanup(r.Close)
	return r, &buf
}

func TestTheRegistryPoolSwitchesJITOff(t *testing.T) {
	r, _ := registryOn(t, registryTenantsDDL)
	var jit string
	if err := r.pool.QueryRow(stdctx.Background(), `SELECT current_setting('jit')`).Scan(&jit); err != nil || jit != "off" {
		t.Errorf("jit = %q (%v), want off", jit, err)
	}
}

func wantOnlySignUpHostnames(t *testing.T, r *Registry) {
	t.Helper()
	hosts := r.ListHosts()
	slices.Sort(hosts)
	if !slices.Equal(hosts, []string{"ctx1.example.test", "ctx2.example.test"}) {
		t.Fatalf("ListHosts = %v", hosts)
	}
	r.mu.RLock()
	n := len(r.byHost)
	r.mu.RUnlock()
	if n != 2 {
		t.Fatalf("want two hostnames resolving, have %d", n)
	}
}

func TestRegistryStartsWithoutTheDomainsTable(t *testing.T) {
	r, buf := registryOn(t, registryTenantsDDL)
	wantOnlySignUpHostnames(t, r)
	if !strings.Contains(buf.String(), "custom domains not loaded") {
		t.Fatalf("want a warning, got %s", buf.String())
	}
}

func TestRegistryStartsOnTheSchemaWithoutStatus(t *testing.T) {
	r, buf := registryOn(t, registryTenantsDDL, registryDomainsLegacyDDL)
	wantOnlySignUpHostnames(t, r)
	if r.GetByHost("legacy.customer.test") != nil {
		t.Fatal("a row from before the status column must stay dark")
	}
	if !strings.Contains(buf.String(), "custom domains not loaded") {
		t.Fatalf("want a warning, got %s", buf.String())
	}
}

func TestRegistryLoadsOnlyActiveCustomDomains(t *testing.T) {
	r, buf := registryOn(t, registryTenantsDDL, registryDomainsLegacyDDL, registryDomainsStatusDDL, `
		INSERT INTO tenant_domains (tenant_id, domain, domain_type, status) VALUES
			('c1', 'patch.customer.test',    'custom',    'active'),
			('c1', 'pending.customer.test',  'custom',    'pending'),
			('c1', 'verified.customer.test', 'custom',    'verified'),
			('c1', 'disabled.customer.test', 'custom',    'disabled'),
			('c1', 'rejected.customer.test', 'custom',    'rejected'),
			('c1', 'upper.customer.test',    'custom',    'ACTIVE'),
			('c2', 'sub.customer.test',      'subdomain', 'active'),
			('c3', 'paused.customer.test',   'custom',    'active'),
			('c2', 'ctx1.example.test',      'custom',    'active'),
			('c2', 'ctx3.example.test',      'custom',    'active');`)

	e := r.GetByHost("patch.customer.test")
	if e == nil || e.ID != "c1" || e != r.GetByHost("ctx1.example.test") || !slices.Equal(e.Aliases, []string{"patch.customer.test"}) {
		t.Fatalf("active custom domain must resolve to its context's entry, got %+v", e)
	}
	for _, dark := range []string{
		"legacy.customer.test", "pending.customer.test", "verified.customer.test", "disabled.customer.test",
		"rejected.customer.test", "upper.customer.test", "sub.customer.test", "paused.customer.test", "ctx3.example.test",
	} {
		if r.GetByHost(dark) != nil {
			t.Errorf("%s must not resolve", dark)
		}
	}
	if got := r.GetByHost("ctx1.example.test"); got.ID != "c1" {
		t.Fatalf("a custom domain row must never take over a sign-up hostname, got %s", got.ID)
	}
	for _, want := range []string{"another hostname already in use", "sign-up hostname of a context that is not active"} {
		if !strings.Contains(buf.String(), want) {
			t.Fatalf("want a warning containing %q, got %s", want, buf.String())
		}
	}
	hosts := r.ListHosts()
	slices.Sort(hosts)
	if !slices.Equal(hosts, []string{"ctx1.example.test", "ctx2.example.test"}) {
		t.Fatalf("ListHosts = %v", hosts)
	}

	conn, err := pgx.Connect(stdctx.Background(), pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(stdctx.Background()) }()
	if _, err := conn.Exec(stdctx.Background(), `UPDATE tenant_domains SET status = 'disabled' WHERE domain = 'patch.customer.test'`); err != nil {
		t.Fatal(err)
	}
	if err := r.Reload(stdctx.Background()); err != nil {
		t.Fatal(err)
	}
	if r.GetByHost("patch.customer.test") != nil {
		t.Fatal("a disabled custom domain must stop resolving on reload")
	}
}
