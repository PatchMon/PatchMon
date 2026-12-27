package msp_test

import (
	"context"
	"io"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func shortID() string { return strings.ReplaceAll(uuid.NewString(), "-", "")[:12] }

// useOwnRole gives the test a database role name nobody else on the server uses.
func useOwnRole(t *testing.T) string {
	t.Helper()
	name := "patchmon_client_" + shortID()
	msp.UseRole(t, name)
	if os.Getenv(pgtest.EnvURL) != "" {
		t.Cleanup(func() { admin(t, `DROP ROLE IF EXISTS `+name) })
	}
	return name
}

func admin(t *testing.T, sql string) {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), os.Getenv(pgtest.EnvURL))
	if err != nil {
		t.Fatal("cannot connect as the test administrator")
	}
	defer func() { _ = conn.Close(context.Background()) }()
	if _, err := conn.Exec(context.Background(), sql); err != nil {
		t.Errorf("as administrator: %v in %s", err, sql)
	}
}

// installAs runs the migrations in a database owned by a new user with the given attributes.
func installAs(t *testing.T, attributes string) (d *database.DB, user string) {
	t.Helper()
	pgtest.URL(t)
	user = "msp_test_" + shortID()
	name := "msp_test_" + shortID()
	admin(t, `CREATE ROLE `+user+` LOGIN PASSWORD 'throwaway' `+attributes)
	t.Cleanup(func() { admin(t, `DROP ROLE IF EXISTS `+user) })
	admin(t, `CREATE DATABASE `+name+` OWNER `+user)
	t.Cleanup(func() { admin(t, `DROP DATABASE IF EXISTS `+name+` WITH (FORCE)`) })
	u, err := url.Parse(os.Getenv(pgtest.EnvURL))
	if err != nil {
		t.Fatal("bad test URL")
	}
	u.User, u.Path = url.UserPassword(user, "throwaway"), "/"+name
	if err := migrate.Run(u.String(), slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	d, err = database.NewFromURL(t.Context(), u.String(), 4, 0, &config.Config{DBConnectTimeout: 5})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d, user
}

func wantState(t *testing.T, d *database.DB, f func(context.Context, *database.DB) (msp.LoginState, error), state string) msp.LoginState {
	t.Helper()
	st, err := f(t.Context(), d)
	if err != nil || st.State != state || (state == "needs_admin") != (st.SQL != "") {
		t.Fatalf("state %+v (%v), want %s", st, err, state)
	}
	return st
}

func clientPoolOpens(t *testing.T, d *database.DB) {
	t.Helper()
	hook := msp.NewScopeHook(nil)
	defer msp.ResetPools(hook)
	ctx := clientscope.With(t.Context(), clientscope.Scope{ClientID: "a", Role: "readonly", UserID: "u"})
	c, err := hook.ClientDB(ctx, d)
	if err != nil {
		t.Fatalf("client pool: %v", err)
	}
	var user string
	var n int
	if err := c.RawQueryRow(ctx, `SELECT current_user::text, (SELECT count(*) FROM hosts)`).Scan(&user, &n); err != nil || !strings.HasPrefix(user, "patchmon_client_") {
		t.Errorf("client connection runs as %q (%v)", user, err)
	}
}

func TestRoleSetupAsASuperuser(t *testing.T) {
	useOwnRole(t)
	d := pgtest.OpenEmpty(t)
	wantState(t, d, msp.GetLoginState, "not_set_up")
	wantState(t, d, msp.GetLoginState, "not_set_up")
	wantState(t, d, msp.EnsureRole, "ready")
	wantState(t, d, msp.EnsureRole, "ready")
	clientPoolOpens(t, d)
}

func TestRoleSetupAsAUserWhoMayCreateRoles(t *testing.T) {
	role := useOwnRole(t)
	d, _ := installAs(t, "CREATEROLE")
	wantState(t, d, msp.GetLoginState, "not_set_up")
	wantState(t, d, msp.EnsureRole, "ready")
	clientPoolOpens(t, d)

	other, user := installAs(t, "CREATEROLE")
	st := wantState(t, other, msp.EnsureRole, "needs_admin")
	if strings.Contains(st.SQL, "CREATE ROLE") || !strings.Contains(st.SQL, "GRANT "+role) {
		t.Errorf("SQL for a role another user created: %s", st.SQL)
	}
	admin(t, st.SQL)
	wantState(t, other, msp.GetLoginState, "ready")
	clientPoolOpens(t, other)
	admin(t, `REVOKE `+role+` FROM `+user)
	wantState(t, other, msp.GetLoginState, "needs_admin")
}

func TestRoleSetupAsAPlainUserNeedsAnAdministrator(t *testing.T) {
	useOwnRole(t)
	d, _ := installAs(t, "")
	st := wantState(t, d, msp.GetLoginState, "needs_admin")
	if again := wantState(t, d, msp.EnsureRole, "needs_admin"); again != st {
		t.Errorf("ensureRole says %+v, loginState %+v", again, st)
	}
	admin(t, st.SQL)
	wantState(t, d, msp.GetLoginState, "ready")
	wantState(t, d, msp.EnsureRole, "ready")
	clientPoolOpens(t, d)
}

func TestRoleSetupWithoutTheRightToMakeTemporaryViews(t *testing.T) {
	useOwnRole(t)
	d, user := installAs(t, "")
	var name string
	if err := d.RawQueryRow(t.Context(), `SELECT current_database()`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	admin(t, `REVOKE TEMPORARY ON DATABASE `+name+` FROM PUBLIC, `+user)
	st := wantState(t, d, msp.GetLoginState, "needs_admin")
	admin(t, st.SQL)
	wantState(t, d, msp.GetLoginState, "ready")
	clientPoolOpens(t, d)
}

func TestTwoDatabasesSetUpTheRoleAtOnce(t *testing.T) {
	a, b := pgtest.OpenEmpty(t), pgtest.OpenEmpty(t)
	for range 5 {
		t.Run("race", func(t *testing.T) {
			useOwnRole(t)
			var wg sync.WaitGroup
			start := make(chan struct{})
			for i := range 8 {
				d := []*database.DB{a, b}[i%2]
				wg.Go(func() {
					<-start
					if st, err := msp.EnsureRole(t.Context(), d); err != nil || st.State != "ready" {
						t.Errorf("%+v %v", st, err)
					}
				})
			}
			close(start)
			wg.Wait()
		})
	}
}

func TestARoleWithTooManyRightsIsRefused(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	for name, c := range map[string]struct{ do, undo string }{
		"superuser":            {`ALTER ROLE % SUPERUSER`, `ALTER ROLE % NOSUPERUSER`},
		"bypasses row filters": {`ALTER ROLE % BYPASSRLS`, `ALTER ROLE % NOBYPASSRLS`},
		"member of a role":     {`GRANT pg_read_all_data TO %`, `REVOKE pg_read_all_data FROM %`},
	} {
		t.Run(name, func(t *testing.T) {
			role := useOwnRole(t)
			wantState(t, d, msp.EnsureRole, "ready")
			admin(t, strings.ReplaceAll(c.do, "%", role))
			wantState(t, d, msp.GetLoginState, "unsupported")
			wantState(t, d, msp.EnsureRole, "unsupported")
			admin(t, strings.ReplaceAll(c.undo, "%", role))
			wantState(t, d, msp.GetLoginState, "ready")
		})
	}
	for name, grant := range map[string]string{
		"a table": `SELECT ON hosts`, "one column": `SELECT (api_key) ON hosts`, "a write": `DELETE ON alerts`, "a sequence": `USAGE ON SEQUENCE vuln_lookup_log_id_seq`,
	} {
		for _, to := range []string{"the role", "PUBLIC"} {
			t.Run(name+" to "+to, func(t *testing.T) {
				role := useOwnRole(t)
				wantState(t, d, msp.EnsureRole, "ready")
				if to == "PUBLIC" {
					role = "PUBLIC"
				}
				if _, err := d.Exec(t.Context(), `GRANT `+grant+` TO `+role); err != nil {
					t.Fatal(err)
				}
				st := wantState(t, d, msp.GetLoginState, "unsupported")
				if !strings.Contains(st.Message, "can reach") {
					t.Errorf("message: %s", st.Message)
				}
				if _, err := d.Exec(t.Context(), `REVOKE `+grant+` FROM `+role); err != nil {
					t.Fatal(err)
				}
				wantState(t, d, msp.GetLoginState, "ready")
			})
		}
	}
}
