package main

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

func TestParseUpgradeContextsArgs(t *testing.T) {
	good := map[string]upgradeContextsArgs{
		"":                      {},
		"--limit 4":             {limit: 4},
		"--suspended":           {suspended: true},
		"--suspended --limit=8": {limit: 8, suspended: true},
	}
	for in, want := range good {
		if got, err := parseUpgradeContextsArgs(strings.Fields(in)); err != nil || got != want {
			t.Errorf("%q: %+v, %v", in, got, err)
		}
	}
	for _, in := range []string{"--limit 0", "--limit 9", "--limit -1", "--limit two", "--all", "ctx", "--limit 2 ctx"} {
		if _, err := parseUpgradeContextsArgs(strings.Fields(in)); err == nil || !strings.Contains(err.Error(), "usage:") {
			t.Errorf("%q: %v", in, err)
		}
	}
}

func upgradeCommandEnv(t *testing.T, registryURL string) {
	t.Helper()
	t.Setenv("ENV_FILE", "/nonexistent")
	t.Setenv("DATABASE_URL", "postgresql://u:p@127.0.0.1:1/none")
	t.Setenv("JWT_SECRET", "command-test-secret-0123456789abcdef")
	t.Setenv("AI_ENCRYPTION_KEY", "command-test-encryption-key-012345")
	t.Setenv("REGISTRY_DATABASE_URL", registryURL)
	t.Setenv("CORS_ORIGIN", "http://example.com")
	t.Setenv("APP_ENV", "development")
	t.Setenv("REDIS_HOST", "127.0.0.1")
	t.Setenv("REDIS_PORT", "1")
}

func TestUpgradeContextsCommand(t *testing.T) {
	ctx := context.Background()
	registry := pgtest.OpenEmpty(t)
	var name string
	if err := registry.RawQueryRow(ctx, `SELECT current_database()`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	ready := u.String()
	u.Path = "/" + name
	registryURL := u.String()
	u.Path = "/patchmon_test_not_there"
	u.User = url.UserPassword(u.User.Username(), "s3cr3t-in-the-url")
	missing := u.String()
	for _, sql := range []string{
		`CREATE TABLE tenants (id TEXT PRIMARY KEY, slug TEXT, host TEXT UNIQUE, database_url TEXT, backend_url TEXT DEFAULT '', status TEXT, max_db_connections INT,
			min_db_connections INT, max_users INT, max_hosts INT, modules TEXT, created_at TIMESTAMPTZ DEFAULT now(), updated_at TIMESTAMPTZ DEFAULT now())`,
		`CREATE TABLE tenant_domains (domain TEXT, tenant_id TEXT, domain_type TEXT, status TEXT)`,
	} {
		if _, err := registry.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	set := func(id, dbURL, status string) {
		t.Helper()
		if _, err := registry.Exec(ctx, `INSERT INTO tenants (id, slug, host, database_url, status) VALUES ($1, $1, $1 || '.example.test', $2, $3)
			ON CONFLICT (id) DO UPDATE SET database_url = excluded.database_url, status = excluded.status`, id, dbURL, status); err != nil {
			t.Fatal(err)
		}
	}
	set("a", ready, "active")
	set("b", ready, "active")
	set("s", missing, "suspended")
	set("p", missing, "provisioning")
	upgradeCommandEnv(t, registryURL)
	took := regexp.MustCompile(`(in|after) [0-9.]+m?s`)
	stamp := regexp.MustCompile(`(?m)^2[0-9]{3}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z `)
	run := func(want int, args ...string) string {
		t.Helper()
		var out, errs strings.Builder
		if code := upgradeContextsCommand(args, &out, &errs); code != want {
			t.Errorf("%v: exit code %d, want %d\n%s%s", args, code, want, out.String(), errs.String())
		}
		if strings.Contains(out.String()+errs.String(), "s3cr3t-in-the-url") || strings.Contains(out.String(), "postgres://") {
			t.Errorf("%v: the output has a database URL:\n%s%s", args, out.String(), errs.String())
		}
		if lines, stamps := strings.Count(out.String(), "\n"), len(stamp.FindAllString(out.String(), -1)); lines != stamps {
			t.Errorf("%v: %d of %d lines start with the time in UTC:\n%s", args, stamps, lines, out.String())
		}
		return took.ReplaceAllString(stamp.ReplaceAllString(out.String(), ""), "$1 T")
	}

	const limits = " at a time; a server that runs has its own limit on top\n"
	if got := run(0); !strings.HasPrefix(got, "at most 2"+limits+"active [1/2] ") || !strings.HasSuffix(got,
		"active: 2 contexts, 0 upgraded, 2 already up to date, 0 failed, in T\nsuspended: 1 contexts left out; --suspended upgrades them, and they stay suspended\n") ||
		strings.Contains(got, "s.example.test") {
		t.Errorf("default run:\n%s", got)
	}
	got := run(1, "--suspended", "--limit", "1")
	if !strings.HasPrefix(got, "at most 1"+limits+"suspended [1/1] s.example.test: failed after T: the database refused: ") ||
		!strings.HasSuffix(got, "suspended: 1 contexts, 0 upgraded, 0 already up to date, 1 failed, in T\nactive: 2 contexts left out; run the command without --suspended for them\n") {
		t.Errorf("a failed suspended context:\n%s", got)
	}
	set("s", ready, "suspended")
	if got := run(0, "--suspended"); !strings.Contains(got, "suspended [1/1] s.example.test: already up to date") || strings.Contains(got, "a.example.test") {
		t.Errorf("suspended contexts:\n%s", got)
	}
	var status string
	if err := registry.RawQueryRow(ctx, `SELECT status FROM tenants WHERE id = 's'`).Scan(&status); err != nil || status != "suspended" {
		t.Errorf("the suspended context is now %q (%v)", status, err)
	}
	set("b", missing, "active")
	if got := run(1); !strings.Contains(got, "b.example.test: failed after T: ") || !strings.Contains(got, "active: 2 contexts, 0 upgraded, 1 already up to date, 1 failed, in T\n") {
		t.Errorf("a failed active context:\n%s", got)
	}
	if _, err := registry.Exec(ctx, `UPDATE tenants SET status = 'provisioning'`); err != nil {
		t.Fatal(err)
	}
	run(1)
	run(0, "--suspended")
	if _, err := registry.Exec(ctx, `DROP TABLE tenants`); err != nil {
		t.Fatal(err)
	}
	run(1)
}

func TestTheFirstSignalStopsAndTheSecondEndsTheCommand(t *testing.T) {
	signals := make(chan os.Signal, 2)
	exits := make(chan int, 1)
	var errs strings.Builder
	ctx, stop := stopOnSignal(context.Background(), signals, &errs, func(code int) { exits <- code })
	defer stop()
	signals <- syscall.SIGHUP
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the first signal did not stop the command")
	}
	signals <- syscall.SIGHUP
	select {
	case code := <-exits:
		t.Fatalf("a terminal that went away ended the process with %d", code)
	case <-time.After(100 * time.Millisecond):
	}
	if !strings.Contains(errs.String(), "second signal ends the command at once") {
		t.Errorf("hint %q", errs.String())
	}
	signals <- os.Interrupt
	select {
	case code := <-exits:
		if code != 130 {
			t.Errorf("exit code %d, want 130", code)
		}
	case <-time.After(5 * time.Second):
		t.Error("the second signal did not end the command")
	}
}

func TestUpgradeContextsCommandRefusesAServerWithoutARegistry(t *testing.T) {
	upgradeCommandEnv(t, "")
	var out, errs strings.Builder
	if code := upgradeContextsCommand(nil, &out, &errs); code != 1 || !strings.Contains(errs.String(), "or with MSP_WORKSPACES_ENABLED only") || out.Len() != 0 {
		t.Errorf("code %d, out %q, err %q", code, out.String(), errs.String())
	}
	if code := upgradeContextsCommand([]string{"--all"}, &out, &errs); code != 2 || !strings.Contains(errs.String(), "exit codes:") {
		t.Errorf("wrong usage: code %d, err %q", code, errs.String())
	}
}

// TestUpgradeContextsProcess is not a test: the tests below run it as a process of its own.
func TestUpgradeContextsProcess(t *testing.T) {
	if os.Getenv("UPGRADE_CONTEXTS_PROCESS") == "" {
		t.Skip("only as a child process")
	}
	code := upgradeContextsCommand([]string{"--limit", "1"}, os.Stdout, os.Stderr)
	if os.Getenv("UPGRADE_CONTEXTS_LATE_HANGUP") != "" {
		if self, err := os.FindProcess(os.Getpid()); err == nil {
			_ = self.Signal(syscall.SIGHUP)
		}
		time.Sleep(100 * time.Millisecond)
	}
	os.Exit(code)
}

func emptyContexts(t *testing.T, n int) (registryURL string, dbs []*database.DB) {
	t.Helper()
	ctx := context.Background()
	open := func() (*database.DB, string) {
		d := pgtest.OpenEmpty(t)
		var name string
		if err := d.RawQueryRow(ctx, `SELECT current_database()`).Scan(&name); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Exec(ctx, `DROP SCHEMA public CASCADE`); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Exec(ctx, `CREATE SCHEMA public`); err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(pgtest.URL(t))
		if err != nil {
			t.Fatal(err)
		}
		u.Path = "/" + name
		return d, u.String()
	}
	registry, registryURL := open()
	for _, sql := range []string{
		`CREATE TABLE tenants (id TEXT PRIMARY KEY, slug TEXT, host TEXT UNIQUE, database_url TEXT, backend_url TEXT DEFAULT '', status TEXT, max_db_connections INT,
			min_db_connections INT, max_users INT, max_hosts INT, modules TEXT, created_at TIMESTAMPTZ DEFAULT now(), updated_at TIMESTAMPTZ DEFAULT now())`,
		`CREATE TABLE tenant_domains (domain TEXT, tenant_id TEXT, domain_type TEXT, status TEXT)`,
	} {
		if _, err := registry.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	for i := range n {
		d, dbURL := open()
		dbs = append(dbs, d)
		if _, err := registry.Exec(ctx, `INSERT INTO tenants (id, slug, host, database_url, status) VALUES ($1, $1, $1 || '.example.test', $2, 'active')`, fmt.Sprintf("ctx%d", i), dbURL); err != nil {
			t.Fatal(err)
		}
	}
	return registryURL, dbs
}

func schemaOf(d *database.DB) (version int, dirty bool) {
	_ = d.RawQueryRow(context.Background(), `SELECT version, dirty FROM schema_migrations`).Scan(&version, &dirty)
	return version, dirty
}

func TestTheCommandOutlivesItsTerminal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("signals")
	}
	process := func(registryURL string) *exec.Cmd {
		upgradeCommandEnv(t, registryURL)
		cmd := exec.Command(os.Args[0], "-test.run=^TestUpgradeContextsProcess$")
		cmd.Env = append(os.Environ(), "UPGRADE_CONTEXTS_PROCESS=1")
		return cmd
	}

	t.Run("closed pipe", func(t *testing.T) {
		registryURL, dbs := emptyContexts(t, 2)
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		_ = r.Close()
		cmd := process(registryURL)
		cmd.Stdout, cmd.Stderr = w, w
		if err := cmd.Run(); err != nil {
			t.Errorf("the command whose output nobody reads: %v", err)
		}
		_ = w.Close()
		for i, d := range dbs {
			if version, dirty := schemaOf(d); version < 100 || dirty {
				t.Errorf("context %d is at %d, dirty %v", i, version, dirty)
			}
		}
	})

	t.Run("hang-up after the last line", func(t *testing.T) {
		registryURL, _ := emptyContexts(t, 0)
		cmd := process(registryURL)
		cmd.Env = append(cmd.Env, "UPGRADE_CONTEXTS_LATE_HANGUP=1")
		_ = cmd.Run()
		if code := cmd.ProcessState.ExitCode(); code != 1 {
			t.Errorf("exit code %d, want 1", code)
		}
	})

	t.Run("hang-up", func(t *testing.T) {
		registryURL, dbs := emptyContexts(t, 3)
		cmd := process(registryURL)
		var out strings.Builder
		cmd.Stdout = &out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			if version, _ := schemaOf(dbs[0]); version > 10 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the command did not start to migrate")
			}
		}
		for range 3 {
			_ = cmd.Process.Signal(syscall.SIGHUP)
			time.Sleep(10 * time.Millisecond)
		}
		_ = cmd.Wait()
		if code := cmd.ProcessState.ExitCode(); code != 1 {
			t.Errorf("exit code %d, want 1", code)
		}
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		if last := lines[len(lines)-1]; !regexp.MustCompile(`Z stopped: [23] not done, run the command again$`).MatchString(last) || strings.Contains(out.String(), "failed after") {
			t.Errorf("output after a hang-up:\n%s", out.String())
		}
		for i, d := range dbs {
			if version, dirty := schemaOf(d); dirty {
				t.Errorf("context %d is dirty at %d", i, version)
			}
		}
	})
}

func TestUpgradeContextsCommandOnAServerWithWorkspaces(t *testing.T) {
	ctx := context.Background()
	main := pgtest.OpenEmpty(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := main.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%v in %s", err, sql)
		}
	}
	u, err := url.Parse(pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := main.RawQueryRow(ctx, `SELECT '/' || current_database()`).Scan(&u.Path); err != nil {
		t.Fatal(err)
	}
	name := "patchmon_ws_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	upgradeCommandEnv(t, "")
	t.Setenv("DATABASE_URL", u.String())
	t.Setenv("MSP_WORKSPACES_ENABLED", "true")
	enc, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	password, err := enc.Encrypt("workspace-pass")
	if err != nil {
		t.Fatal(err)
	}
	exec(`CREATE ROLE ` + name + ` LOGIN PASSWORD 'workspace-pass'`)
	t.Cleanup(func() {
		exec(`DROP DATABASE IF EXISTS ` + name + ` WITH (FORCE)`)
		exec(`DROP ROLE ` + name)
	})
	exec(`CREATE DATABASE ` + name + ` OWNER ` + name + ` TEMPLATE template0`)
	run := func(code int, text string, args ...string) {
		t.Helper()
		var out, errs strings.Builder
		if got := upgradeContextsCommand(args, &out, &errs); got != code || !strings.Contains(out.String()+errs.String(), text) {
			t.Errorf("%v: code %d, want %d and %q\n%s%s", args, got, code, text, out.String(), errs.String())
		}
	}
	run(1, "this server has no active workspace")
	t.Setenv("MSP_WORKSPACES_ENABLED", "")
	run(1, "or with MSP_WORKSPACES_ENABLED only")
	t.Setenv("MSP_WORKSPACES_ENABLED", "true")
	exec(`INSERT INTO msp_workspaces (id, name, address, state, database_name, password_enc, admin_username, admin_email, admin_first_name, admin_last_name, active_at)
		VALUES ('w', 'Acme', 'acme.example.test', 'active', $1, $2, 'ana', 'ana@example.test', 'Ana', 'A', now())`, name, password)
	exec(`UPDATE schema_migrations SET version = version - 1`)
	run(1, "start the server first")
	exec(`UPDATE schema_migrations SET version = version + 1`)
	run(0, "active [1/1] acme.example.test: done, schema 0 to ")
	run(0, "active [1/1] acme.example.test: already up to date")
	t.Setenv("MSP_WORKSPACES_ENABLED", "")
	run(0, "active [1/1] acme.example.test: already up to date")
	exec(`UPDATE msp_workspaces SET state = 'suspended', suspended_at = now()`)
	run(0, "suspended [1/1] acme.example.test: already up to date", "--suspended")
	run(1, "this server has no active workspace")
}
