// Package migrate runs database migrations at application startup.
// Migrations are embedded in the binary; no separate migrations directory is required.
package migrate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"sync"

	eemigrations "github.com/PatchMon/PatchMon/server-source-code/ee/migrations"
	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database"
	"github.com/golang-migrate/migrate/v4/source"
	"github.com/golang-migrate/migrate/v4/source/iofs"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

const eeMigrationsTable = "ee_schema_migrations"

type migrationSource struct {
	label string
	fsys  fs.FS
	dir   string
	table string
}

var (
	coreSource = migrationSource{label: "core", fsys: migrationsFS, dir: "migrations"}
	eeSource   = migrationSource{label: "ee", fsys: eemigrations.FS, dir: ".", table: eeMigrationsTable}
)

// Run applies all pending core migrations, then all pending EE migrations,
// using embedded SQL files. EE migrations run whether or not a licence is present.
// Logs to the provided logger and always prints migration status to stdout.
// ErrNoChange is treated as success (already up to date).
func Run(databaseURL string, log *slog.Logger) error {
	if databaseURL == "" {
		return fmt.Errorf("DATABASE_URL is required for migrations")
	}

	databaseURL = EnsureSSLMode(databaseURL)

	_, _ = fmt.Fprintln(os.Stdout, "[migrate] running migrations from embedded binary")
	log.Info("running migrations", "path", "embedded")

	if dropped, err := DropLeftoverClientViews(databaseURL); err != nil {
		log.Warn("migrations: old client views were not removed", "error", err)
	} else if dropped {
		log.Info("migrations: removed client views left by a database crash")
	}

	for _, src := range []migrationSource{coreSource, eeSource} {
		if err := runSource(src, databaseURL, log); err != nil {
			return err
		}
	}
	return nil
}

func (s migrationSource) latest() (int64, error) {
	files, err := fs.ReadDir(s.fsys, s.dir)
	if err != nil {
		return 0, err
	}
	var newest int64
	for _, f := range files {
		if m, err := source.Parse(f.Name()); err == nil {
			newest = max(newest, int64(m.Version))
		}
	}
	return newest, nil
}

// UpToDate reports whether Run would change nothing. It takes no lock and holds one connection for two small reads.
func UpToDate(ctx context.Context, databaseURL string) (bool, error) {
	databaseURL = EnsureSSLMode(databaseURL)
	if _, err := url.Parse(databaseURL); err != nil {
		return false, errors.New("check migrations: invalid database URL")
	}
	conn, err := sql.Open("postgres", databaseURL)
	if err != nil {
		return false, errors.New("check migrations: invalid database URL")
	}
	defer func() { _ = conn.Close() }()
	conn.SetMaxOpenConns(1)
	for _, src := range []migrationSource{coreSource, eeSource} {
		newest, err := src.latest()
		if err != nil {
			return false, err
		}
		table := src.table
		if table == "" {
			table = "schema_migrations"
		}
		var version int64
		var dirty bool
		err = conn.QueryRowContext(ctx, `SELECT version, dirty FROM "`+table+`" LIMIT 1`).Scan(&version, &dirty)
		var state interface{ SQLState() string }
		switch {
		case errors.Is(err, sql.ErrNoRows), errors.As(err, &state) && state.SQLState() == "42P01":
			return false, nil
		case err != nil:
			return false, fmt.Errorf("check migrations: %w", err)
		case dirty || version != newest:
			return false, nil
		}
	}
	return true, nil
}

// Upgrade does what Run does without printing its progress, and returns the core schema version before and after. When
// ctx ends it finishes the migration it is in and returns ctx's error.
func Upgrade(ctx context.Context, databaseURL string, opts UpgradeOptions) (from, to uint, err error) {
	for _, src := range []migrationSource{coreSource, eeSource} {
		before, after, err := applySource(ctx, src, databaseURL, opts)
		if src.table == "" {
			from, to = before, after
		}
		if err != nil {
			return from, to, fmt.Errorf("migration up (%s): %w", src.label, err)
		}
	}
	return from, to, nil
}

// IsDirty reports whether err says that an earlier migration did not complete.
func IsDirty(err error) bool {
	var dirty migrate.ErrDirty
	return errors.As(err, &dirty)
}

func applySource(ctx context.Context, src migrationSource, databaseURL string, opts UpgradeOptions) (before, after uint, err error) {
	m, err := openSource(ctx, src, databaseURL, opts)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _, _ = m.Close() }()
	databaseURL, _ = withMigrationsTable(EnsureSSLMode(databaseURL), src.table)

	before, _, _ = m.Version()
	after, err = stepUp(ctx, src, m, opts)
	if err == nil || (ctx.Err() != nil && errors.Is(err, ctx.Err())) {
		if err == nil {
			forgetDirtyRecovery(databaseURL)
		}
		return before, after, err
	}
	if brief, ok := WithoutStatement(err); ok {
		err = brief
	}
	reportRecovery(m, databaseURL, err, againCommand)
	return before, after, err
}

// reportRecovery prints how to repair the database when the failed migration left it marked as dirty.
func reportRecovery(m *migrate.Migrate, databaseURL string, failure error, again string) {
	var dirty migrate.ErrDirty
	if errors.As(failure, &dirty) {
		reportDirtyRecovery(os.Stderr, databaseURL, dirty.Version, again)
		return
	}
	forgetDirtyRecovery(databaseURL)
	if version, dirty, err := m.Version(); err == nil && dirty {
		reportDirtyRecovery(os.Stderr, databaseURL, int(version), again)
	}
}

// stepUp applies src's migrations one by one until ctx ends or none is left, and returns the version it reached. It does
// not use golang-migrate's GracefulStop, which has a data race.
func stepUp(ctx context.Context, src migrationSource, m *migrate.Migrate, opts UpgradeOptions) (uint, error) {
	newest, err := src.latest()
	if err != nil {
		return 0, err
	}
	for {
		version, dirty, err := m.Version()
		switch {
		case err != nil && !errors.Is(err, migrate.ErrNilVersion):
			return version, err
		case dirty:
			return version, migrate.ErrDirty{Version: int(version)}
		case err == nil && int64(version) == newest:
			return version, nil
		case ctx.Err() != nil:
			return version, ctx.Err()
		}
		opts.doing(fmt.Sprintf("%s migration after %d", src.label, version))
		if err := m.Steps(1); err != nil {
			if failed, dirty, verr := m.Version(); verr == nil && dirty {
				return version, &StepError{Source: src.label, Version: failed, Err: err}
			}
			return version, err
		}
	}
}

func runSource(src migrationSource, databaseURL string, log *slog.Logger) error {
	m, err := openSource(context.Background(), src, databaseURL, UpgradeOptions{Doing: func(what string) {
		_, _ = fmt.Fprintf(os.Stdout, "[migrate] %s: %s\n", src.label, what)
		log.Info("migrations: "+what, "source", src.label)
	}})
	if err != nil {
		return err
	}
	defer func() { _, _ = m.Close() }()

	databaseURL, _ = withMigrationsTable(databaseURL, src.table)

	upErr := m.Up()
	if upErr != nil && upErr != migrate.ErrNoChange {
		if brief, ok := WithoutStatement(upErr); ok {
			log.Debug("migration failed", "source", src.label, "error", upErr.Error())
			upErr = brief
		}
		fmt.Fprintf(os.Stderr, "[migrate] %s failed: %v\n", src.label, upErr)
		reportRecovery(m, databaseURL, upErr, againStart)
		return fmt.Errorf("migration up (%s): %w", src.label, upErr)
	}

	forgetDirtyRecovery(databaseURL)

	if upErr == migrate.ErrNoChange {
		_, _ = fmt.Fprintf(os.Stdout, "[migrate] %s already up to date\n", src.label)
		log.Info("migrations: already up to date", "source", src.label)
		return nil
	}

	version, _, _ := m.Version()
	_, _ = fmt.Fprintf(os.Stdout, "[migrate] %s applied successfully (version %d)\n", src.label, version)
	log.Info("migrations applied successfully", "source", src.label, "version", version)
	return nil
}

type statementError struct {
	msg   string
	cause error
}

func (e *statementError) Error() string { return e.msg }
func (e *statementError) Unwrap() error { return e.cause }

// WithoutStatement drops the failing SQL text from the message; errors.As still reaches the original.
// It reports false, and returns err itself, when err carries no statement.
func WithoutStatement(err error) (error, bool) {
	var dbErr database.Error
	if !errors.As(err, &dbErr) {
		var p *database.Error
		if !errors.As(err, &p) || p == nil {
			return err, false
		}
		dbErr = *p
	}
	if len(dbErr.Query) == 0 {
		return err, false
	}

	msg := dbErr.Err
	switch {
	case msg == "" && dbErr.OrigErr != nil:
		msg = dbErr.OrigErr.Error()
	case msg == "":
		msg = "migration failed"
	case dbErr.OrigErr != nil && !strings.HasPrefix(msg, "migration failed: "):
		msg = msg + ": " + dbErr.OrigErr.Error()
	}
	if dbErr.Line > 0 {
		msg = fmt.Sprintf("%s (line %d)", msg, dbErr.Line)
	}
	var state interface{ SQLState() string }
	if strings.HasPrefix(dbErr.Err, "migration failed: ") && errors.As(dbErr.OrigErr, &state) && state.SQLState() != "" {
		msg = fmt.Sprintf("%s (%s)", msg, state.SQLState())
	}
	return &statementError{msg: msg, cause: err}, true
}

// Open returns a migrate instance for the core migrations, for use by the CLI (up/down/force/version).
// Caller must call m.Close() when done.
func Open(databaseURL string) (*migrate.Migrate, error) {
	return openSource(context.Background(), coreSource, databaseURL, UpgradeOptions{})
}

// OpenEE returns a migrate instance for the EE migrations, tracked in ee_schema_migrations.
// Caller must call m.Close() when done.
func OpenEE(databaseURL string) (*migrate.Migrate, error) {
	return openSource(context.Background(), eeSource, databaseURL, UpgradeOptions{})
}

func openSource(ctx context.Context, src migrationSource, databaseURL string, opts UpgradeOptions) (*migrate.Migrate, error) {
	if databaseURL == "" {
		return nil, fmt.Errorf("DATABASE_URL is required for migrations")
	}

	databaseURL, err := withMigrationsTable(EnsureSSLMode(databaseURL), src.table)
	if err != nil {
		return nil, err
	}

	files, err := iofs.New(src.fsys, src.dir)
	if err != nil {
		return nil, fmt.Errorf("create embedded %s migrate source: %w", src.label, err)
	}
	driver, err := openDriver(ctx, databaseURL, opts)
	if err != nil {
		return nil, fmt.Errorf("create %s migrate instance: %w", src.label, err)
	}

	m, err := migrate.NewWithInstance("iofs", files, "postgres", driver)
	if err != nil {
		_ = driver.Close()
		return nil, fmt.Errorf("create %s migrate instance: %w", src.label, err)
	}
	return m, nil
}

func withMigrationsTable(databaseURL, table string) (string, error) {
	if table == "" {
		return databaseURL, nil
	}
	u, err := url.Parse(databaseURL)
	if err != nil || u.Scheme == "" {
		return "", errors.New("create migrate instance: invalid database URL")
	}
	q := u.Query()
	q.Set("x-migrations-table", table)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func migrationsTableName(databaseURL string) string {
	if u, err := url.Parse(databaseURL); err == nil {
		if t := u.Query().Get("x-migrations-table"); t != "" {
			return t
		}
	}
	return "schema_migrations"
}

// dirtyRecoveryReported tracks the dirty version already reported per database,
// so a server that retries migrations per request does not reprint the block on
// every attempt. Keyed by digest, never the DSN itself.
var (
	dirtyRecoveryMu       sync.Mutex
	dirtyRecoveryReported = map[string]int{}
)

func dirtyRecoveryKey(databaseURL string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(databaseURL)))
}

// reportDirtyRecovery turns golang-migrate's "Dirty database version N. Fix and
// force version." into instructions an operator can act on. The migrate CLI is
// not shipped in the server image, so the recovery is given as SQL. It reports
// whether it wrote anything, which is false when the same database is already
// known to be dirty at the same version.
func reportDirtyRecovery(w io.Writer, databaseURL string, version int, again string) bool {
	key := dirtyRecoveryKey(databaseURL)

	dirtyRecoveryMu.Lock()
	last, seen := dirtyRecoveryReported[key]
	if seen && last == version {
		dirtyRecoveryMu.Unlock()
		return false
	}
	dirtyRecoveryReported[key] = version
	dirtyRecoveryMu.Unlock()

	_, _ = fmt.Fprint(w, dirtyRecoveryMessage(databaseURL, version, again))
	return true
}

// forgetDirtyRecovery drops a database's recorded dirty version once migrations
// get past it, so a later dirty episode reports again.
func forgetDirtyRecovery(databaseURL string) {
	dirtyRecoveryMu.Lock()
	delete(dirtyRecoveryReported, dirtyRecoveryKey(databaseURL))
	dirtyRecoveryMu.Unlock()
}

// What to do once the database is repaired.
const (
	againStart   = "start the server again"
	againCommand = "run the command upgrade-contexts again. A running server\n[migrate] needs no restart: it tries again by itself within 15 minutes"
)

func dirtyRecoveryMessage(databaseURL string, version int, again string) string {
	// Version 1 has no predecessor to roll back to, and forcing version 0 leaves
	// the marker clean but pointing at a migration that does not exist, which is
	// harder to recover from than the dirty state. Clearing the table is what
	// `migrate force -1` does and is the only way back from a dirty first migration.
	table := migrationsTableName(databaseURL)
	recovery := fmt.Sprintf("UPDATE %s SET version = %d, dirty = false;", table, version-1)
	if version <= 1 {
		recovery = fmt.Sprintf("DELETE FROM %s;", table)
	}

	return fmt.Sprintf(`
[migrate] Migration %d did not complete on database %q, so it is marked dirty and
[migrate] no further migrations will run against it until that marker is cleared.
[migrate]
[migrate] The error of the run that first failed on this database is the cause.
[migrate] Fix that first, then confirm migration %d left nothing behind
[migrate] (most migrations are one transaction, so a failed run rolls back, but one
[migrate] that builds an index concurrently, or a server killed in the middle, can
[migrate] leave partial changes). Then run this against that database:
[migrate]
[migrate]   %s
[migrate]
[migrate] and %s.
[migrate] Migration %d then runs once more, and fails again if the cause is still there.
`, version, databaseName(databaseURL), version, recovery, again, version)
}

// databaseName extracts just the database name from a DSN so the operator can
// tell which database is wedged, without putting credentials in the log.
// Anything that is not a URL-form DSN with a path is reported as unknown rather
// than echoed: a keyword/value DSN parses with the whole string as the path,
// which would put the password on stderr.
func databaseName(databaseURL string) string {
	u, err := url.Parse(databaseURL)
	if err != nil || u.Scheme == "" || !strings.HasPrefix(u.Path, "/") {
		return "unknown"
	}
	if name := strings.TrimPrefix(u.Path, "/"); name != "" {
		return name
	}
	return "unknown"
}

// EnsureSSLMode appends sslmode=disable when the URL sets no sslmode, as migrations require.
func EnsureSSLMode(databaseURL string) string {
	if !strings.Contains(databaseURL, "sslmode=") {
		if strings.Contains(databaseURL, "?") {
			databaseURL += "&sslmode=disable"
		} else {
			databaseURL += "?sslmode=disable"
		}
	}
	return databaseURL
}
