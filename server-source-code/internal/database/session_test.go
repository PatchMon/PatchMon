package database_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func wantJITOff(t *testing.T, name string, q querier) (pid int) {
	t.Helper()
	var jit string
	if err := q.QueryRow(context.Background(), `SELECT current_setting('jit'), pg_backend_pid()`).Scan(&jit, &pid); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if jit != "off" {
		t.Errorf("%s: jit = %s on connection %d, want off", name, jit, pid)
	}
	return pid
}

func TestEveryPoolSwitchesJITOff(t *testing.T) {
	ctx := context.Background()
	dbURL := pgtest.URL(t)
	conn, err := pgx.Connect(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	var server string
	if err := conn.QueryRow(ctx, `SELECT current_setting('jit')`).Scan(&server); err != nil {
		t.Fatal(err)
	}
	_ = conn.Close(ctx)
	if server != "on" {
		t.Skipf("the test server itself has jit = %s", server)
	}

	cfg := &config.Config{DatabaseURL: dbURL, DBConnectionLimit: 3, DBConnectTimeout: pgtest.ConnectTimeout, DBConnMaxAttempts: 1}
	main, err := database.NewDB(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer main.Close()
	perContext, err := database.NewFromURL(ctx, dbURL, 3, 1, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer perContext.Close()
	for name, d := range map[string]*database.DB{"main": main, "context": perContext} {
		pids := map[int]bool{}
		for range 3 {
			tx, err := d.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			pids[wantJITOff(t, name, tx)] = true
		}
		if len(pids) != 3 {
			t.Errorf("%s: %d connections looked at, want 3", name, len(pids))
		}
	}
	pool, err := database.NewPool(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	wantJITOff(t, "pool", pool)
}

func TestNewConnectionsAfterTheLifetimeKeepJITOffAndHeldOnesStay(t *testing.T) {
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(database.NormalizeURL(pgtest.URL(t)))
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns, cfg.MinConns = 2, 1
	cfg.MaxConnLifetime, cfg.HealthCheckPeriod = 200*time.Millisecond, 50*time.Millisecond
	database.WithoutJIT(cfg)
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	held, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := held.Exec(ctx, `SELECT pg_advisory_xact_lock(20261226)`); err != nil {
		t.Fatal(err)
	}
	holder := wantJITOff(t, "lock holder", held)

	pids := map[int]bool{}
	for deadline := time.Now().Add(10 * time.Second); len(pids) < 3; time.Sleep(60 * time.Millisecond) {
		pids[wantJITOff(t, "after the lifetime", pool)] = true
		if time.Now().After(deadline) {
			t.Fatalf("only %d connections in 10 seconds, want new ones after the lifetime", len(pids))
		}
	}
	var free bool
	if err := pool.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(20261226)`).Scan(&free); err != nil || free {
		t.Errorf("the held lock was lost (free %v, %v)", free, err)
	}
	if now := wantJITOff(t, "lock holder", held); now != holder {
		t.Errorf("the transaction moved from connection %d to %d", holder, now)
	}
	if err := held.Commit(ctx); err != nil {
		t.Errorf("commit after the lifetime: %v", err)
	}
}

func TestAServerThatRefusesTheSettingStillConnects(t *testing.T) {
	ctx := context.Background()
	u, err := url.Parse(pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	cfg, err := pgxpool.ParseConfig(u.String())
	if err != nil {
		t.Fatal(err)
	}
	database.ResetJITWarning()
	database.WithoutJIT(cfg)
	conn, err := pgx.ConnectConfig(ctx, cfg.ConnConfig)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "BEGIN"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "SELECT 1/0"); err == nil {
		t.Fatal("the statement should fail")
	}
	for range 2 {
		if err := cfg.AfterConnect(ctx, conn); err != nil {
			t.Errorf("a refused setting must not fail the connection: %v", err)
		}
	}
	if n := strings.Count(logs.String(), "did not accept SET jit"); n != 1 {
		t.Errorf("%d warnings, want one:\n%s", n, logs.String())
	}
	_ = conn.Close(ctx)
	if err := cfg.AfterConnect(ctx, conn); err == nil || errors.Is(err, context.Canceled) {
		t.Errorf("a closed connection: %v, want an error", err)
	}
}

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }
