package migrate_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/golang-migrate/migrate/v4"
	"github.com/jackc/pgx/v5"
)

type manualCase struct {
	host, what string
	groups     []string
	direct     string
	excluded   []string
	// after runs once the host has Host Policies, with $1 as the host.
	after []string
	// legacy and now are "at once", minutes, a time of day with its zone, or "refused"; note is the banner's kind.
	legacy, now, note string
}

const loseNumber = `UPDATE host_policy_overrides SET settings = settings #- '{schedule,delay_minutes}' WHERE host_id = $1`

var manualCases = []manualCase{
	{"never", "no old policy", nil, "", nil, nil, "at once", "at once", ""},
	{"group30", "old policy of its group, number lost", []string{"A"}, "", nil, nil, "30", "30", ""},
	{"fixed", "fixed time, unchanged", nil, "night", nil, nil, "02:00 Europe/London", "02:00 Europe/London", ""},
	{"excluded", "excluded from its group's policy", []string{"A"}, "", []string{"a30"}, nil, "at once", "at once", ""},
	{"pinned", "pinned to its second group's delay, number lost", []string{"A", "B"}, "", []string{"a30"}, []string{loseNumber}, "1440", "1440", ""},
	{"joined", "the same, but it joined a group since", []string{"A", "B"}, "", []string{"a30"},
		[]string{loseNumber, `INSERT INTO host_group_memberships (id, host_id, host_group_id, created_at) VALUES ('late', $1, 'E', NOW() + interval '1 hour')`}, "1440", "refused", "delay_missing"},
	{"several", "the same, with a third group whose policy could also have applied", []string{"A", "B", "C"}, "", []string{"a30"}, []string{loseNumber}, "?", "refused", "delay_missing"},
	{"unknown", "delay set on the host by hand, number lost", nil, "", nil,
		[]string{`UPDATE host_policy_overrides SET settings = settings || '{"schedule":{"patch_delay_type":"delayed"}}' WHERE host_id = $1`}, "at once", "refused", "delay_missing"},
	{"automatic", "policy triggers after a delay, number lost, Default has one", nil, "auto30", nil, nil, "30", "refused", "delay_missing"},
	{"covered", "policy lost its number, the next host triggers after a delay", []string{"D"}, "", nil, nil, "45", "45", ""},
	{"ownauto", "its own trigger is after a delay", []string{"D"}, "", nil,
		[]string{`UPDATE host_policy_overrides SET settings = settings || '{"schedule":{"trigger":"on_available_delay"}}' WHERE host_id = $1`}, "45", "45", ""},
	{"both", "its own trigger and its own manual start are both after a delay, no number", []string{"F"}, "", nil,
		[]string{`UPDATE host_policy_overrides SET settings = settings || '{"schedule":{"trigger":"on_available_delay","patch_delay_type":"delayed"}}' WHERE host_id = $1`}, "50", "refused", "delay_missing"},
	{"beside", "policy not repaired because of the host before", []string{"F"}, "", nil, nil, "50", "refused", "delay_missing"},
	{"pinauto", "pinned, number lost, its own trigger is after a delay", []string{"A2", "B"}, "", []string{"a2"},
		[]string{loseNumber, `UPDATE host_policy_overrides SET settings = jsonb_set(settings, '{schedule,trigger}', '"on_available_delay"') WHERE host_id = $1`}, "1440", "refused", "delay_missing"},
	{"zone", "its policy has a time zone now", nil, "tokyo", nil, nil, "02:00 Europe/London", "02:00 Asia/Tokyo", "start_changed"},
	{"onavail", "its policy has another number for the automatic delay", nil, "replaced", nil, nil, "30", "10", "start_changed"},
	{"moved", "moved to a host policy without manual timing", nil, "own30", nil,
		[]string{`UPDATE policy_assignments SET policy_id = 'plain' WHERE target_type = 'host' AND target_id = $1`}, "30", "at once", "start_changed"},
	{"later", "gets a delay from a new host policy", nil, "", nil, []string{`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('new20', 'host', $1)`}, "at once", "20", "start_changed"},
	{"capped", "over a year", nil, "huge", nil, nil, "600000", "525600", "start_changed"},
	{"ambiguous", "two groups with different old policies", []string{"A", "B"}, "", nil, nil, "?", "30", "start_changed"},
}

func seedManualCases(t *testing.T) (string, *pgx.Conn) {
	t.Helper()
	dbURL, conn := scratchDatabase(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(context.Background(), sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	migrateTo(t, pmmigrate.Open, dbURL, lastCoreBeforePolicies)
	for i, p := range []struct{ id, kind, delay, fixed string }{{"a30", "delayed", "30", ""}, {"a2", "delayed", "35", ""}, {"b1440", "delayed", "1440", ""}, {"c60", "delayed", "60", ""}, {"d45", "delayed", "45", ""}, {"f50", "delayed", "50", ""},
		{"night", "fixed_time", "", "2:00"}, {"tokyo", "fixed_time", "", "02:00"}, {"auto30", "delayed", "30", ""}, {"replaced", "delayed", "30", ""}, {"own30", "delayed", "30", ""}, {"huge", "delayed", "600000", ""}} {
		exec(`INSERT INTO patch_policies (id, name, patch_delay_type, delay_minutes, fixed_time_utc, created_at, updated_at) VALUES ($1, $1, $2, NULLIF($3, '')::INTEGER, NULLIF($4, ''), timestamp '2026-01-01' + $5::INTEGER * interval '1 hour', NOW())`, p.id, p.kind, p.delay, p.fixed, i)
	}
	for g, p := range map[string]string{"A": "a30", "A2": "a2", "B": "b1440", "C": "c60", "D": "d45", "F": "f50", "E": ""} {
		exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ($1, $1, NOW())`, g)
		if p != "" {
			exec(`INSERT INTO patch_policy_assignments (id, patch_policy_id, target_type, target_id, updated_at) VALUES ($1, $2, 'host_group', $3, NOW())`, "g"+g, p, g)
		}
	}
	for _, c := range manualCases {
		exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, created_at, api_id, api_key) VALUES ($1, $1, 'linux', '1', NOW(), '2026-01-01', $1, $1)`, c.host)
		for _, g := range c.groups {
			exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id, created_at) VALUES ($1, $2, $3, '2026-01-01')`, c.host+g, c.host, g)
		}
		if c.direct != "" {
			exec(`INSERT INTO patch_policy_assignments (id, patch_policy_id, target_type, target_id, updated_at) VALUES ($1, $2, 'host', $1, NOW())`, c.host, c.direct)
		}
		for _, p := range c.excluded {
			exec(`INSERT INTO patch_policy_exclusions (id, patch_policy_id, host_id, updated_at) VALUES ($1, $2, $3, NOW())`, c.host+p, p, c.host)
		}
	}
	migrateTo(t, pmmigrate.Open, dbURL, 134)

	exec(`UPDATE policies SET settings = settings #- '{schedule,delay_minutes}' WHERE id IN ('a30', 'auto30', 'd45', 'f50')`)
	exec(`UPDATE policies SET settings = jsonb_set(settings, '{schedule,trigger}', '"on_available_delay"') WHERE id IN ('auto30', 'replaced')`)
	exec(`UPDATE policies SET settings = jsonb_set(settings, '{schedule,delay_minutes}', '10') WHERE id = 'replaced'`)
	exec(`UPDATE policies SET settings = jsonb_set(settings, '{schedule,delay_minutes}', '240') WHERE is_default`)
	exec(`UPDATE policies SET settings = jsonb_set(settings, '{schedule,timezone}', '"Asia/Tokyo"') WHERE id = 'tokyo'`)
	exec(`INSERT INTO policies (id, name, settings) VALUES ('plain', 'plain', '{"version":1}'), ('new20', 'new20', '{"version":1,"schedule":{"patch_delay_type":"delayed","delay_minutes":20}}')`)
	for _, c := range manualCases {
		for _, sql := range c.after {
			exec(sql, c.host)
		}
	}
	return dbURL, conn
}

func startWords(raw []byte) string {
	var s struct {
		Start, Time, Timezone string
		Minutes               int
	}
	if raw == nil || json.Unmarshal(raw, &s) != nil {
		return "-"
	}
	switch s.Start {
	case "delayed":
		return fmt.Sprint(s.Minutes)
	case "fixed_time":
		if s.Timezone == "" {
			s.Timezone = "Europe/London"
		}
		return s.Time + " " + s.Timezone
	case "immediate":
		return "at once"
	}
	return s.Start
}

func TestManualStartsAfterTheUpgrade(t *testing.T) {
	const org = "Europe/London"
	ctx := context.Background()
	dbURL, conn := seedManualCases(t)
	d, err := pgtest.Connect(ctx, dbURL, 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	legacy, resolver := store.NewPatchPoliciesStore(d), policy.NewResolver(store.NewPoliciesStore(d))
	now := time.Now().UTC()
	automatic := func() map[string]string {
		t.Helper()
		out := map[string]string{}
		for _, c := range manualCases {
			e, err := resolver.ForHost(ctx, c.host)
			if err != nil {
				t.Fatalf("%s: %v", c.host, err)
			}
			out[c.host] = e.Schedule.Trigger
			if e.Schedule.Trigger == "on_available_delay" {
				var minutes int32
				if e.Schedule.DelayMinutes != nil {
					minutes = *e.Schedule.DelayMinutes
				}
				out[c.host] += fmt.Sprint(" ", minutes)
			}
		}
		return out
	}
	automaticBefore := automatic()
	migrateTo(t, pmmigrate.Open, dbURL, 135)
	for host, was := range automaticBefore {
		if got := automatic()[host]; got != was {
			t.Errorf("%s: automatic runs were %q and are %q", host, was, got)
		}
	}
	if automaticBefore["ownauto"] != "on_available_delay 240" {
		t.Errorf("the host with its own trigger had %q", automaticBefore["ownauto"])
	}

	resolved := func(host string) (string, time.Time) {
		t.Helper()
		e, err := resolver.ForHost(ctx, host)
		if err != nil {
			t.Fatalf("%s: %v", host, err)
		}
		at, zone, err := policy.ManualStart(e.Schedule, now, org)
		switch {
		case err != nil:
			return "refused", at
		case zone != "":
			return at.In(policy.Location(&zone, org)).Format("15:04") + " " + zone, at
		case at.Equal(now):
			return "at once", at
		}
		return fmt.Sprint(int(at.Sub(now) / time.Minute)), at
	}
	old := func(host string) (string, time.Time) {
		t.Helper()
		p, err := legacy.ResolveEffectivePolicy(ctx, host)
		if err != nil {
			t.Fatalf("%s: %v", host, err)
		}
		at, meta := legacy.ComputeRunAtWithMeta(p, org)
		switch {
		case p == nil || p.PatchDelayType == "immediate":
			return "at once", at
		case p.PatchDelayType == "fixed_time":
			return at.In(policy.Location(&meta.Timezone, org)).Format("15:04") + " " + meta.Timezone, at
		}
		return fmt.Sprint(*p.DelayMinutes), at
	}

	check := func(when string) {
		t.Helper()
		for _, c := range manualCases {
			was, wasAt := old(c.host)
			got, gotAt := resolved(c.host)
			if c.legacy != "?" && was != c.legacy {
				t.Errorf("%s, %s: the old start is %s, want %s", when, c.host, was, c.legacy)
			}
			if got != c.now {
				t.Errorf("%s, %s (%s): starts %s, want %s", when, c.host, c.what, got, c.now)
			}
			if diff := gotAt.Sub(wasAt).Abs(); c.note == "" && diff > time.Minute {
				t.Errorf("%s, %s: moved by %v without a note", when, c.host, diff)
			}
			var kinds []string
			var oldStart, newStart, outcome string
			rows, err := conn.Query(ctx, `SELECT kind, old_start::TEXT, new_start::TEXT, COALESCE(outcome, '') FROM policy_upgrade_notes WHERE host_id = $1 AND kind IN ('delay_missing', 'start_changed')`, c.host)
			if err != nil {
				t.Fatal(err)
			}
			for rows.Next() {
				var k string
				if err := rows.Scan(&k, &oldStart, &newStart, &outcome); err != nil {
					t.Fatal(err)
				}
				kinds = append(kinds, k)
			}
			rows.Close()
			switch {
			case c.note == "" && len(kinds) != 0, c.note != "" && (len(kinds) != 1 || kinds[0] != c.note):
				t.Errorf("%s, %s: notes %v, want %q", when, c.host, kinds, c.note)
			case c.note != "":
				if w := startWords([]byte(newStart)); w != got {
					t.Errorf("%s, %s: the note says %s now, but it starts %s", when, c.host, w, got)
				}
				if w := startWords([]byte(oldStart)); c.legacy != "?" && w != was {
					t.Errorf("%s, %s: the note says %s before, but it was %s", when, c.host, w, was)
				}
				if (c.legacy == "?") != (outcome == "ambiguous") {
					t.Errorf("%s, %s: outcome %q", when, c.host, outcome)
				}
			}
			if when == "up" {
				note := "nothing"
				if c.note != "" {
					note = fmt.Sprintf("%s: before %s, now %s", c.note, startWords([]byte(oldStart)), startWords([]byte(newStart)))
				}
				t.Logf("CASE | %s | %s | %s | %s |", c.what, c.legacy, got, note)
			}
		}
	}
	check("up")
	assertRowsUnchanged := func(run func()) {
		t.Helper()
		read := func() (v string) {
			if err := conn.QueryRow(ctx, `SELECT (SELECT string_agg(id || xmin::TEXT, ',' ORDER BY id) FROM policies) || (SELECT string_agg(host_id || xmin::TEXT, ',' ORDER BY host_id) FROM host_policy_overrides)`).Scan(&v); err != nil {
				t.Fatal(err)
			}
			return v
		}
		before := read()
		run()
		if read() != before {
			t.Error("the second run wrote policies or overrides")
		}
	}
	assertRowsUnchanged(func() {
		m, err := pmmigrate.Open(dbURL)
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Migrate(134); err != nil && err != migrate.ErrNoChange {
			t.Fatal(err)
		}
		_, _ = m.Close()
		var left int
		if err := conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM policy_upgrade_notes WHERE kind IN ('delay_missing', 'start_changed')) + (SELECT count(*) FROM information_schema.columns WHERE table_name = 'policy_upgrade_notes' AND column_name IN ('old_start', 'new_start'))`).Scan(&left); err != nil || left != 0 {
			t.Errorf("down left %d notes or columns: %v", left, err)
		}
		migrateTo(t, pmmigrate.Open, dbURL, 135)
	})
	check("up again")
	assertValidSettings(t, conn)

	var sqlStart []byte
	if err := conn.QueryRow(ctx, `SELECT settings FROM host_policy_overrides WHERE host_id = 'pinned'`).Scan(&sqlStart); err != nil {
		t.Fatal(err)
	}
	if s, err := policy.Parse(sqlStart); err != nil || s.Schedule == nil || s.Schedule.DelayMinutes == nil || *s.Schedule.DelayMinutes != 1440 {
		t.Errorf("the pinned host's own number: %s", sqlStart)
	}
}

func TestAFreshInstallHasNoStartNotes(t *testing.T) {
	dbURL, conn := scratchDatabase(t)
	upAll(t, dbURL)
	var n int
	if err := conn.QueryRow(context.Background(), `SELECT count(*) FROM policy_upgrade_notes`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d notes, %v", n, err)
	}
}
