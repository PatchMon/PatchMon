package migrate_test

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

// catalogue lists everything a migration can change in a database, with its rights, and the rights of the one who migrates.
const catalogue = `
SELECT format('table %s kind=%s owner=%s acl=%s rls=%s options=%s', c.oid::regclass, c.relkind, c.relowner::regrole, c.relacl, c.relrowsecurity, c.reloptions) FROM pg_class c WHERE c.relnamespace = 'public'::regnamespace AND c.relkind IN ('r','p','v','m','S')
UNION ALL SELECT format('column %s.%s %s notnull=%s default=%s acl=%s', a.attrelid::regclass, a.attname, format_type(a.atttypid, a.atttypmod), a.attnotnull, pg_get_expr(d.adbin, d.adrelid), a.attacl)
	FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
	WHERE c.relnamespace = 'public'::regnamespace AND c.relkind IN ('r','p','v','m') AND a.attnum > 0 AND NOT a.attisdropped
UNION ALL SELECT 'index ' || indexdef FROM pg_indexes WHERE schemaname = 'public'
UNION ALL SELECT format('constraint %s on %s %s', conname, conrelid::regclass, pg_get_constraintdef(oid)) FROM pg_constraint WHERE connamespace = 'public'::regnamespace
UNION ALL SELECT 'trigger ' || pg_get_triggerdef(oid) FROM pg_trigger WHERE NOT tgisinternal
UNION ALL SELECT format('function %s definer=%s acl=%s %s', p.oid::regprocedure, p.prosecdef, p.proacl, md5(p.prosrc)) FROM pg_proc p WHERE p.pronamespace = 'public'::regnamespace
UNION ALL SELECT format('type %s', t.typname) FROM pg_type t WHERE t.typnamespace = 'public'::regnamespace AND t.typtype IN ('e','d')
UNION ALL SELECT format('extension %s', extname) FROM pg_extension
UNION ALL SELECT format('schema %s owner=%s acl=%s', nspname, nspowner::regrole, nspacl) FROM pg_namespace WHERE nspname !~ '^pg_(toast|temp)'
UNION ALL SELECT format('default rights %s', defaclacl) FROM pg_default_acl
UNION ALL SELECT format('database acl=%s', datacl) FROM pg_database WHERE datname = current_database()
UNION ALL SELECT format('me super=%s createdb=%s createrole=%s bypassrls=%s replication=%s member=%s', rolsuper, rolcreatedb, rolcreaterole, rolbypassrls, rolreplication, (SELECT count(*) FROM pg_auth_members WHERE member = r.oid)) FROM pg_roles r WHERE rolname = current_user`

func TestTheWorkspacesMigrationOnAServerThatNeverUsesIt(t *testing.T) {
	ctx := context.Background()
	const beforeWorkspaces, withWorkspaces = 13, 14
	const owner, password = "patchmon_test_plain_owner", "plain-owner-test"
	dropOwner := func() {}
	t.Cleanup(func() { dropOwner() })
	adminURL, admin := scratchDatabase(t)
	u, err := url.Parse(adminURL)
	if err != nil {
		t.Fatal(err)
	}
	name := strings.TrimPrefix(u.Path, "/")
	role := owner + name[strings.LastIndex(name, "_"):]
	dropOwner = func() {
		c, err := pgtest.Conn(ctx, os.Getenv(pgtest.EnvURL))
		if err == nil {
			_, err = c.Exec(ctx, `DROP ROLE IF EXISTS `+pgx.Identifier{role}.Sanitize())
			_ = c.Close(ctx)
		}
		if err != nil {
			t.Errorf("drop the role: %v", err)
		}
	}
	for _, sql := range []string{
		`CREATE ROLE ` + pgx.Identifier{role}.Sanitize() + ` LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD '` + password + `'`,
		`ALTER DATABASE ` + pgx.Identifier{name}.Sanitize() + ` OWNER TO ` + pgx.Identifier{role}.Sanitize(),
	} {
		if _, err := admin.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	u.User = url.UserPassword(role, password)
	dbURL := u.String()
	conn, err := pgx.Connect(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })

	migrateTo(t, pmmigrate.Open, dbURL, 63)
	for _, sql := range []string{
		`INSERT INTO users (id, username, email, role, is_active, updated_at) VALUES ('u1', 'ana', 'ana@example.test', 'superadmin', true, NOW())`,
		`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, last_update, api_id, api_key, status) VALUES ('h1', 'web', 'linux', '1', NOW(), NOW(), 'a1', 'k1', 'active')`,
	} {
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	state := func() map[string]bool {
		t.Helper()
		rows, err := conn.Query(ctx, catalogue)
		if err != nil {
			t.Fatal(err)
		}
		lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil || len(lines) < 500 {
			t.Fatalf("%d lines, %v", len(lines), err)
		}
		out := make(map[string]bool, len(lines))
		for _, l := range lines {
			out[l] = true
		}
		return out
	}
	if from, _, err := pmmigrate.Upgrade(ctx, dbURL, pmmigrate.UpgradeOptions{}); err != nil || from != 63 {
		t.Fatalf("an upgrade from %d by a user with no rights beyond the database: %v", from, err)
	}
	if ok, err := pmmigrate.UpToDate(ctx, dbURL); err != nil || !ok {
		t.Fatalf("after the upgrade: %v %v", ok, err)
	}
	var people, hosts, workspaces int
	if err := conn.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM users WHERE id = 'u1' AND is_active), (SELECT COUNT(*) FROM hosts WHERE id = 'h1' AND api_id = 'a1'), (SELECT COUNT(*) FROM msp_workspaces)`).Scan(&people, &hosts, &workspaces); err != nil || people != 1 || hosts != 1 || workspaces != 0 {
		t.Fatalf("%d people, %d hosts, %d workspaces, %v", people, hosts, workspaces, err)
	}

	migrateTo(t, pmmigrate.OpenEE, dbURL, beforeWorkspaces)
	before := state()
	migrateTo(t, pmmigrate.OpenEE, dbURL, withWorkspaces)
	after := state()
	for l := range before {
		if !after[l] {
			t.Errorf("changed or gone: %s", l)
		}
	}
	added := 0
	for l := range after {
		if before[l] {
			continue
		}
		added++
		if !strings.Contains(l, "msp_workspaces") {
			t.Errorf("new: %s", l)
		}
	}
	if added == 0 {
		t.Error("the migration added nothing, so this test compared the wrong versions")
	}
}
