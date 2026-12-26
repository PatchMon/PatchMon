package context

import (
	stdctx "context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	gomigrate "github.com/golang-migrate/migrate/v4"
	"github.com/jackc/pgx/v5"
)

const publicSchema = 63 // the newest core migration in 2.1.8

type upgradeFleet struct {
	t      *testing.T
	prefix string
	admin  *pgx.Conn
	reg    *Registry
	hosts  []string
}

// newUpgradeFleet creates n contexts whose databases are at the schema of 2.1.8.
func newUpgradeFleet(t *testing.T, n int) *upgradeFleet {
	t.Helper()
	base := os.Getenv(pgtest.EnvURL)
	if base == "" {
		if os.Getenv("CI") != "" {
			t.Fatalf("%s must be set when CI is set", pgtest.EnvURL)
		}
		t.Skipf("%s not set", pgtest.EnvURL)
	}
	ctx := stdctx.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close(ctx) })
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	f := &upgradeFleet{t: t, prefix: "patchmon_test_up_" + hex.EncodeToString(b[:]) + "_", admin: admin, reg: &Registry{byHost: map[string]*Entry{}}}
	create := func(name, from string) string {
		t.Helper()
		sql := "CREATE DATABASE " + pgx.Identifier{name}.Sanitize()
		if from != "" {
			sql += " TEMPLATE " + pgx.Identifier{from}.Sanitize()
		}
		if _, err := admin.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
		})
		u, _ := url.Parse(base)
		u.Path = "/" + name
		return u.String()
	}
	template := f.prefix + "template"
	m, err := migrate.Open(create(template, ""))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Migrate(publicSchema); err != nil && !errors.Is(err, gomigrate.ErrNoChange) {
		t.Fatal(err)
	}
	if _, err := m.Close(); err != nil {
		t.Fatal(err)
	}
	for i := range n {
		host := fmt.Sprintf("ctx-%02d.example.com", i)
		f.hosts = append(f.hosts, host)
		f.reg.byHost[host] = &Entry{ID: host, Host: host, DatabaseURL: create(fmt.Sprintf("%s%02d", f.prefix, i), template)}
	}
	return f
}

func (f *upgradeFleet) cache(limit int) *PoolCache {
	c := NewPoolCache(f.reg, &config.Config{DBConnectTimeout: 5, HostPoolMaxConns: 2, HostPoolMinConns: 1, ContextMigrationLimit: limit}, 0,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	f.t.Cleanup(func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		for _, e := range c.entries {
			e.db.Close()
		}
	})
	return c
}

// watchMigrations samples how many of the fleet's databases hold the migration lock and returns the highest count.
func (f *upgradeFleet) watchMigrations() (peak func() int) {
	f.t.Helper()
	conn, err := pgx.ConnectConfig(stdctx.Background(), f.admin.Config())
	if err != nil {
		f.t.Fatal(err)
	}
	stop, done := make(chan struct{}), make(chan int, 1)
	go func() {
		highest := 0
		for {
			select {
			case <-stop:
				done <- highest
				return
			case <-time.After(3 * time.Millisecond):
			}
			var n int
			if conn.QueryRow(stdctx.Background(), `SELECT count(DISTINCT l.database) FROM pg_locks l JOIN pg_database d ON d.oid = l.database
				WHERE l.locktype = 'advisory' AND l.granted AND d.datname LIKE $1`, f.prefix+"%").Scan(&n) == nil {
				highest = max(highest, n)
			}
		}
	}()
	return func() int {
		close(stop)
		n := <-done
		_ = conn.Close(stdctx.Background())
		return n
	}
}

func (f *upgradeFleet) upToDate(host string) bool {
	f.t.Helper()
	ok, err := migrate.UpToDate(stdctx.Background(), f.reg.byHost[host].DatabaseURL)
	if err != nil {
		f.t.Fatal(err)
	}
	return ok
}

func TestContextsUpgradeAFewAtATime(t *testing.T) {
	f := newUpgradeFleet(t, 30)
	c := f.cache(2)
	peak := f.watchMigrations()
	var wg sync.WaitGroup
	for _, host := range f.hosts {
		for range 3 {
			wg.Go(func() {
				if d, err := c.GetOrCreate(stdctx.Background(), host); err != nil || d == nil {
					t.Errorf("%s: %v", host, err)
				}
			})
		}
	}
	wg.Wait()
	if n := peak(); n < 1 || n > 2 {
		t.Errorf("%d contexts migrated at the same time, want at most 2", n)
	}
	for _, host := range f.hosts {
		if !f.upToDate(host) {
			t.Errorf("%s is not at the newest schema", host)
		}
	}
}

func TestAnUpToDateContextNeedsNoPlace(t *testing.T) {
	f := newUpgradeFleet(t, 2)
	if err := migrate.Run(f.reg.byHost[f.hosts[0]].DatabaseURL, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	c := f.cache(1)
	c.upgrades <- struct{}{}

	ctx, cancel := stdctx.WithTimeout(stdctx.Background(), 5*time.Second)
	defer cancel()
	if d, err := c.GetOrCreate(ctx, f.hosts[0]); err != nil || d == nil {
		t.Fatalf("an up to date context while every place is taken: %v", err)
	}
	if err := c.recheck(ctx, f.reg.byHost[f.hosts[0]]); err != nil {
		t.Fatalf("re-check of an up to date context: %v", err)
	}

	short, stop := stdctx.WithTimeout(stdctx.Background(), 500*time.Millisecond)
	defer stop()
	if _, err := c.GetOrCreate(short, f.hosts[1]); !errors.Is(err, stdctx.DeadlineExceeded) {
		t.Fatalf("a context that waits for a place: %v, want its caller's deadline", err)
	}
	var open int
	if err := f.admin.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname = $1`, f.prefix+"01").Scan(&open); err != nil || open != 0 {
		t.Errorf("a waiting context holds %d connections (%v), want none", open, err)
	}

	<-c.upgrades
	if d, err := c.GetOrCreate(ctx, f.hosts[1]); err != nil || d == nil || !f.upToDate(f.hosts[1]) {
		t.Fatalf("the waiting context after a place is free: %v", err)
	}
}
