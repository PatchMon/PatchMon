package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

func TestParseMovedArgs(t *testing.T) {
	good := map[string]movedArgs{
		"moved --all":                                       {all: true},
		"moved --context a.example.test":                    {context: "a.example.test"},
		"moved --all --from 111 --apply":                    {all: true, from: "111", apply: true},
		"moved --apply --from=111 --context=a.example.test": {context: "a.example.test", from: "111", apply: true},
	}
	for in, want := range good {
		if got, err := parseMovedArgs(strings.Fields(in)); err != nil || got != want {
			t.Errorf("%q: %+v, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "move --all", "moved", "moved --all --context a", "moved --all --apply", "moved --all extra", "moved --all --force", "moved --from 111"} {
		if _, err := parseMovedArgs(strings.Fields(in)); err == nil || !strings.Contains(err.Error(), "usage:") {
			t.Errorf("%q: %v", in, err)
		}
	}
}

func TestAccountLinkCommandRefusesASelfHostedServer(t *testing.T) {
	t.Setenv("ENV_FILE", "/nonexistent")
	t.Setenv("DATABASE_URL", "postgresql://u:p@127.0.0.1:1/none")
	t.Setenv("JWT_SECRET", "command-test-secret-0123456789abcdef")
	t.Setenv("AI_ENCRYPTION_KEY", "command-test-encryption-key-012345")
	t.Setenv("REGISTRY_DATABASE_URL", "")
	t.Setenv("CORS_ORIGIN", "http://example.com")
	t.Setenv("APP_ENV", "development")
	var out, errs strings.Builder
	if code := accountLinkCommand([]string{"moved", "--all"}, &out, &errs); code != 1 || !strings.Contains(errs.String(), "Cloud regions only") || out.Len() != 0 {
		t.Errorf("code %d, out %q, err %q", code, out.String(), errs.String())
	}
	if code := accountLinkCommand([]string{"moved"}, &out, &errs); code != 2 {
		t.Errorf("wrong usage: code %d", code)
	}
}

type movedContext struct {
	d   *database.DB
	url string
}

func movedDatabase(t *testing.T) movedContext {
	t.Helper()
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	var name string
	if err := d.RawQueryRow(ctx, `SELECT current_database()`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	for _, sql := range []string{
		`INSERT INTO account_link_server (id, revision, status, client_id, client_secret_enc, proof_serial_enc, company, cluster_id, proof_due_at) VALUES (1, 7, 'copied', 'pml_1', 'enc', 'enc', 'Example Ltd', 'old', now())`,
		`INSERT INTO users (id, username, email, role, is_active, updated_at) VALUES ('u1', 'u1', 'u1@example.com', 'admin', true, now())`,
		`INSERT INTO account_link_users (user_id, client_id, grant_id, status, origin, contact_email, linked_user_email, scopes, refresh_token_enc) VALUES ('u1', 'pml_1', 'g', 'linked', 'assertion', 'e', 'e', 'plan', 'r')`,
		`INSERT INTO account_link_outbox (kind, client_id, user_id, token_enc) VALUES ('grant', 'pml_1', 'u1', 'r')`,
	} {
		if _, err := d.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	return movedContext{d: d, url: u.String()}
}

func (m movedContext) dump(t *testing.T) string {
	t.Helper()
	var out string
	if err := m.d.RawQueryRow(context.Background(), `SELECT concat_ws('|',
		(SELECT json_agg(s) FROM account_link_server s), (SELECT json_agg(l) FROM account_link_users l), (SELECT json_agg(o) FROM account_link_outbox o),
		(SELECT count(*) FROM audit_logs), (SELECT json_agg(i) FROM install_identity i), (SELECT json_agg(v) FROM schema_migrations v))`).Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestMovedCommandOnRealDatabases(t *testing.T) {
	ctx := context.Background()
	live, restore := movedDatabase(t), movedDatabase(t)
	current := store.NewLicenseStore(live.d).ClusterIdentifier(ctx)
	if current == "" {
		t.Skip("the test role cannot read the cluster identifier")
	}
	for _, m := range []movedContext{live, restore} {
		for _, q := range []string{
			`ALTER TABLE install_identity DISABLE TRIGGER install_identity_no_update`,
			`UPDATE install_identity SET install_id = '0b1c0000-0000-4000-8000-000000000001' WHERE id = 1`,
			`ALTER TABLE install_identity ENABLE TRIGGER install_identity_no_update`,
		} {
			if _, err := m.d.Exec(ctx, q); err != nil {
				t.Fatal(err)
			}
		}

	}
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	reg := hostctxtest.Registry(t, &hostctx.Entry{ID: "1", Slug: "live", Host: "live.example.test", DatabaseURL: live.url, Aliases: []string{"patch.customer.test"}},
		&hostctx.Entry{ID: "2", Slug: "restore", Host: "restore.example.test", DatabaseURL: restore.url})
	run := func(a movedArgs) string {
		t.Helper()
		var out strings.Builder
		failed, err := runMoved(ctx, &config.Config{DBConnectTimeout: pgtest.ConnectTimeout}, reg, rdb, slog.New(slog.DiscardHandler), a, &out)
		if err != nil || failed != 0 {
			t.Fatalf("failed %d, %v\n%s", failed, err, out.String())
		}
		return out.String()
	}
	liveBefore, restoreBefore := live.dump(t), restore.dump(t)
	for _, a := range []movedArgs{{all: true}, {context: "live.example.test"}, {all: true, from: "old"}, {all: true, from: "old", apply: true}, {context: "live.example.test", from: "other", apply: true}} {
		out := run(a)
		if live.dump(t) != liveBefore || restore.dump(t) != restoreBefore {
			t.Fatalf("%+v changed a database\n%s", a, out)
		}
	}
	if len(mr.Keys()) != 0 {
		t.Errorf("Redis keys %v", mr.Keys())
	}

	run(movedArgs{context: "patch.customer.test", from: "old", apply: true})
	if restore.dump(t) != restoreBefore {
		t.Error("the test restore was changed")
	}
	var got string
	if err := live.d.RawQueryRow(ctx, `SELECT concat_ws('|', revision, status, cluster_id, num_nonnulls(client_id, client_secret_enc, proof_serial_enc, company, proof_due_at),
		(SELECT count(*) FROM account_link_users), (SELECT count(*) FROM account_link_outbox),
		(SELECT string_agg(details, ',') FROM audit_logs WHERE event = 'account_link_server_moved')) FROM account_link_server`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf(`8|none|%s|0|0|0|{"from":"old","to":"%s"}`, current, current); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	after := live.dump(t)
	run(movedArgs{context: "live.example.test", from: "old", apply: true})
	if live.dump(t) != after {
		t.Error("a second run changed something")
	}
	third := movedDatabase(t)
	thirdBefore := third.dump(t)
	broken := hostctxtest.Registry(t, &hostctx.Entry{ID: "3", Slug: "third", Host: "third.example.test", DatabaseURL: third.url},
		&hostctx.Entry{ID: "4", Slug: "down", Host: "down.example.test", DatabaseURL: "postgresql://u:p@127.0.0.1:1/none"})
	var out strings.Builder
	failed, err := runMoved(ctx, &config.Config{DBConnectTimeout: pgtest.ConnectTimeout}, broken, rdb, slog.New(slog.DiscardHandler), movedArgs{all: true, from: "old", apply: true}, &out)
	if err != nil || failed == 0 || third.dump(t) != thirdBefore || !strings.Contains(out.String(), "could not read down.example.test") {
		t.Errorf("an unreadable context did not stop --all: failed %d, %v\n%s", failed, err, out.String())
	}
	if _, err := runMoved(ctx, &config.Config{}, reg, rdb, slog.New(slog.DiscardHandler), movedArgs{context: "gone.example.test"}, &strings.Builder{}); err == nil {
		t.Error("an unknown context was accepted")
	}
}
