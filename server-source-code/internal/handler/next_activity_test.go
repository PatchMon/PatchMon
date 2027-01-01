package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestNextActivityPutsAnOpenRunBeforeTheWindow(t *testing.T) {
	f := newListReadFixture(t)
	h := NewNextActivityHandler(f.d, f.h)
	f.mux.Get("/hosts/{hostId}/next-activity", h.Get)
	host := uuid.NewString()
	now := time.Now().UTC().Truncate(time.Second)
	get := func() (int, nextActivity) {
		rec := httptest.NewRecorder()
		f.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/hosts/"+host+"/next-activity", nil))
		var got nextActivity
		_ = json.Unmarshal(rec.Body.Bytes(), &got)
		return rec.Code, got
	}
	if code, _ := get(); code != http.StatusNotFound {
		t.Fatalf("a missing host: %d", code)
	}
	for _, id := range []string{"%00", "%FF"} {
		rec := httptest.NewRecorder()
		f.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/hosts/"+id+"/next-activity", nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("host %s: %d", id, rec.Code)
		}
	}
	f.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key, status) VALUES ($1, 'h', 'linux', '1', NOW(), $1, $1, 'active')`, host)
	if code, got := get(); code != http.StatusOK || got.Kind != "none" {
		t.Fatalf("nothing planned: %d %+v", code, got)
	}
	open := now.Add(time.Hour)
	f.exec(`INSERT INTO policies (id, name, priority, settings) VALUES ('p', 'Production', 10, jsonb_build_object('version', 1, 'schedule', jsonb_build_object(
		'trigger', 'recurring', 'recurrence', 'daily', 'window_start', $1::text, 'window_minutes', 120, 'timezone', 'UTC', 'approval', 'approve_first')))`, open.Format("15:04"))
	f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('p', 'host', $1)`, host)
	if _, got := get(); got.Kind != "window" || got.PolicyName != "Production" || got.Timezone != "UTC" || got.NotBefore || !got.NeedsApproval ||
		*got.StartsAt != open.Truncate(time.Minute).Format(time.RFC3339) || *got.EndsAt != open.Truncate(time.Minute).Add(2*time.Hour).Format(time.RFC3339) {
		t.Errorf("window: %+v", got)
	}
	run := func(id, status string, scheduled, deadline any) {
		f.exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, scheduled_at, dispatch_deadline, created_at, updated_at) VALUES ($1, $2, $1, 'patch_all', $3, $4, $5, NOW(), NOW())`, id, host, status, scheduled, deadline)
	}
	run("old", "validated", nil, nil)
	if _, got := get(); got.Kind != "window" {
		t.Errorf("the scheduler takes no notice of a preview: %+v", got)
	}
	f.exec(`UPDATE policies SET settings = jsonb_set(settings, '{schedule,trigger}', '"manual"')`)
	if _, got := get(); got.Kind != "approval" || got.RunID != "old" {
		t.Errorf("a preview with nothing planned: %+v", got)
	}
	f.exec(`UPDATE policies SET settings = jsonb_set(settings, '{schedule}', settings->'schedule' || '{"trigger":"recurring","scope":"security"}')`)
	if _, got := get(); got.Kind != "window" || !got.SecurityOnly {
		t.Errorf("security updates only: %+v", got)
	}
	run("checking", "pending_validation", nil, nil)
	if _, got := get(); got.Kind != "validation" || got.RunID != "checking" {
		t.Errorf("a run that is being validated: %+v", got)
	}
	f.exec(`DELETE FROM patch_runs WHERE id = 'checking'`)
	run("later", "scheduled", now.Add(5*time.Hour), nil)
	if _, got := get(); got.Kind != "run" || got.RunID != "later" || *got.StartsAt != now.Add(5*time.Hour).Format(time.RFC3339) || got.NotBefore {
		t.Errorf("the scheduler skips a host with an open run, so the run comes next: %+v", got)
	}
	f.exec(`INSERT INTO coordination_rules (id, name, kind, limit_count, reboots_only, enabled) VALUES ('r', 'r', 'max_concurrent', 1, false, true)`)
	f.exec(`INSERT INTO coordination_rule_targets (rule_id, target_type, target_id, role) VALUES ('r', 'host', $1, 'member')`, host)
	if _, got := get(); !got.NotBefore {
		t.Errorf("a rule can hold the run: %+v", got)
	}
	f.exec(`UPDATE patch_runs SET scheduled_at = $1 WHERE id = 'later'`, now.Add(-time.Hour))
	if _, got := get(); got.Kind != "run" || got.StartsAt != nil {
		t.Errorf("a run that is due gets no time: %+v", got)
	}
	run("expired", "pending_approval", nil, now.Add(-time.Minute))
	if _, got := get(); got.RunID != "later" {
		t.Errorf("an approval that comes too late: %+v", got)
	}
	run("ask", "pending_approval", nil, now.Add(time.Hour))
	if _, got := get(); got.Kind != "approval" || got.RunID != "ask" || *got.EndsAt != now.Add(time.Hour).Format(time.RFC3339) {
		t.Errorf("approval comes first: %+v", got)
	}
}
