package migrate_test

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/jackc/pgx/v5"
)

func TestUpgradeAndUpToDate(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	upToDate := func(want bool) {
		t.Helper()
		if got, err := pmmigrate.UpToDate(ctx, dbURL); err != nil || got != want {
			t.Fatalf("up to date = %v (%v), want %v", got, err, want)
		}
	}
	upToDate(false)

	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := pmmigrate.Upgrade(stopped, dbURL, pmmigrate.UpgradeOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("an upgrade that may not start: %v", err)
	}
	migrateTo(t, pmmigrate.Open, dbURL, 63)
	upToDate(false)
	from, to, err := pmmigrate.Upgrade(ctx, dbURL, pmmigrate.UpgradeOptions{})
	if err != nil || from != 63 || to <= 63 {
		t.Fatalf("upgrade from %d to %d: %v", from, to, err)
	}
	upToDate(true)
	if again, still, err := pmmigrate.Upgrade(ctx, dbURL, pmmigrate.UpgradeOptions{}); err != nil || again != to || still != to {
		t.Fatalf("a second upgrade went from %d to %d: %v", again, still, err)
	}

	if _, err := conn.Exec(ctx, `UPDATE schema_migrations SET dirty = true`); err != nil {
		t.Fatal(err)
	}
	upToDate(false)
	if _, _, err := pmmigrate.Upgrade(ctx, dbURL, pmmigrate.UpgradeOptions{}); !pmmigrate.IsDirty(err) {
		t.Fatalf("a dirty schema: %v", err)
	}
	if _, err := conn.Exec(ctx, `UPDATE schema_migrations SET dirty = false, version = 999999`); err != nil {
		t.Fatal(err)
	}
	upToDate(false)
	if _, _, err := pmmigrate.Upgrade(ctx, dbURL, pmmigrate.UpgradeOptions{}); err == nil || !strings.Contains(err.Error(), "999999") {
		t.Fatalf("a schema newer than this server: %v", err)
	}
}

func TestUpToDateKeepsTheURLOutOfItsErrors(t *testing.T) {
	for _, dbURL := range []string{"postgres://someone:s3cr3t@127.0.0.1:1/none?connect_timeout=1", "postgres://someone:s3cr3t@[broken/none"} {
		if _, err := pmmigrate.UpToDate(context.Background(), dbURL); err == nil || strings.Contains(err.Error(), "s3cr3t") {
			t.Errorf("%v", err)
		}
		if _, _, err := pmmigrate.Upgrade(context.Background(), dbURL, pmmigrate.UpgradeOptions{}); err == nil || strings.Contains(err.Error(), "s3cr3t") {
			t.Errorf("%v", err)
		}
	}
}

func TestTwoServersUpgradeOneDatabaseTogether(t *testing.T) {
	dbURL, conn := scratchDatabase(t)
	migrateTo(t, pmmigrate.Open, dbURL, 63)
	const servers = 3
	errs := make(chan error, servers)
	for range servers {
		go func() {
			_, _, err := pmmigrate.Upgrade(context.Background(), dbURL, pmmigrate.UpgradeOptions{})
			errs <- err
		}()
	}
	for range servers {
		if err := <-errs; err != nil {
			t.Errorf("a server next to others: %v", err)
		}
	}
	if ok, err := pmmigrate.UpToDate(context.Background(), dbURL); err != nil || !ok {
		t.Errorf("up to date: %v (%v)", ok, err)
	}
	var rows int
	if err := conn.QueryRow(context.Background(), `SELECT count(*) FROM schema_migrations`).Scan(&rows); err != nil || rows != 1 {
		t.Errorf("%d version rows (%v), want 1", rows, err)
	}
}

func TestAnotherServersRunningMigrationIsNotDirty(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	migrateTo(t, pmmigrate.Open, dbURL, 63)
	other, err := pmmigrate.Open(dbURL)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `CREATE FUNCTION slow_ddl() RETURNS event_trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_sleep(1.5); END $$;
		CREATE EVENT TRIGGER slow_ddl ON ddl_command_start WHEN TAG IN ('CREATE TABLE') EXECUTE FUNCTION slow_ddl()`); err != nil {
		t.Fatal(err)
	}
	running := make(chan error, 1)
	go func() {
		err := other.Steps(1)
		_, cerr := other.Close()
		running <- errors.Join(err, cerr)
	}()
	var dirty bool
	for deadline := time.Now().Add(5 * time.Second); !dirty && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if err := conn.QueryRow(ctx, `SELECT dirty FROM schema_migrations`).Scan(&dirty); err != nil {
			dirty = false
		}
	}
	if !dirty {
		t.Fatal("the other server's migration never showed as dirty, so this test proves nothing")
	}
	if _, err := conn.Exec(ctx, `DROP EVENT TRIGGER slow_ddl`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := pmmigrate.Upgrade(ctx, dbURL, pmmigrate.UpgradeOptions{}); err != nil {
		t.Errorf("an upgrade while another server runs a migration: %v", err)
	}
	if err := <-running; err != nil {
		t.Errorf("the other server: %v", err)
	}
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestSeveralServersStartOnOneOldDatabase(t *testing.T) {
	for _, from := range []uint{0, 63} {
		dbURL, _ := scratchDatabase(t)
		if from > 0 {
			migrateTo(t, pmmigrate.Open, dbURL, from)
		}
		const servers = 4
		errs := make(chan error, servers)
		for range servers {
			go func() { errs <- pmmigrate.Run(dbURL, quiet()) }()
		}
		for range servers {
			if err := <-errs; err != nil {
				t.Errorf("a server that starts next to others, schema %d: %v", from, err)
			}
		}
		if ok, err := pmmigrate.UpToDate(context.Background(), dbURL); err != nil || !ok {
			t.Errorf("schema %d: up to date %v (%v)", from, ok, err)
		}
	}
}

func TestTwoServersWhileAnIndexBuildWaitsForAnotherSession(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	migrateTo(t, pmmigrate.Open, dbURL, 97)
	if _, err := conn.Exec(ctx, `BEGIN ISOLATION LEVEL REPEATABLE READ; SELECT count(*) FROM hosts`); err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 2)
	for range 2 {
		go func() { _, _, err := pmmigrate.Upgrade(ctx, dbURL, pmmigrate.UpgradeOptions{}); errs <- err }()
	}
	time.Sleep(3 * time.Second)
	if _, err := conn.Exec(ctx, `COMMIT`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	if ok, err := pmmigrate.UpToDate(ctx, dbURL); err != nil || !ok {
		t.Errorf("up to date: %v (%v)", ok, err)
	}
}

func TestTheWaitForAnotherServerEnds(t *testing.T) {
	ctx := context.Background()
	dbURL, _ := scratchDatabase(t)
	other, err := pmmigrate.Open(dbURL)
	if err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	if _, _, err := pmmigrate.Upgrade(ctx, dbURL, pmmigrate.UpgradeOptions{LockWait: 500 * time.Millisecond}); !errors.Is(err, pmmigrate.ErrBusy) || time.Since(began) > 3*time.Second {
		t.Errorf("after %s: %v, want ErrBusy", time.Since(began), err)
	}
	notices := make(chan string, 8)
	short, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if _, _, err := pmmigrate.Upgrade(short, dbURL, pmmigrate.UpgradeOptions{Doing: func(s string) { notices <- s }}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a wait whose context ended: %v", err)
	}
	if len(notices) != 1 || !strings.Contains(<-notices, "waiting for another server") {
		t.Errorf("%d more notices about the wait, want exactly one in all", len(notices))
	}
	if _, err := other.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := pmmigrate.Upgrade(ctx, dbURL, pmmigrate.UpgradeOptions{LockWait: 5 * time.Second}); err != nil {
		t.Errorf("after the other server closed: %v", err)
	}
}

func stderrOf(t *testing.T, fn func()) string {
	t.Helper()
	real := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	out := make(chan string, 1)
	go func() { b, _ := io.ReadAll(io.LimitReader(r, 1<<20)); out <- string(b) }()
	fn()
	os.Stderr = real
	_ = w.Close()
	return <-out
}

func TestAFailedMigrationIsExplainedWithoutCustomerData(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	migrateTo(t, pmmigrate.Open, dbURL, 86)
	if _, err := conn.Exec(ctx, `INSERT INTO users (id, username, email, role, updated_at) VALUES
		('u1', 'Zelda', 'one@customer.test', 'user', NOW()), ('u2', 'zelda', 'two@customer.test', 'user', NOW()),
		('u3', 'three', 'Shared@customer.test', 'user', NOW()), ('u4', 'four', 'shared@customer.test', 'user', NOW()),
		('u5', 'five@customer.test', 'x@customer.test', 'user', NOW()), ('u6', 'six', 'five@customer.test', 'user', NOW())`); err != nil {
		t.Fatal(err)
	}
	var upErr error
	printed := stderrOf(t, func() { _, _, upErr = pmmigrate.Upgrade(ctx, dbURL, pmmigrate.UpgradeOptions{}) })
	if upErr == nil || !strings.Contains(upErr.Error(), "zelda") {
		t.Fatalf("the error for the log: %v", upErr)
	}
	reason := pmmigrate.Reason(upErr)
	if !strings.HasPrefix(reason, "core migration 87 failed: accounts with the same name or email (3 clashes)") {
		t.Errorf("reason %q", reason)
	}
	for _, private := range []string{"zelda", "Zelda", "customer.test", "three", "u1"} {
		if strings.Contains(reason+printed, private) {
			t.Errorf("%q is in the output:\n%s\n%s", private, reason, printed)
		}
	}
	if !strings.Contains(printed, "run the command upgrade-contexts again") || strings.Contains(printed, "restart the server") {
		t.Errorf("the advice after the repair:\n%s", printed)
	}
	if n := strings.Count(printed, "UPDATE schema_migrations SET version = 86, dirty = false;"); n != 1 {
		t.Errorf("the repair is printed %d times at the first failure, want once:\n%s", n, printed)
	}
	again := stderrOf(t, func() { _, _, upErr = pmmigrate.Upgrade(ctx, dbURL, pmmigrate.UpgradeOptions{}) })
	if !pmmigrate.IsDirty(upErr) || again != "" {
		t.Errorf("second try: %v, printed %q", upErr, again)
	}
}

func TestReason(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	migrateTo(t, pmmigrate.Open, dbURL, 63)
	if _, err := conn.Exec(ctx, `DROP TABLE hosts CASCADE`); err != nil {
		t.Fatal(err)
	}
	var err error
	_ = stderrOf(t, func() { _, _, err = pmmigrate.Upgrade(ctx, dbURL, pmmigrate.UpgradeOptions{}) })
	if got := pmmigrate.Reason(err); !regexp.MustCompile(`^core migration \d+ failed: relation "hosts" does not exist \(42P01\)$`).MatchString(got) {
		t.Errorf("a missing table: %q", got)
	}
	u, perr := url.Parse(dbURL)
	if perr != nil {
		t.Fatal(perr)
	}
	u.Path = "/patchmon_test_not_there"
	_, err = pmmigrate.UpToDate(ctx, u.String())
	if got := pmmigrate.Reason(err); got != `the database refused: database "patchmon_test_not_there" does not exist (3D000)` {
		t.Errorf("a missing database: %q", got)
	}
	if got := pmmigrate.Reason(errors.New("not started")); got != "not started" {
		t.Errorf("another error: %q", got)
	}
}

func TestReasonNamesNoServerAndNoDatabaseUser(t *testing.T) {
	base, err := url.Parse(os.Getenv(pgtest.EnvURL))
	if err != nil || base.Host == "" {
		t.Skipf("%s not set", pgtest.EnvURL)
	}
	change := func(f func(*url.URL)) string { u := *base; f(&u); return u.String() }
	for name, tc := range map[string]struct{ url, want string }{
		"nothing listens": {change(func(u *url.URL) { u.Host = "127.0.0.1:1" }), "the database server cannot be reached: connect: connection refused"},
		"unknown name":    {change(func(u *url.URL) { u.Host = "db-internal.invalid:5432" }), "the database server was not found by its name"},
		"unknown user":    {change(func(u *url.URL) { u.User = url.UserPassword("cust_role", "s3cr3t") }), "the database refused: password authentication failed for user (name left out) (28P01)"},
		"unusable URL":    {"postgres://cust_role:s3cr3t@[broken/x", "check migrations: invalid database URL"},
	} {
		_, err := pmmigrate.UpToDate(context.Background(), tc.url)
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		if got := pmmigrate.Reason(err); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
		_, err = pgx.Connect(context.Background(), tc.url)
		if err == nil {
			t.Errorf("%s: no error from pgx", name)
			continue
		}
		got := pmmigrate.Reason(err)
		for _, private := range []string{"cust_role", "s3cr3t", "db-internal", "127.0.0.1"} {
			if strings.Contains(got, private) {
				t.Errorf("%s: the registry's driver shows %q: %q", name, private, got)
			}
		}
	}
}

// keepingPooler passes one connection to Postgres and, like a pooler, keeps its own side open when the client leaves.
func keepingPooler(t *testing.T, target string) (addr string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			client, err := ln.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial("tcp", target)
			if err != nil {
				_ = client.Close()
				return
			}
			t.Cleanup(func() { _ = server.Close() })
			go func() { _, _ = io.Copy(client, server) }()
			go func() {
				head := make([]byte, 5)
				if _, err := io.ReadFull(client, head[:4]); err != nil {
					return
				}
				_, _ = server.Write(head[:4])
				_, _ = io.CopyN(server, client, int64(binary.BigEndian.Uint32(head[:4]))-4)
				for {
					if _, err := io.ReadFull(client, head); err != nil || head[0] == 'X' {
						return
					}
					_, _ = server.Write(head)
					if _, err := io.CopyN(server, client, int64(binary.BigEndian.Uint32(head[1:]))-4); err != nil {
						return
					}
				}
			}()
		}
	}()
	return ln.Addr().String()
}

func TestTheLockIsGivenBackBehindAPooler(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	u, err := url.Parse(dbURL)
	if err != nil {
		t.Fatal(err)
	}
	target := u.Host
	u.Host = keepingPooler(t, target)
	if err := pmmigrate.Run(u.String(), quiet()); err != nil {
		t.Fatal(err)
	}
	var sessions, locks int
	if err := conn.QueryRow(ctx, `SELECT count(*) - 1 FROM pg_stat_activity WHERE datname = current_database()`).Scan(&sessions); err != nil || sessions < 1 {
		t.Fatalf("the pooler kept %d sessions open (%v), so this test proves nothing", sessions, err)
	}
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM pg_locks l JOIN pg_database d ON d.oid = l.database WHERE l.locktype = 'advisory' AND d.datname = current_database()`).Scan(&locks); err != nil || locks != 0 {
		t.Errorf("%d migration locks are left behind the pooler (%v), want none", locks, err)
	}
	if _, _, err := pmmigrate.Upgrade(ctx, dbURL, pmmigrate.UpgradeOptions{LockWait: time.Second}); err != nil {
		t.Errorf("the next server: %v", err)
	}
}
