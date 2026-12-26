package migrate_test

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/jackc/pgx/v5"
)

const coreOfPublic218 = 63

func coreBeforeExclusions(t *testing.T) uint {
	t.Helper()
	files, err := filepath.Glob("migrations/*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	before := uint64(0)
	for _, f := range files {
		if strings.HasSuffix(f, "_patch_exclusions.up.sql") {
			return uint(before)
		}
		if before, err = strconv.ParseUint(filepath.Base(f)[:6], 10, 32); err != nil {
			t.Fatal(err)
		}
	}
	t.Fatal("no patch_exclusions migration")
	return 0
}

func seedExclusions(t *testing.T, conn *pgx.Conn) {
	t.Helper()
	for _, s := range []string{
		`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key)
		 SELECT h, h, 'linux', '1', NOW(), h, h FROM unnest(ARRAY['plain', 'excluded', 'two-groups', 'direct', 'other-first', 'chosen', 'never', 'cleared', 'canary', 'own-window']) h`,
		`INSERT INTO host_groups (id, name, updated_at) VALUES ('G1', 'g-one', NOW()), ('G2', 'g-two', NOW()), ('G0', 'g-zero', NOW())`,
		`INSERT INTO patch_policies (id, name, patch_delay_type, delay_minutes, created_at, updated_at) VALUES
		 ('first', 'First', 'immediate', NULL, '2026-01-01', NOW()), ('nightly', 'Nightly', 'delayed', 30, '2026-01-02', NOW()),
		 ('weekly', 'Weekly', 'immediate', NULL, '2026-01-03', NOW())`,
		`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES
		 ('m1', 'plain', 'G1'), ('m2', 'excluded', 'G1'), ('m3', 'two-groups', 'G1'), ('m4', 'two-groups', 'G2'), ('m5', 'direct', 'G1'),
		 ('m6', 'other-first', 'G1'), ('m7', 'other-first', 'G0'), ('m8', 'chosen', 'G1'), ('m9', 'cleared', 'G1'), ('m10', 'canary', 'G1'), ('m11', 'own-window', 'G1')`,
		`INSERT INTO patch_policy_assignments (id, patch_policy_id, target_type, target_id, updated_at) VALUES
		 ('a0', 'first', 'host_group', 'G0', NOW()), ('a1', 'nightly', 'host_group', 'G1', NOW()), ('a2', 'weekly', 'host_group', 'G2', NOW()),
		 ('a3', 'nightly', 'host', 'direct', NOW())`,
		`INSERT INTO patch_policy_exclusions (id, patch_policy_id, host_id, updated_at)
		 SELECT 'e-' || h, 'nightly', h, NOW() FROM unnest(ARRAY['excluded', 'two-groups', 'direct', 'other-first', 'chosen', 'never', 'cleared', 'canary', 'own-window']) h`,
	} {
		if _, err := conn.Exec(context.Background(), s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
}

func triggersByHost(t *testing.T, conn *pgx.Conn) map[string]string {
	t.Helper()
	autos, err := policy.AutomationFor(context.Background(), db.New(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for h, a := range autos {
		out[h] = a.Schedule.Trigger
	}
	return out
}

func exclusionNotes(t *testing.T, conn *pgx.Conn) []string {
	t.Helper()
	rows, err := db.New(conn).ListUnacknowledgedPolicyUpgradeNotes(context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range rows {
		if r.Kind == "patch_exclusion" && r.Outcome != nil {
			out = append(out, r.HostFriendlyName+" from "+r.PolicyName+" "+*r.Outcome)
		}
	}
	slices.Sort(out)
	return out
}

const makeAutomatic = `UPDATE policies SET settings = jsonb_set(settings, '{schedule}', '{"trigger": "on_available"}') WHERE id IN ('first', 'nightly', 'weekly')`

func TestAnUpgradeFromThePublicReleaseKeepsExcludedHostsUnpatched(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	migrateTo(t, pmmigrate.Open, dbURL, coreOfPublic218)
	seedExclusions(t, conn)
	upAll(t, dbURL)
	assertValidSettings(t, conn)
	if _, err := conn.Exec(ctx, makeAutomatic); err != nil {
		t.Fatal(err)
	}
	got := triggersByHost(t, conn)
	want := map[string]string{"plain": "on_available", "excluded": "manual", "two-groups": "manual", "chosen": "manual", "cleared": "manual", "canary": "manual", "own-window": "manual",
		"direct": "on_available", "other-first": "on_available", "never": "manual"}
	for h, w := range want {
		if got[h] != w {
			t.Errorf("%s: trigger %q, want %q", h, got[h], w)
		}
	}
	if notes := strings.Join(exclusionNotes(t, conn), ", "); notes != "canary from Nightly set_to_manual, chosen from Nightly set_to_manual, cleared from Nightly set_to_manual, excluded from Nightly set_to_manual, "+
		"never from Nightly not_applied, other-first from Nightly not_applied, own-window from Nightly set_to_manual, two-groups from Nightly set_to_manual" {
		t.Errorf("the upgrade note names: %s", notes)
	}
	var delay string
	if err := conn.QueryRow(ctx, `SELECT settings -> 'schedule' ->> 'patch_delay_type' FROM host_policy_overrides WHERE host_id = 'excluded'`).Scan(&delay); err != nil || delay != "immediate" {
		t.Errorf("the timing kept on the host: %q %v", delay, err)
	}
}

func TestAnInstallThatAlreadyHasHostPoliciesKeepsExcludedHostsUnpatched(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	migrateTo(t, pmmigrate.Open, dbURL, coreOfPublic218)
	seedExclusions(t, conn)
	migrateTo(t, pmmigrate.Open, dbURL, coreBeforeExclusions(t))
	for _, s := range []string{
		makeAutomatic,
		`UPDATE policies SET name = 'Nightly servers' WHERE id = 'nightly'`,
		`UPDATE host_policy_overrides SET settings = '{"version": 1, "schedule": {"trigger": "on_available_delay", "delay_minutes": 60}}', legacy_copy = false WHERE host_id = 'chosen'`,
		`DELETE FROM host_policy_overrides WHERE host_id = 'cleared'`,
		`UPDATE host_policy_overrides SET settings = '{"version": 1, "schedule": {"window_start": "05:00", "window_minutes": 120}}', legacy_copy = false WHERE host_id = 'own-window'`,
		`UPDATE host_policy_overrides SET settings = settings || '{"reboot": {"reboot_policy": "always"}}', legacy_copy = false WHERE host_id = 'two-groups'`,
		`INSERT INTO rollout_rings (id, policy_id, ordinal, targets) VALUES ('r1', 'nightly', 1, '[{"type": "host", "id": "canary"}]'), ('r2', 'nightly', 2, '[{"type": "group", "id": "G1"}]')`,
	} {
		if _, err := conn.Exec(ctx, s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	if got := triggersByHost(t, conn); got["excluded"] != "on_available" {
		t.Fatalf("before the upgrade the excluded host follows the policy: %q", got["excluded"])
	}
	upAll(t, dbURL)
	assertValidSettings(t, conn)
	got := triggersByHost(t, conn)
	want := map[string]string{"plain": "on_available", "excluded": "manual", "two-groups": "manual", "cleared": "manual",
		"chosen": "on_available_delay", "canary": "on_available", "own-window": "on_available", "direct": "on_available", "other-first": "on_available", "never": "manual"}
	for h, w := range want {
		if got[h] != w {
			t.Errorf("%s: trigger %q, want %q", h, got[h], w)
		}
	}
	wantNotes := "canary from Nightly servers ring, chosen from Nightly servers own_schedule, cleared from Nightly servers set_to_manual, " +
		"excluded from Nightly servers set_to_manual, never from Nightly servers not_applied, other-first from Nightly servers not_applied, " +
		"own-window from Nightly servers own_schedule, two-groups from Nightly servers set_to_manual"
	if notes := strings.Join(exclusionNotes(t, conn), ", "); notes != wantNotes {
		t.Errorf("the upgrade note names: %s", notes)
	}

	migrateTo(t, pmmigrate.Open, dbURL, coreBeforeExclusions(t))
	if got := triggersByHost(t, conn); got["excluded"] != "on_available" || got["chosen"] != "on_available_delay" {
		t.Errorf("down gives back what was there: %v", got)
	}
	upAll(t, dbURL)
	if got := triggersByHost(t, conn); got["excluded"] != "manual" || got["cleared"] != "manual" {
		t.Errorf("up again: %v", got)
	}
	if notes := strings.Join(exclusionNotes(t, conn), ", "); notes != wantNotes {
		t.Errorf("the note after down and up again: %s", notes)
	}
}

func TestOpenRolloutsCheckTheirPatchedHostsOnceMoreAfterTheUpgrade(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	migrateTo(t, pmmigrate.Open, dbURL, coreBeforeExclusions(t))
	for _, s := range []string{
		`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key)
		 SELECT h, h, 'linux', '1', NOW(), h, h FROM unnest(ARRAY['patched', 'waits', 'nothing', 'running', 'earlier']) h`,
		`INSERT INTO rollouts (id, policy_name, status, current_ring) VALUES ('open', 'Nightly', 'running', 2), ('done', 'Nightly', 'completed', 2)`,
		`INSERT INTO rollout_ring_hosts (id, rollout_id, ring_ordinal, host_id, status, patch_run_id, waiting_reason) VALUES
		 ('1', 'open', 2, 'patched', 'succeeded', 'r1', NULL), ('2', 'open', 2, 'waits', 'succeeded', 'r2', 'offline'), ('3', 'open', 2, 'nothing', 'succeeded', NULL, NULL),
		 ('4', 'open', 2, 'running', 'running', 'r4', NULL), ('5', 'open', 1, 'earlier', 'succeeded', 'r5', NULL), ('6', 'done', 2, 'patched', 'succeeded', 'r6', NULL)`,
	} {
		if _, err := conn.Exec(ctx, s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	upAll(t, dbURL)
	var got string
	if err := conn.QueryRow(ctx, `SELECT string_agg(id || '=' || waiting_reason, ', ' ORDER BY id) FROM rollout_ring_hosts WHERE waiting_reason IS NOT NULL`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "1=waiting for the check after its patch run, 2=offline" {
		t.Errorf("hosts that are checked again: %s", got)
	}
}
