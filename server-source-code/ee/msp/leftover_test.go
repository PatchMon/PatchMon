package msp_test

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

const dropShownColumn = `ALTER TABLE public.host_packages DROP COLUMN wua_description`

func temporaryViews(t *testing.T, d *database.DB) (n int) {
	t.Helper()
	if err := d.RawQueryRow(t.Context(), `SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE c.relkind = 'v' AND n.nspname LIKE 'pg_temp_%'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestLeftoverViewsDoNotStopAMigration(t *testing.T) {
	useOwnRole(t)
	for name, open := range map[string]func(t *testing.T) *database.DB{
		"superuser": func(t *testing.T) *database.DB { return pgtest.OpenEmpty(t) },
		"plain user": func(t *testing.T) *database.DB {
			d, _ := installAs(t, "")
			admin(t, wantState(t, d, msp.EnsureRole, "needs_admin").SQL)
			return d
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := open(t)
			url := connString(t, d)
			if dropped, err := migrate.DropLeftoverClientViews(url); err != nil || dropped {
				t.Fatalf("before any client signed in: %v %v", dropped, err)
			}
			wantState(t, d, msp.EnsureRole, "ready")
			clientPoolOpens(t, d)

			// A session that built its views without the lock looks like one the database lost in a crash.
			orphan, err := pgx.Connect(t.Context(), url)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = orphan.Close(t.Context()) }()
			if _, err := orphan.Exec(t.Context(), `CREATE TEMP VIEW host_packages AS SELECT t.id, t.wua_description FROM public.host_packages t WHERE NULL::`+clientscope.ViewAnchor+` IS NULL`); err != nil {
				t.Fatal(err)
			}
			if _, err := d.Exec(t.Context(), dropShownColumn); err == nil {
				t.Fatal("the leftover view did not hold the column, so this test proves nothing")
			}
			if err := migrate.Run(url, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
				t.Fatal(err)
			}
			if _, err := d.Exec(t.Context(), dropShownColumn); err != nil {
				t.Errorf("a migration after the clean-up: %v", err)
			}
		})
	}
}

func TestViewsOfALiveSessionStay(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	d := clientDB(t, r, r.alpha)
	mustSee(t, d, r.alpha)
	if dropped, err := migrate.DropLeftoverClientViews(connString(t, r.d)); !errors.Is(err, migrate.ErrClientViewsInUse) || dropped {
		t.Errorf("views in use: dropped %v, %v", dropped, err)
	}
	var out strings.Builder
	if err := migrate.Run(connString(t, r.d), slog.New(slog.NewTextHandler(&out, nil))); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(out.String(), "level=WARN"); n != 1 || !strings.Contains(out.String(), "another server still uses client logins") {
		t.Errorf("the start-up log has %d warnings: %s", n, out.String())
	}
	mustSee(t, d, r.alpha)
}

// TestClientViewsAfterADatabaseCrash kills the container named in PATCHMON_MSP_CRASH_CONTAINER, which must be the test database.
func TestClientViewsAfterADatabaseCrash(t *testing.T) {
	container := os.Getenv("PATCHMON_MSP_CRASH_CONTAINER")
	if container == "" {
		t.Skip("PATCHMON_MSP_CRASH_CONTAINER not set")
	}
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	r.want(r.alpha.token, "hosts/options", 200, "alphamark-host")
	url := connString(t, r.d)
	for _, args := range [][]string{{"kill", container}, {"start", container}} {
		if out, err := exec.Command("docker", args...).CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
	}
	deadline := time.Now().Add(60 * time.Second)
	for r.d.Health(t.Context()) != nil {
		if time.Now().After(deadline) {
			t.Fatal("the database did not come back")
		}
		time.Sleep(200 * time.Millisecond)
	}
	msp.ResetPools(r.hook)
	left := temporaryViews(t, r.d)
	_, blocked := r.d.Exec(t.Context(), dropShownColumn)
	if left == 0 || blocked == nil {
		t.Fatalf("%d views left after the crash, migration: %v", left, blocked)
	}
	if err := migrate.Run(url, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	if _, err := r.d.Exec(t.Context(), dropShownColumn); err != nil {
		t.Errorf("migration after the clean-up: %v", err)
	}
	t.Logf("%d views left after the crash (%s), %d after the clean-up", left, strings.SplitN(blocked.Error(), " because", 2)[0], temporaryViews(t, r.d))
	r.exec(`ALTER TABLE public.host_packages ADD COLUMN wua_description TEXT`)
	if rec := r.do(r.alpha.token, http.MethodGet, "/api/v1/hosts/options", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "alphamark-host") {
		t.Errorf("client page after the clean-up: %d %s", rec.Code, rec.Body.String())
	}
}
