package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/google/uuid"
)

func timingPolicy(t *testing.T, d *database.DB, name string, priority int, schedule string) string {
	t.Helper()
	id := uuid.NewString()
	clarityExec(t, d, `INSERT INTO policies (id, name, priority, settings) VALUES ($1, $2, $3, jsonb_build_object('version', 1, 'schedule', $4::jsonb))`, id, name, priority, schedule)
	return id
}

func timingAssign(t *testing.T, d *database.DB, policyID, targetType, targetID string) {
	t.Helper()
	clarityExec(t, d, `INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ($1, $2, $3)`, policyID, targetType, targetID)
}

func timingGroup(t *testing.T, d *database.DB, hosts ...string) string {
	t.Helper()
	id := uuid.NewString()
	clarityExec(t, d, `INSERT INTO host_groups (id, name, updated_at) VALUES ($1, $1, NOW())`, id)
	for _, h := range hosts {
		clarityExec(t, d, `INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ($1, $2, $3)`, uuid.NewString(), h, id)
	}
	return id
}

func timingLegacy(t *testing.T, d *database.DB, hostID string, minutes int) {
	t.Helper()
	id := uuid.NewString()
	clarityExec(t, d, `INSERT INTO patch_policies (id, name, patch_delay_type, delay_minutes, updated_at) VALUES ($1, 'Legacy', 'delayed', $2, NOW())`, id, minutes)
	clarityExec(t, d, `INSERT INTO patch_policy_assignments (id, patch_policy_id, target_type, target_id, updated_at) VALUES ($1, $2, 'host', $3, NOW())`, uuid.NewString(), id, hostID)
}

func nextWall(hour int, zone string) time.Time {
	loc, err := time.LoadLocation(zone)
	if err != nil {
		panic(err)
	}
	now := time.Now().In(loc)
	at := time.Date(now.Year(), now.Month(), now.Day(), hour, 0, 0, 0, loc)
	if !at.After(now) {
		at = time.Date(now.Year(), now.Month(), now.Day()+1, hour, 0, 0, 0, loc)
	}
	return at
}

func near(got, want time.Time) bool {
	d := got.Sub(want)
	return d > -20*time.Second && d < 20*time.Second
}

type storedTiming struct {
	columnID, name, snapshotID, delayType, zone, source *string
	scheduledAt                                         *time.Time
}

func timingOf(t *testing.T, d *database.DB, runID string) storedTiming {
	t.Helper()
	var s storedTiming
	if err := d.RawQueryRow(context.Background(), `SELECT policy_id, policy_name, policy_snapshot ->> 'policy_id', policy_snapshot ->> 'patch_delay_type',
		policy_snapshot ->> 'schedule_timezone', policy_snapshot -> 'timing_source' ->> 'kind', scheduled_at FROM patch_runs WHERE id = $1`, runID).
		Scan(&s.columnID, &s.name, &s.snapshotID, &s.delayType, &s.zone, &s.source, &s.scheduledAt); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestManualRunTimingFollowsTheHostPolicy(t *testing.T) {
	alice, bob := uuid.NewString(), uuid.NewString()
	d := fourEyesDB(t, false, alice, bob)
	f := newFourEyesFixture(t, d)
	asAlice := clarityCaller{t: t, d: d, role: "superadmin", user: alice}
	host := func() string { return insertBulkTestHost(t, d, "apt") }
	after := func(minutes int) func() time.Time {
		return func() time.Time { return time.Now().Add(time.Duration(minutes) * time.Minute) }
	}
	const (
		delayed120 = `{"patch_delay_type":"delayed","delay_minutes":120}`
		delayed45  = `{"patch_delay_type":"delayed","delay_minutes":45}`
	)

	type want struct {
		policyID, policyName, delayType, source, zone string
		at                                            func() time.Time
	}
	cases := []struct {
		name  string
		setup func(h string) want
	}{
		{"no policy", func(string) want {
			return want{"policy-default", "Default", "immediate", "default", "", nil}
		}},
		{"assigned to the host", func(h string) want {
			p := timingPolicy(t, d, "Two hours", 500, delayed120)
			timingAssign(t, d, p, "host", h)
			return want{p, "Two hours", "delayed", "host", "", after(120)}
		}},
		{"assigned to a group, fixed time in the policy's zone", func(h string) want {
			p := timingPolicy(t, d, "Tokyo night", 500, `{"patch_delay_type":"fixed_time","fixed_time_utc":"03:00","timezone":"Asia/Tokyo"}`)
			timingAssign(t, d, p, "group", timingGroup(t, d, h))
			return want{p, "Tokyo night", "fixed_time", "group", "Asia/Tokyo", func() time.Time { return nextWall(3, "Asia/Tokyo") }}
		}},
		{"several groups, lowest priority number wins", func(h string) want {
			late := timingPolicy(t, d, "Late", 400, delayed120)
			first := timingPolicy(t, d, "First", 300, delayed45)
			timingAssign(t, d, late, "group", timingGroup(t, d, h))
			timingAssign(t, d, first, "group", timingGroup(t, d, h))
			return want{first, "First", "delayed", "group", "", after(45)}
		}},
		{"timing pinned on the host over its group", func(h string) want {
			p := timingPolicy(t, d, "Pinned group", 500, delayed120)
			timingAssign(t, d, p, "group", timingGroup(t, d, h))
			clarityExec(t, d, `INSERT INTO host_policy_overrides (host_id, settings) VALUES ($1, '{"version":1,"schedule":{"patch_delay_type":"immediate","trigger":"manual"}}')`, h)
			return want{p, "Pinned group", "immediate", "host", "", nil}
		}},
		{"a legacy patch policy no longer decides", func(h string) want {
			timingLegacy(t, d, h, 600)
			p := timingPolicy(t, d, "Shortened", 500, delayed45)
			timingAssign(t, d, p, "host", h)
			return want{p, "Shortened", "delayed", "host", "", after(45)}
		}},
		{"an automatic window does not hold a manual run", func(h string) want {
			p := timingPolicy(t, d, "Weekly", 500, `{"trigger":"recurring","recurrence":"weekly","weekdays":[0],"window_start":"02:00"}`)
			timingAssign(t, d, p, "host", h)
			return want{p, "Weekly", "immediate", "default", "", nil}
		}},
		{"an on-available delay does not hold a manual run", func(h string) want {
			p := timingPolicy(t, d, "On available", 500, `{"trigger":"on_available_delay","delay_minutes":240}`)
			timingAssign(t, d, p, "host", h)
			return want{p, "On available", "immediate", "default", "", nil}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := host()
			w := tc.setup(h)
			at := time.Now
			if w.at != nil {
				at = w.at
			}
			checkTime := func(where string, iso any) {
				t.Helper()
				got, err := time.Parse(time.RFC3339, fmt.Sprint(iso))
				if err != nil || !near(got, at()) {
					t.Errorf("%s starts at %v, want %v", where, iso, at().UTC())
				}
			}
			checkRun := func(where, id string, scheduled bool) {
				t.Helper()
				got := timingOf(t, d, id)
				if got.columnID != nil || stringPtrValue(got.name) != w.policyName || stringPtrValue(got.snapshotID) != w.policyID ||
					stringPtrValue(got.delayType) != w.delayType || stringPtrValue(got.zone) != w.zone || stringPtrValue(got.source) != w.source {
					b, _ := json.Marshal([]*string{got.columnID, got.name, got.snapshotID, got.delayType, got.zone, got.source})
					t.Errorf("%s recorded %s, want %+v", where, b, w)
				}
				if scheduled != (got.scheduledAt != nil) || scheduled && !near(*got.scheduledAt, at()) {
					t.Errorf("%s scheduled at %v, want %v (%v)", where, got.scheduledAt, at().UTC(), scheduled)
				}
				if out := asAlice.getRun(f.h, id); out["policy_id"] != w.policyID {
					t.Errorf("%s: policy_id in the API is %v, want %s", where, out["policy_id"], w.policyID)
				}
				var atOnce bool
				if err := d.RawQueryRow(context.Background(), `SELECT COALESCE(policy_snapshot->>'started_at_once', 'false')::boolean FROM patch_runs WHERE id = $1`, id).Scan(&atOnce); err != nil || atOnce != strings.Contains(where, "immediate") {
					t.Errorf("%s: started_at_once = %v, %v", where, atOnce, err)
				}
				clarityExec(t, d, `UPDATE patch_runs SET status = 'cancelled' WHERE host_id = $1`, h)
			}

			_, preview := asAlice.call(f.h.PreviewRun, http.MethodGet, "/patching/preview-run?host_id="+h, nil, "")
			checkTime("preview", preview["run_at_iso"])
			if src, _ := preview["timing_source"].(map[string]any); preview["policy_id"] != w.policyID || preview["policy_name"] != w.policyName || preview["patch_delay_type"] != w.delayType || src["kind"] != w.source {
				t.Errorf("preview = %v", preview)
			}
			_, pre := asAlice.call(f.h.Preflight, http.MethodGet, "/patching/preflight?host_id="+h, nil, "")
			s, _ := pre["schedule"].(map[string]any)
			checkTime("preflight", s["run_at"])
			if src, _ := s["timing_source"].(map[string]any); s["delayed"] != (w.at != nil) || s["policy_id"] != w.policyID || s["policy_name"] != w.policyName || s["patch_delay_type"] != w.delayType || src["kind"] != w.source {
				t.Errorf("preflight schedule = %v", s)
			}

			trigger := func(body string) string {
				t.Helper()
				code, out := asAlice.call(f.h.Trigger, http.MethodPost, "/patching/trigger", nil, body)
				id, _ := out["patch_run_id"].(string)
				if code != http.StatusOK || id == "" {
					t.Fatalf("trigger: %d %v", code, out)
				}
				return id
			}
			checkRun("trigger", trigger(`{"host_id":"`+h+`","patch_type":"patch_all"}`), w.at != nil)
			checkRun("immediate trigger", trigger(`{"host_id":"`+h+`","patch_type":"patch_all","schedule_override":"immediate"}`), false)

			code, bulk := asAlice.call(f.h.TriggerBulk, http.MethodPost, "/patching/trigger/bulk", nil, `{"host_ids":["`+h+`"],"patch_type":"patch_all"}`)
			created, _ := bulk["created"].([]any)
			if code != http.StatusOK || len(created) != 1 {
				t.Fatalf("bulk: %d %v", code, bulk)
			}
			checkRun("bulk", created[0].(map[string]any)["patch_run_id"].(string), w.at != nil)

			for body, scheduled := range map[string]bool{`{}`: w.at != nil, `{"schedule_override":"immediate"}`: false} {
				pending := clarityRun(t, d, h, "patch_all", "pending_approval", &alice, false, nil)
				code, raw := approveWith(f.h, d, pending, bob, body)
				var out map[string]any
				_ = json.Unmarshal([]byte(raw), &out)
				id, _ := out["patch_run_id"].(string)
				if code != http.StatusOK || id == "" {
					t.Fatalf("approve %s: %d %s", body, code, raw)
				}
				checkRun("approve "+body, id, scheduled)
			}

			failed := clarityRun(t, d, h, "patch_all", "failed", &alice, false, nil)
			code, out := asAlice.call(f.h.RetryRun, http.MethodPost, "/patching/runs/"+failed+"/retry", map[string]string{"id": failed}, "")
			id, _ := out["patch_run_id"].(string)
			if code != http.StatusOK || id == "" {
				t.Fatalf("retry: %d %v", code, out)
			}
			checkRun("retry", id, w.at != nil)
		})
	}
}

func TestAnUnreadableHostPolicyStartsNothing(t *testing.T) {
	alice := uuid.NewString()
	d := fourEyesDB(t, false, alice)
	f := newFourEyesFixture(t, d)
	asAlice := clarityCaller{t: t, d: d, role: "superadmin", user: alice}
	h := insertBulkTestHost(t, d, "apt")
	timingAssign(t, d, timingPolicy(t, d, "Broken", 500, `{"delay_minutes":"soon"}`), "host", h)
	if code, out := asAlice.call(f.h.PreviewRun, http.MethodGet, "/patching/preview-run?host_id="+h, nil, ""); code != http.StatusInternalServerError {
		t.Errorf("preview: %d %v", code, out)
	}
	if code, out := asAlice.call(f.h.Trigger, http.MethodPost, "/patching/trigger", nil, `{"host_id":"`+h+`","patch_type":"patch_all"}`); code != http.StatusInternalServerError {
		t.Errorf("trigger: %d %v", code, out)
	}
	if n := countRuns(t, d, h); n != 0 {
		t.Errorf("%d runs were created", n)
	}
}

func TestADelayWithoutItsNumberStartsNothingUnlessToldTo(t *testing.T) {
	alice, bob := uuid.NewString(), uuid.NewString()
	d := fourEyesDB(t, false, alice, bob)
	f := newFourEyesFixture(t, d)
	asAlice := clarityCaller{t: t, d: d, role: "superadmin", user: alice}
	h := insertBulkTestHost(t, d, "apt")
	timingAssign(t, d, timingPolicy(t, d, "Lost delay", 500, `{"patch_delay_type":"delayed"}`), "host", h)
	refused := func(where string, code int, out map[string]any) {
		t.Helper()
		if msg, _ := out["error"].(string); code != http.StatusConflict || out["code"] != manualStartUnset || !strings.Contains(msg, "Lost delay") || !strings.Contains(msg, "no number of minutes") {
			t.Errorf("%s: %d %v", where, code, out)
		}
	}

	_, preview := asAlice.call(f.h.PreviewRun, http.MethodGet, "/patching/preview-run?host_id="+h, nil, "")
	if msg, _ := preview["timing_error"].(string); preview["run_at_iso"] != nil || !strings.Contains(msg, "no number of minutes") {
		t.Errorf("preview = %v", preview)
	}
	_, pre := asAlice.call(f.h.Preflight, http.MethodGet, "/patching/preflight?host_id="+h, nil, "")
	if s, _ := pre["schedule"].(map[string]any); s["run_at"] != nil || s["timing_error"] == nil {
		t.Errorf("preflight = %v", pre["schedule"])
	}

	code, out := asAlice.call(f.h.Trigger, http.MethodPost, "/patching/trigger", nil, `{"host_id":"`+h+`","patch_type":"patch_all"}`)
	refused("trigger", code, out)
	code, out = asAlice.call(f.h.TriggerBulk, http.MethodPost, "/patching/trigger/bulk", nil, `{"host_ids":["`+h+`"],"patch_type":"patch_all"}`)
	if skipped, _ := out["skipped"].([]any); code != http.StatusOK || len(skipped) != 1 || !strings.Contains(fmt.Sprint(skipped[0]), "no number of minutes") {
		t.Errorf("bulk: %d %v", code, out)
	}
	if n := countRuns(t, d, h); n != 0 {
		t.Fatalf("%d runs were created", n)
	}

	pending := clarityRun(t, d, h, "patch_all", "pending_approval", &alice, false, nil)
	code, raw := approveWith(f.h, d, pending, bob, `{}`)
	out = nil
	_ = json.Unmarshal([]byte(raw), &out)
	refused("approve", code, out)
	if code, raw := approveWith(f.h, d, pending, bob, `{"schedule_override":"immediate"}`); code != http.StatusOK {
		t.Errorf("immediate approval: %d %s", code, raw)
	}
	clarityExec(t, d, `UPDATE patch_runs SET status = 'cancelled' WHERE host_id = $1`, h)
	if code, out := asAlice.call(f.h.Trigger, http.MethodPost, "/patching/trigger", nil, `{"host_id":"`+h+`","patch_type":"patch_all","schedule_override":"immediate"}`); code != http.StatusOK {
		t.Errorf("immediate trigger: %d %v", code, out)
	}

	failed := clarityRun(t, d, h, "patch_all", "failed", &alice, false, nil)
	clarityExec(t, d, `UPDATE patch_runs SET status = 'cancelled' WHERE host_id = $1 AND id <> $2`, h, failed)
	retry := func(body string) (int, map[string]any) {
		return asAlice.call(f.h.RetryRun, http.MethodPost, "/patching/runs/"+failed+"/retry", map[string]string{"id": failed}, body)
	}
	code, out = retry("")
	refused("retry", code, out)
	if code, out := retry(`{"schedule_override":"immediate"}`); code != http.StatusOK {
		t.Errorf("immediate retry: %d %v", code, out)
	}
}

func TestADelayTakesItsNumberFromItsOwnLayer(t *testing.T) {
	alice := uuid.NewString()
	d := fourEyesDB(t, false, alice)
	f := newFourEyesFixture(t, d)
	asAlice := clarityCaller{t: t, d: d, role: "superadmin", user: alice}
	clarityExec(t, d, `UPDATE policies SET settings = jsonb_set(settings, '{schedule,delay_minutes}', '30') WHERE is_default`)
	policyHost, overrideHost, ownNumber := insertBulkTestHost(t, d, "apt"), insertBulkTestHost(t, d, "apt"), insertBulkTestHost(t, d, "apt")
	timingAssign(t, d, timingPolicy(t, d, "No number", 500, `{"patch_delay_type":"delayed"}`), "host", policyHost)
	complete := timingPolicy(t, d, "Complete", 500, `{"patch_delay_type":"delayed","delay_minutes":30}`)
	timingAssign(t, d, complete, "host", overrideHost)
	timingAssign(t, d, complete, "host", ownNumber)
	clarityExec(t, d, `INSERT INTO host_policy_overrides (host_id, settings) VALUES ($1, '{"version":1,"schedule":{"patch_delay_type":"delayed"}}'), ($2, '{"version":1,"schedule":{"delay_minutes":90}}')`, overrideHost, ownNumber)
	for _, h := range []string{policyHost, overrideHost} {
		if code, out := asAlice.call(f.h.Trigger, http.MethodPost, "/patching/trigger", nil, `{"host_id":"`+h+`","patch_type":"patch_all"}`); code != http.StatusConflict || out["code"] != manualStartUnset {
			t.Errorf("trigger: %d %v", code, out)
		}
	}
	if _, out := asAlice.call(f.h.PreviewRun, http.MethodGet, "/patching/preview-run?host_id="+ownNumber, nil, ""); fmt.Sprint(out["run_at_iso"]) > time.Now().UTC().Add(31*time.Minute).Format(time.RFC3339) || out["timing_error"] != nil {
		t.Errorf("a number in the override alone is for its trigger, the policy's 30 minutes stay: %v", out)
	}
}

func TestPreviewOfARunToApproveUsesWhatTheApprovalWillUse(t *testing.T) {
	alice, bob := uuid.NewString(), uuid.NewString()
	d := fourEyesDB(t, false, alice, bob)
	f := newFourEyesFixture(t, d)
	asBob := clarityCaller{t: t, d: d, role: "superadmin", user: bob}
	h, other := insertBulkTestHost(t, d, "apt"), insertBulkTestHost(t, d, "apt")
	timingAssign(t, d, timingPolicy(t, d, "Two hours", 500, `{"patch_delay_type":"delayed","delay_minutes":120}`), "host", h)
	run := clarityRun(t, d, h, "patch_all", "pending_approval", nil, false, nil)
	preview := func(host, runID string) (int, map[string]any) {
		return asBob.call(f.h.PreviewRun, http.MethodGet, "/patching/preview-run?host_id="+host+"&run_id="+runID, nil, "")
	}
	at := func(out map[string]any) time.Time {
		t.Helper()
		got, err := time.Parse(time.RFC3339, fmt.Sprint(out["run_at_iso"]))
		if err != nil {
			t.Fatalf("%v: %v", out, err)
		}
		return got
	}
	if _, out := preview(h, run); !near(at(out), time.Now().Add(2*time.Hour)) {
		t.Errorf("a run a person asked for: %v", out)
	}
	clarityExec(t, d, `UPDATE patch_runs SET policy_name = 'Nightly', policy_snapshot = '{"source":"policy","policy_id":"p1","name":"Nightly","delay_minutes":15}' WHERE id = $1`, run)
	_, out := preview(h, run)
	src, _ := out["timing_source"].(map[string]any)
	if !near(at(out), time.Now().Add(15*time.Minute)) || out["patch_delay_type"] != "delayed" || out["policy_name"] != "Nightly" || src["policy_name"] != "Nightly" {
		t.Errorf("a run a policy queued: %v", out)
	}
	code, raw := approveWith(f.h, d, run, bob, `{}`)
	var approved map[string]any
	_ = json.Unmarshal([]byte(raw), &approved)
	id, _ := approved["patch_run_id"].(string)
	if code != http.StatusOK || id == "" {
		t.Fatalf("approve: %d %s", code, raw)
	}
	if got := timingOf(t, d, id); got.scheduledAt == nil || !near(*got.scheduledAt, at(out)) {
		t.Errorf("approved run scheduled at %v, previewed %v", got.scheduledAt, at(out))
	}
	for _, c := range [][2]string{{other, run}, {h, uuid.NewString()}, {h, "x"}} {
		if code, out := preview(c[0], c[1]); code != http.StatusNotFound {
			t.Errorf("preview of %v: %d %v", c, code, out)
		}
	}
}
