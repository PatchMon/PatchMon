package migrate_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func seedLegacyPolicies(t *testing.T, conn *pgx.Conn) {
	t.Helper()
	at := func(h int) time.Time { return time.Date(2026, 2, 1, h, 0, 0, 0, time.UTC) }
	stmts := []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key)
		  SELECT 'h' || n, 'host-' || n, 'linux', '1', NOW(), 'h' || n, 'h' || n FROM generate_series(1, 13) n`, nil},
		{`INSERT INTO host_groups (id, name, updated_at) VALUES ('G1', 'g-one', NOW()), ('G2', 'g-two', NOW()), ('G3', 'g-three', NOW())`, nil},
		{`INSERT INTO patch_policies (id, name, patch_delay_type, delay_minutes, fixed_time_utc, created_at, updated_at) VALUES
		  ('nightly', 'Nightly', 'fixed_time', NULL, '02:00', $1, $1),
		  ('delayed', 'Delayed', 'delayed', 30, NULL, $2, $2),
		  ('early', 'Early', 'fixed_time', NULL, '05:00', $3, $3),
		  ('late', 'Late', 'delayed', 90, NULL, $4, $4),
		  ('badfixed', 'Bad fixed', 'fixed_time', NULL, '7pm', $4, $4),
		  ('emptyfixed', 'Empty fixed', 'fixed_time', NULL, '', $4, $4),
		  ('huge', 'Huge delay', 'delayed', 600000, NULL, $4, $4),
		  ('seconds', 'Seconds', 'fixed_time', NULL, ' 04:05:06 ', $4, $4),
		  ('plus', 'Plus', 'fixed_time', NULL, '+05:+07', $4, $4)`, []any{at(1), at(2), at(3), at(4)}},
		{`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES
		  ('m1', 'h1', 'G1'), ('m2', 'h2', 'G1'), ('m3a', 'h3', 'G1'), ('m3b', 'h3', 'G2'),
		  ('m4', 'h4', 'G1'), ('m5', 'h5', 'G3'), ('m8a', 'h8', 'G1'), ('m8b', 'h8', 'G2')`, nil},
		{`INSERT INTO patch_policy_assignments (id, patch_policy_id, target_type, target_id, created_at, updated_at) VALUES
		  ('a1', 'nightly', 'host_group', 'G1', $1, NOW()),
		  ('a2', 'delayed', 'host_group', 'G2', $1, NOW()),
		  ('a3', 'late', 'host_group', 'G3', $1, NOW()),
		  ('a5', 'delayed', 'host', 'h4', $1, NOW()),
		  ('a6', 'late', 'host', 'h7', $1, NOW()),
		  ('a7', 'badfixed', 'host', 'h9', $1, NOW()),
		  ('a8', 'emptyfixed', 'host', 'h10', $1, NOW()),
		  ('a9', 'huge', 'host', 'h11', $1, NOW()),
		  ('a10', 'seconds', 'host', 'h12', $1, NOW()),
		  ('a11', 'plus', 'host', 'h13', $1, NOW())`, []any{at(5)}},
		{`INSERT INTO patch_policy_exclusions (id, patch_policy_id, host_id, updated_at) VALUES
		  ('e1', 'nightly', 'h1', NOW()), ('e3', 'nightly', 'h3', NOW()), ('e4', 'delayed', 'h4', NOW())`, nil},
	}
	for _, s := range stmts {
		if _, err := conn.Exec(context.Background(), s.sql, s.args...); err != nil {
			t.Fatalf("%s: %v", s.sql, err)
		}
	}
}

func TestPoliciesCopyKeepsLegacyTiming(t *testing.T) {
	dbURL, conn := scratchDatabase(t)
	ctx := context.Background()
	migrateTo(t, pmmigrate.Open, dbURL, lastCoreBeforePolicies)
	seedLegacyPolicies(t, conn)
	upAll(t, dbURL)

	d, err := database.NewFromURL(ctx, dbURL, 2, 1, &config.Config{DBConnectTimeout: 5})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	legacy := store.NewPatchPoliciesStore(d)
	resolver := policy.NewResolver(store.NewPoliciesStore(d))

	want := map[string]string{
		"h1":  "immediate",
		"h2":  "fixed_time 02:00",
		"h3":  "delayed 30",
		"h4":  "delayed 30",
		"h5":  "delayed 90",
		"h6":  "immediate",
		"h7":  "delayed 90",
		"h9":  "invalid fixed time runs now",
		"h10": "empty fixed time runs now",
		"h12": "fixed time with seconds",
		"h13": "fixed time with plus signs",
	}
	for host, label := range want {
		old, err := legacy.ResolveEffectivePolicy(ctx, host)
		if err != nil {
			t.Fatalf("legacy %s: %v", host, err)
		}
		e, err := resolver.ForHost(ctx, host)
		if err != nil {
			t.Fatalf("resolver %s: %v", host, err)
		}
		got := &db.PatchPolicy{PatchDelayType: e.Schedule.PatchDelayType, DelayMinutes: e.Schedule.DelayMinutes, FixedTimeUtc: e.Schedule.FixedTimeUTC}
		oldAt, _ := legacy.ComputeRunAtWithMeta(old, "UTC")
		newAt, _ := legacy.ComputeRunAtWithMeta(got, "UTC")
		if d := newAt.Sub(oldAt); d < -5*time.Second || d > 5*time.Second {
			t.Errorf("%s (%s): legacy runs at %v, resolver at %v (%+v)", host, label, oldAt, newAt, e.Schedule)
		}
		if host == "h2" && e.Sources["schedule.patch_delay_type"].Kind != policy.SourceGroup {
			t.Errorf("h2 needs no pin, but its timing comes from %+v", e.Sources["schedule.patch_delay_type"])
		}
		if host == "h4" && e.Sources["schedule.patch_delay_type"].Kind == policy.SourceHost && e.Sources["schedule.patch_delay_type"].PolicyID == "" {
			t.Errorf("h4's exclusion is ignored by legacy (direct assignment), so it must not be pinned")
		}
	}

	huge, err := resolver.ForHost(ctx, "h11")
	if err != nil {
		t.Fatal(err)
	}
	if huge.Schedule.PatchDelayType != "delayed" || huge.Schedule.DelayMinutes == nil || *huge.Schedule.DelayMinutes != 525600 {
		t.Errorf("a legacy delay over a year must be capped at 525600: %+v", huge.Schedule)
	}

	var pin []byte
	if err := conn.QueryRow(ctx, `SELECT settings -> 'schedule' FROM host_policy_overrides WHERE host_id = 'h1'`).Scan(&pin); err != nil {
		t.Fatal(err)
	}
	if string(pin) != `{"trigger": "manual", "patch_delay_type": "immediate"}` {
		t.Errorf("h1's pin = %s, want an immediate patch_delay_type and the Manual trigger of an excluded host", pin)
	}
	assertValidSettings(t, conn)
}

func TestPoliciesCopyReportsAmbiguousHosts(t *testing.T) {
	dbURL, conn := scratchDatabase(t)
	ctx := context.Background()
	migrateTo(t, pmmigrate.Open, dbURL, lastCoreBeforePolicies)
	seedLegacyPolicies(t, conn)
	upAll(t, dbURL)

	cfg, err := pgx.ParseConfig(dbURL)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var notices []string
	cfg.OnNotice = func(_ *pgconn.PgConn, n *pgconn.Notice) {
		mu.Lock()
		notices = append(notices, n.Message)
		mu.Unlock()
	}
	listener, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close(ctx) }()
	body, err := os.ReadFile("migrations/000071_v2-1-55_policies_copy.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := listener.Exec(ctx, string(body)); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	var h8 int
	for _, n := range notices {
		if strings.Contains(n, "(h8)") {
			h8++
			if !strings.Contains(n, "it now gets Nightly") {
				t.Errorf("notice for h8 names the wrong policy: %s", n)
			}
		}
		for _, quiet := range []string{"(h1)", "(h2)", "(h6)"} {
			if strings.Contains(n, quiet) {
				t.Errorf("notice for a host with one candidate policy: %s", n)
			}
		}
	}
	if h8 != 1 {
		t.Errorf("want one notice for h8, got %d: %v", h8, notices)
	}

	d, err := database.NewFromURL(ctx, dbURL, 2, 1, &config.Config{DBConnectTimeout: 5})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	st := store.NewPoliciesStore(d)
	multiGroup := func() []db.ListUnacknowledgedPolicyUpgradeNotesRow {
		t.Helper()
		all, err := st.UnacknowledgedUpgradeNotes(ctx, 1000)
		if err != nil {
			t.Fatal(err)
		}
		var out []db.ListUnacknowledgedPolicyUpgradeNotesRow
		for _, n := range all {
			if n.Kind == "multi_group" {
				out = append(out, n)
			}
		}
		return out
	}
	open := multiGroup()
	if len(open) != 1 {
		t.Fatalf("want one upgrade note after running the copy twice, got %+v", open)
	}
	n := open[0]
	if n.HostID != "h8" || n.Kind != "multi_group" || n.PolicyName != "Nightly" || n.PolicyID == nil || *n.PolicyID != "nightly" || n.LegacyTimingKept {
		t.Errorf("note = %+v", n)
	}

	all, err := st.UnacknowledgedUpgradeNotes(ctx, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	database.LogPolicyUpgradeNotes(ctx, d, slog.New(slog.NewTextHandler(&logs, nil)))
	if want := fmt.Sprintf("count=%d", len(all)); !strings.Contains(logs.String(), want) {
		t.Errorf("startup log = %q, want %s", logs.String(), want)
	}

	if changed, err := st.AcknowledgeUpgradeNotes(ctx, []string{n.ID}); err != nil || changed != 1 {
		t.Fatalf("acknowledge = %d, %v", changed, err)
	}
	if open := multiGroup(); len(open) != 0 {
		t.Errorf("after acknowledging: %+v", open)
	}
	ids := make([]string, 0, len(all))
	for _, x := range all {
		ids = append(ids, x.ID)
	}
	if _, err := st.AcknowledgeUpgradeNotes(ctx, ids); err != nil {
		t.Fatal(err)
	}
	logs.Reset()
	database.LogPolicyUpgradeNotes(ctx, d, slog.New(slog.NewTextHandler(&logs, nil)))
	if logs.Len() != 0 {
		t.Errorf("nothing left to review, but logged %q", logs.String())
	}
}
