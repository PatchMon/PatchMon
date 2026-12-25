package msp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// clientDBRole is a variable only so tests can use a name of their own: roles are shared by every database on the server.
var clientDBRole = "patchmon_client"

const (
	stateReady       = "ready"
	stateNotSetUp    = "not_set_up"
	stateNeedsAdmin  = "needs_admin"
	stateUnsupported = "unsupported"
)

// LoginState says whether client users can sign in on this server, and what is missing when they cannot.
type LoginState struct {
	State, Message, SQL string
}

type roleFacts struct {
	backendPID                   uint32
	user, dbName                 string
	exists, privileged, member   bool
	usable, grantable, canCreate bool
	tempAllowed                  bool
	reachable                    *string
}

const roleFactsSQL = `
SELECT pg_backend_pid(), session_user::text, current_database()::text,
       r.oid IS NOT NULL,
       COALESCE(r.rolsuper OR r.rolbypassrls OR r.rolcreaterole OR r.rolcreatedb OR r.rolreplication, FALSE),
       EXISTS (SELECT 1 FROM pg_auth_members am WHERE am.member = r.oid),
       COALESCE(CASE WHEN current_setting('server_version_num')::int >= 160000
                     THEN pg_has_role(session_user, r.oid, 'SET') ELSE pg_has_role(session_user, r.oid, 'MEMBER') END, FALSE),
       me.rolsuper OR (me.rolcreaterole AND (r.oid IS NULL OR current_setting('server_version_num')::int < 160000
                     OR pg_has_role(session_user, r.oid, 'MEMBER WITH ADMIN OPTION'))),
       me.rolsuper OR me.rolcreaterole,
       has_database_privilege(session_user, current_database(), 'TEMPORARY'),
       (SELECT min(c.oid::regclass::text) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
        WHERE n.nspname = 'public' AND c.relkind IN ('r', 'p', 'v', 'm', 'f', 'S')
          AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype = 'e')
          AND CASE WHEN c.relkind = 'S' THEN has_sequence_privilege(r.oid, c.oid, 'USAGE, SELECT, UPDATE')
                   ELSE has_any_column_privilege(r.oid, c.oid, 'SELECT, INSERT, UPDATE, REFERENCES')
                     OR has_table_privilege(r.oid, c.oid, 'DELETE, TRUNCATE, TRIGGER') END)
FROM pg_roles me LEFT JOIN pg_roles r ON r.rolname = $1
WHERE me.rolname = session_user`

func readRoleFacts(ctx context.Context, conn *pgx.Conn) (roleFacts, error) {
	var f roleFacts
	err := conn.QueryRow(ctx, roleFactsSQL, clientDBRole).Scan(&f.backendPID, &f.user, &f.dbName, &f.exists, &f.privileged, &f.member,
		&f.usable, &f.grantable, &f.canCreate, &f.tempAllowed, &f.reachable)
	if err != nil {
		return f, fmt.Errorf("inspect the client database role: %w", err)
	}
	return f, nil
}

func inspectRole(ctx context.Context, conn *pgx.Conn) (LoginState, error) {
	f, err := readRoleFacts(ctx, conn)
	if err != nil {
		return LoginState{}, err
	}
	return f.state(conn.PgConn().PID()), nil
}

func (f roleFacts) state(handshakePID uint32) LoginState {
	switch {
	case f.backendPID != handshakePID:
		return LoginState{State: stateUnsupported, Message: "Client logins need a direct connection to PostgreSQL. This server connects through a connection pooler such as PgBouncer."}
	case f.privileged || f.member:
		return LoginState{State: stateUnsupported, Message: "The database role " + clientDBRole + " has more rights than client logins allow. Remove its extra attributes and memberships."}
	case f.reachable != nil:
		return LoginState{State: stateUnsupported, Message: "The database role " + clientDBRole + " can reach " + *f.reachable + ". Remove that permission, including any granted to PUBLIC."}
	case f.usable && f.tempAllowed:
		return LoginState{State: stateReady}
	case f.tempAllowed && (f.exists && f.grantable || !f.exists && f.canCreate):
		return LoginState{State: stateNotSetUp, Message: "The database is set up for client logins when you add the first client user."}
	}
	return f.needsAdmin()
}

func (f roleFacts) needsAdmin() LoginState {
	user := pgx.Identifier{f.user}.Sanitize()
	var sql []string
	if !f.exists {
		sql = append(sql, "CREATE ROLE "+clientDBRole+" NOLOGIN NOINHERIT;")
	}
	if !f.usable {
		sql = append(sql, "GRANT "+clientDBRole+" TO "+user+";")
	}
	if !f.tempAllowed {
		sql = append(sql, "GRANT TEMPORARY ON DATABASE "+pgx.Identifier{f.dbName}.Sanitize()+" TO "+user+";")
	}
	return LoginState{State: stateNeedsAdmin, SQL: strings.Join(sql, "\n"),
		Message: "PatchMon's database user may not set this up. Ask your database administrator to run this once."}
}

// loginState changes nothing.
func loginState(ctx context.Context, d *database.DB) (LoginState, error) {
	if hostctx.MultiContextEnabled() {
		return LoginState{State: stateUnsupported, Message: "Client logins are not available on this server."}, nil
	}
	tx, err := d.Begin(ctx)
	if err != nil {
		return LoginState{}, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	return inspectRole(ctx, tx.Conn())
}

const ensureRoleAttempts = 8

// ensureRole creates and grants the role when it can. Roles belong to the whole PostgreSQL server, so another database may
// be doing the same: a lost race is retried against what the winner left.
func ensureRole(ctx context.Context, d *database.DB) (LoginState, error) {
	var last error
	for range ensureRoleAttempts {
		st, err := loginState(ctx, d)
		if err != nil || st.State != stateNotSetUp {
			return st, err
		}
		if last = createRole(ctx, d); last == nil {
			continue
		}
		var pgErr *pgconn.PgError
		if !errors.As(last, &pgErr) {
			return LoginState{}, last
		}
		if pgErr.Code == "42501" {
			return deniedState(ctx, d)
		}
		if !slices.Contains([]string{"42710", "23505", "XX000", "40P01"}, pgErr.Code) {
			return LoginState{}, last
		}
		select {
		case <-ctx.Done():
			return LoginState{}, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
	return LoginState{}, fmt.Errorf("client database role still not ready: %w", last)
}

func createRole(ctx context.Context, d *database.DB) error {
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)`, clientDBRole).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		if _, err := tx.Exec(ctx, "CREATE ROLE "+clientDBRole+" NOLOGIN NOINHERIT"); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, "GRANT "+clientDBRole+" TO SESSION_USER"); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// deniedState is for a server that refused although the catalogue says the user may, as some managed services do.
func deniedState(ctx context.Context, d *database.DB) (LoginState, error) {
	tx, err := d.Begin(ctx)
	if err != nil {
		return LoginState{}, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	f, err := readRoleFacts(ctx, tx.Conn())
	if err != nil {
		return LoginState{}, err
	}
	return f.needsAdmin(), nil
}
