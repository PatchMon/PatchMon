package workspace

import (
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"

	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
)

// databaseName is the only form a name may have that is put into a statement. The client's name is never used.
var databaseName = regexp.MustCompile(`^patchmon_ws_[0-9a-f]{16}$`)

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func newDatabaseName() string { return "patchmon_ws_" + randomHex(8) }

// cluster is the database server main lives on, reached with main's own user.
type cluster struct{ db *database.DB }

type clusterFacts struct {
	mayCreate, pooled bool
	connections       int
}

func (c cluster) facts(ctx context.Context) (f clusterFacts, err error) {
	tx, err := c.db.Begin(ctx)
	if err != nil {
		return f, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var pid uint32
	err = tx.QueryRow(ctx, `SELECT pg_backend_pid(), rolsuper OR (rolcreatedb AND rolcreaterole),
		(SELECT COALESCE(sum(CASE WHEN name = 'max_connections' THEN setting::int ELSE -setting::int END), 0)::int
		 FROM pg_settings WHERE name IN ('max_connections', 'superuser_reserved_connections', 'reserved_connections'))
		FROM pg_roles WHERE rolname = current_user`).Scan(&pid, &f.mayCreate, &f.connections)
	f.pooled = err == nil && pid != tx.Conn().PgConn().PID()
	return f, err
}

func (c cluster) exec(ctx context.Context, format, name string, args ...any) error {
	if !databaseName.MatchString(name) {
		return fmt.Errorf("refused database name %q", name)
	}
	_, err := c.db.Exec(ctx, fmt.Sprintf(format, append([]any{pgx.Identifier{name}.Sanitize()}, args...)...))
	return err
}

func (c cluster) has(ctx context.Context, sql, name string) (ok bool, err error) {
	err = c.db.RawQueryRow(ctx, sql, name).Scan(&ok)
	return ok, err
}

// createRole can run again: the name was recorded before the first try, so a role of that name is this workspace's.
func (c cluster) createRole(ctx context.Context, name, password string) error {
	verifier, err := scramVerifier(password)
	if err != nil {
		return err
	}
	exists, err := c.has(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)`, name)
	if err != nil {
		return err
	}
	statement := "CREATE ROLE %s LOGIN PASSWORD '%s'"
	if exists {
		statement = "ALTER ROLE %s LOGIN PASSWORD '%s'"
	}
	if err := c.exec(ctx, statement, name, verifier); err != nil {
		return err
	}
	plain, err := c.has(ctx, `SELECT NOT (rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls) FROM pg_roles WHERE rolname = $1`, name)
	if err != nil {
		return err
	}
	if !plain {
		return errors.New("the role has rights that a workspace must not have")
	}
	super, err := c.has(ctx, `SELECT rolsuper FROM pg_roles WHERE rolname = current_user AND $1 <> ''`, name)
	if err != nil || super {
		return err
	}
	return c.exec(ctx, "GRANT %s TO CURRENT_USER", name)
}

// createDatabase opens the new database only after everybody else lost the right to connect to it. It can run again.
func (c cluster) createDatabase(ctx context.Context, name string) error {
	exists, err := c.has(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, name)
	if err != nil {
		return err
	}
	if !exists {
		if err := c.exec(ctx, "CREATE DATABASE %[1]s OWNER %[1]s TEMPLATE template0 ALLOW_CONNECTIONS false", name); err != nil {
			return err
		}
	}
	if err := c.exec(ctx, "REVOKE ALL ON DATABASE %s FROM PUBLIC", name); err != nil {
		return err
	}
	closed, err := c.has(ctx, `SELECT datdba = (SELECT oid FROM pg_roles WHERE rolname = $1)
		AND NOT EXISTS (SELECT 1 FROM aclexplode(COALESCE(datacl, acldefault('d', datdba))) WHERE grantee <> datdba)
		FROM pg_database WHERE datname = $1`, name)
	if err != nil {
		return err
	}
	if !closed {
		return errors.New("others can still connect to the new database")
	}
	return c.exec(ctx, "ALTER DATABASE %s ALLOW_CONNECTIONS true", name)
}

// drop can run again. The caller has the staff member's confirmation.
func (c cluster) drop(ctx context.Context, name string) error {
	exists, err := c.has(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, name)
	if err != nil {
		return err
	}
	if exists {
		if err := c.exec(ctx, "DROP DATABASE %s WITH (FORCE)", name); err != nil {
			return err
		}
	}
	return c.exec(ctx, "DROP ROLE IF EXISTS %s", name)
}

type usage struct {
	connections int
	size        *int64
}

func (c cluster) usage(ctx context.Context) (map[string]usage, error) {
	rows, err := c.db.Raw(ctx, `SELECT d.datname::text, (SELECT count(*) FROM pg_stat_activity a WHERE a.datid = d.oid)::int,
		CASE WHEN has_database_privilege(d.oid, 'CONNECT') THEN pg_database_size(d.oid) END
		FROM pg_database d WHERE d.datname LIKE 'patchmon\_ws\_%'`)
	if err != nil {
		return nil, err
	}
	out := map[string]usage{}
	var name string
	var u usage
	_, err = pgx.ForEachRow(rows, []any{&name, &u.connections, &u.size}, func() error {
		out[name] = u
		return nil
	})
	return out, err
}

const scramIterations = 4096

// scramVerifier is what PostgreSQL stores for a password, so that the password itself never reaches the server's log.
func scramVerifier(password string) (string, error) {
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	return scramVerifierWith(password, salt)
}

func scramVerifierWith(password string, salt []byte) (string, error) {
	salted, err := pbkdf2.Key(sha256.New, password, salt, scramIterations, sha256.Size)
	if err != nil {
		return "", err
	}
	sum := func(key []byte, msg string) []byte {
		h := hmac.New(sha256.New, key)
		h.Write([]byte(msg))
		return h.Sum(nil)
	}
	stored := sha256.Sum256(sum(salted, "Client Key"))
	b64 := base64.StdEncoding.EncodeToString
	return fmt.Sprintf("SCRAM-SHA-256$%d:%s$%s:%s", scramIterations, b64(salt), b64(stored[:]), b64(sum(salted, "Server Key"))), nil
}
