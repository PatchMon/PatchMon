package migrate_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func freshDatabase(t *testing.T) string {
	t.Helper()
	shared := pgtest.URL(t)
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	name := "patchmon_test_ci_" + hex.EncodeToString(b[:])
	admin := func(sql string) {
		t.Helper()
		ctx := context.Background()
		conn, err := pgx.Connect(ctx, shared)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close(ctx) }()
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	admin("CREATE DATABASE " + pgx.Identifier{name}.Sanitize())
	t.Cleanup(func() { admin("DROP DATABASE IF EXISTS " + pgx.Identifier{name}.Sanitize() + " WITH (FORCE)") })
	u, _ := url.Parse(shared)
	u.Path = "/" + name
	return u.String()
}

// The migration lists each group's values in the database's collation order, which differs between C and en_US.
func listedValues(msg, prefix string) ([]string, bool) {
	_, rest, ok := strings.Cut(msg, prefix)
	if !ok {
		return nil, false
	}
	list, _, ok := strings.Cut(rest, ")")
	if !ok {
		return nil, false
	}
	values := strings.Split(list, ", ")
	slices.Sort(values)
	return values, true
}

func TestListedValuesIgnoresCollationOrder(t *testing.T) {
	want := []string{"'BOB'", "'Bob'", "'bob'"}
	for _, msg := range []string{
		"users.username: bob (3 rows: 'BOB', 'Bob', 'bob'). users.email: x (2 rows: 'X', 'x')",
		"users.username: bob (3 rows: 'bob', 'Bob', 'BOB'). users.email: x (2 rows: 'x', 'X')",
	} {
		got, ok := listedValues(msg, "users.username: bob (3 rows: ")
		if !ok || !slices.Equal(got, want) {
			t.Errorf("listedValues(%q) = %v, %v, want %v", msg, got, ok, want)
		}
	}
	if got, ok := listedValues("users.username: bob (2 rows: 'Bob', 'bob')", "users.username: bob (3 rows: "); ok {
		t.Errorf("a different row count matched: %v", got)
	}
	if got, _ := listedValues("users.username: bob (3 rows: 'Bob', 'bob', 'bobby')", "users.username: bob (3 rows: "); slices.Equal(got, want) {
		t.Error("a different set of values compared equal")
	}
}

func TestUsersCaseInsensitiveUniquePreflight(t *testing.T) {
	ctx := context.Background()
	dbURL := freshDatabase(t)
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := migrate.Run(dbURL, quiet); err != nil {
		t.Fatal(err)
	}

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
	exec := func(sql string) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	indexes := func() int {
		t.Helper()
		var n int
		if err := conn.QueryRow(ctx, `SELECT COUNT(*) FROM pg_indexes WHERE indexname IN ('users_username_lower_key', 'users_email_lower_key')`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := indexes(); n != 0 {
		t.Fatalf("indexes before up = %d, want 0", n)
	}
	var legacy int
	if err := conn.QueryRow(ctx, `SELECT COUNT(*) FROM pg_indexes WHERE indexname IN ('idx_users_username_lower', 'idx_users_email_lower')`).Scan(&legacy); err != nil || legacy != 2 {
		t.Fatalf("down removed the non-unique lower() indexes from 000001: count=%d err=%v", legacy, err)
	}

	exec(`INSERT INTO users (id, username, email, role, updated_at) VALUES
		('u1', 'Bob', 'bob1@example.com', 'user', NOW()),
		('u2', 'bob', 'bob2@example.com', 'user', NOW()),
		('u3', 'BOB', 'bob3@example.com', 'user', NOW()),
		('u4', 'carol', 'Carol@Example.com', 'user', NOW()),
		('u5', 'carol2', 'carol@example.com', 'user', NOW()),
		('u6', 'dave', 'dave@example.com', 'user', NOW()),
		('u7', 'erin@example.com', 'erin-own@example.com', 'user', NOW()),
		('u8', 'erin', 'Erin@Example.com', 'user', NOW()),
		('u9', 'Self@Example.com', 'self@example.com', 'user', NOW())`)

	err = migrate.Run(dbURL, quiet)
	if err == nil {
		t.Fatal("migration applied over case-variant duplicates")
	}
	t.Logf("refusal: %v", err)
	for _, group := range []struct {
		prefix string
		values []string
	}{
		{"users.username: bob (3 rows: ", []string{"'BOB'", "'Bob'", "'bob'"}},
		{"users.email: carol@example.com (2 rows: ", []string{"'Carol@Example.com'", "'carol@example.com'"}},
	} {
		got, ok := listedValues(err.Error(), group.prefix)
		if !ok {
			t.Errorf("error lacks %q", group.prefix)
			continue
		}
		if !slices.Equal(got, group.values) {
			t.Errorf("%q lists %v, want %v in any order", group.prefix, got, group.values)
		}
	}
	for _, want := range []string{
		"username matching another account's email: erin@example.com (username 'erin@example.com' of user u7, email 'Erin@Example.com' of user u8)",
		`"Fix: Duplicate Usernames or Emails Block Startup"`,
		"No changes were made",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q", want)
		}
	}
	for _, clean := range []string{"dave", "self@example.com"} {
		if strings.Contains(strings.ToLower(err.Error()), clean) {
			t.Errorf("error names %q, which has no collision", clean)
		}
	}
	var leftovers int
	if err := conn.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM pg_tables WHERE tablename = 'user_identifiers') + (SELECT COUNT(*) FROM pg_trigger WHERE tgname = 'users_sync_identifiers')`).Scan(&leftovers); err != nil || leftovers != 0 {
		t.Fatalf("refusal left user_identifiers or its trigger behind: %d %v", leftovers, err)
	}
	if n := indexes(); n != 0 {
		t.Fatalf("indexes after refusal = %d, want 0", n)
	}
	var version int
	var dirty bool
	if err := conn.QueryRow(ctx, `SELECT version, dirty FROM schema_migrations`).Scan(&version, &dirty); err != nil {
		t.Fatal(err)
	}
	if version != v || !dirty {
		t.Fatalf("schema_migrations = %d dirty=%v, want %d dirty", version, dirty, v)
	}

	exec(`UPDATE users SET username = 'bob_' || id WHERE id IN ('u2', 'u3')`)
	exec(`UPDATE users SET email = 'carol2@example.com' WHERE id = 'u5'`)
	exec(`UPDATE users SET email = 'erin2@example.com' WHERE id = 'u8'`)
	exec(`UPDATE schema_migrations SET version = ` + strconv.Itoa(int(prev)) + `, dirty = false`)
	if err := migrate.Run(dbURL, quiet); err != nil {
		t.Fatalf("after fix-up: %v", err)
	}
	if n := indexes(); n != 2 {
		t.Fatalf("indexes after fix-up = %d, want 2", n)
	}
	var idents, users, selfRows int
	if err := conn.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM user_identifiers), (SELECT COUNT(*) FROM users), (SELECT COUNT(*) FROM user_identifiers WHERE user_id = 'u9')`).Scan(&idents, &users, &selfRows); err != nil {
		t.Fatal(err)
	}
	if idents != 2*users-1 || selfRows != 1 {
		t.Fatalf("backfill: %d identifiers for %d users (u9 has %d), want %d and 1", idents, users, selfRows, 2*users-1)
	}
}
