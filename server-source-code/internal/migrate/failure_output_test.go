package migrate_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/golang-migrate/migrate/v4/database"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
)

func TestFailedMigrationOutputOmitsSQLBody(t *testing.T) {
	ctx := context.Background()
	dbURL := freshDatabase(t)

	files, err := filepath.Glob("migrations/*_users_case_insensitive_unique.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("migration file: %v %v", files, err)
	}
	v, err := strconv.Atoi(strings.SplitN(filepath.Base(files[0]), "_", 2)[0])
	if err != nil {
		t.Fatal(err)
	}
	src, err := iofs.New(os.DirFS("migrations"), ".")
	if err != nil {
		t.Fatal(err)
	}
	prev, err := src.Prev(uint(v))
	if err != nil {
		t.Fatal(err)
	}
	m, err := migrate.Open(dbURL)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Migrate(prev); err != nil {
		t.Fatal(err)
	}
	_, _ = m.Close()

	conn, err := pgx.Connect(ctx, migrate.EnsureSSLMode(dbURL))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, `INSERT INTO users (id, username, email, role, updated_at) VALUES
		('u1', 'Bob', 'bob1@example.com', 'user', NOW()),
		('u2', 'bob', 'bob2@example.com', 'user', NOW())`); err != nil {
		t.Fatal(err)
	}

	realStderr := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	captured := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		captured <- string(b)
	}()
	var debugLog bytes.Buffer
	runErr := migrate.Run(dbURL, slog.New(slog.NewTextHandler(&debugLog, &slog.HandlerOptions{Level: slog.LevelDebug})))
	os.Stderr = realStderr
	_ = w.Close()
	stderr := <-captured

	if runErr == nil {
		t.Fatal("migration applied over case-variant duplicates")
	}

	const raised = "PatchMon cannot make usernames and emails unique regardless of letter case"
	const pointer = `section "Fix: Duplicate Usernames or Emails Block Startup"`
	const body = "LOCK TABLE public.users"

	for name, out := range map[string]string{"returned error": runErr.Error(), "stderr": stderr} {
		if n := strings.Count(out, raised); n != 1 {
			t.Errorf("%s holds the database message %d times, want 1:\n%s", name, n, out)
		}
		for _, want := range []string{"users.username: bob (2 rows:", pointer, "P0001"} {
			if !strings.Contains(out, want) {
				t.Errorf("%s lacks %q", name, want)
			}
		}
		if strings.Contains(out, body) {
			t.Errorf("%s holds the migration SQL", name)
		}
	}
	if !strings.Contains(stderr, "[migrate] core failed: ") {
		t.Errorf("stderr lacks the [migrate] failure line:\n%s", stderr)
	}
	if !strings.Contains(debugLog.String(), body) {
		t.Error("debug log lacks the failing statement")
	}
	var dbErr database.Error
	if !errors.As(runErr, &dbErr) {
		t.Errorf("returned error no longer unwraps to database.Error: %T", runErr)
	}
}
