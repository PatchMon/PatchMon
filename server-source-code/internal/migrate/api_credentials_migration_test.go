package migrate_test

import (
	"context"
	"testing"

	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
)

func TestTheAPICredentialMigrationWidensNothing(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	text := func(sql, id string) (v string) {
		t.Helper()
		if err := conn.QueryRow(ctx, sql, id).Scan(&v); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return
	}
	migrateTo(t, pmmigrate.Open, dbURL, 137)
	stored := map[string][2]string{
		"usual":          {`{"host": ["get", "put", "patch", "update", "delete"]}`, `{"host": ["get", "put", "patch", "update", "delete"]}`},
		"with spaces":    {`{"host": [" get", "delete\n", "\u00a0get"]}`, `{"host": [" get", "delete\n", "\u00a0get"]}`},
		"new names":      {`{"host": ["get", "create", " edit ", "report"], "package": ["get"], "patching": ["run"], "vulnerability": null}`, `{"host": ["get"]}`},
		"only new names": {`{"alert": ["manage"]}`, `{}`},
		"no actions":     {`{"host": []}`, `{"host": []}`},
		"unreadable":     {`{"host": ["get"], "alert": "manage"}`, `{"host": ["get"], "alert": "manage"}`},
		"numbers":        {`{"host": ["get", 5], "alert": ["manage"]}`, `{"host": ["get", 5], "alert": ["manage"]}`},
		"null":           {`null`, `null`},
	}
	for id, s := range stored {
		exec(`INSERT INTO auto_enrollment_tokens (id, token_name, token_key, token_secret, allowed_ip_ranges, updated_at, scopes) VALUES ($1, $1, $1, 'x', '{}', NOW(), $2::text::jsonb)`, id, s[0])
	}
	exec(`INSERT INTO auto_enrollment_tokens (id, token_name, token_key, token_secret, allowed_ip_ranges, updated_at) VALUES ('none', 'none', 'none', 'x', '{}', NOW())`)
	migrateTo(t, pmmigrate.Open, dbURL, 138)
	for id, s := range stored {
		if ok := text(`SELECT (scopes = '`+s[1]+`'::jsonb)::text FROM auto_enrollment_tokens WHERE id = $1`, id); ok != "true" {
			t.Errorf("%s: %s", id, text(`SELECT scopes::text FROM auto_enrollment_tokens WHERE id = $1`, id))
		}
	}
	if n := text(`SELECT COUNT(*)::text FROM auto_enrollment_tokens WHERE allowed_host_group_ids IS NULL AND is_active AND $1 = ''`, ""); n != "9" {
		t.Errorf("%s of 9 credentials still reach every host", n)
	}
	if _, err := conn.Exec(ctx, `UPDATE auto_enrollment_tokens SET allowed_host_group_ids = '{}'`); err == nil {
		t.Error("an empty limit was stored")
	}

	exec(`UPDATE auto_enrollment_tokens SET allowed_host_group_ids = '{gone}' WHERE id = 'usual'`)
	migrateTo(t, pmmigrate.Open, dbURL, 137)
	if a, b := text(`SELECT is_active::text FROM auto_enrollment_tokens WHERE id = $1`, "usual"), text(`SELECT is_active::text FROM auto_enrollment_tokens WHERE id = $1`, "none"); a != "false" || b != "true" {
		t.Errorf("after the down migration: limited active %s, other active %s", a, b)
	}
}
