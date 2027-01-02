package msp_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestAClientSeesTheNextWindowAsItSeesWindowsElsewhere(t *testing.T) {
	x := newActors(t)
	get := func(token, host string) (int, map[string]any, string) {
		rec := x.r.do(token, http.MethodGet, "/api/v1/hosts/"+host+"/next-activity", "")
		var got map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &got)
		return rec.Code, got, rec.Body.String()
	}
	x.window(false)
	x.free()
	_, staff, _ := get(x.staff, x.host)
	if staff["kind"] != "window" || staff["policy_name"] == nil {
		t.Fatalf("staff: %v", staff)
	}
	code, got, body := get(x.me, x.host)
	if code != http.StatusOK || got["kind"] != "window" || got["starts_at"] != staff["starts_at"] || got["ends_at"] != staff["ends_at"] ||
		strings.Contains(body, "policy_name") || strings.Contains(body, "timezone") {
		t.Errorf("client that keeps to the window: %d %s", code, body)
	}
	x.r.exec(`INSERT INTO host_reboots (id, host_id, status, source, scheduled_at, created_at, updated_at) VALUES ('next-reboot', $1, 'queued', 'manual', (NOW() AT TIME ZONE 'UTC') + INTERVAL '1 second', NOW(), NOW())`, x.host)
	if _, got, body := get(x.me, x.host); got["kind"] != "window" {
		t.Errorf("a client is not told about the provider's reboot: %s", body)
	}
	x.r.exec(`DELETE FROM host_reboots WHERE id = 'next-reboot'`)
	x.outside(true)
	if code, got, body := get(x.me, x.host); code != http.StatusOK || got["kind"] != "unknown" || got["starts_at"] != nil || strings.Contains(body, "policy_name") {
		t.Errorf("client that is not told about windows: %d %s", code, body)
	}
	run := x.trigger(x.staff, x.host, "")
	for _, deadline := range []string{"1 hour", "-1 hour"} {
		x.r.exec(`UPDATE patch_runs SET status = 'pending_approval', dispatch_deadline = (NOW() AT TIME ZONE 'UTC') + $2::text::interval WHERE id = $1`, run, deadline)
		for _, outside := range []bool{true, false} {
			x.outside(outside)
			if _, got, body := get(x.me, x.host); got["kind"] != "approval" || got["run_id"] != run || got["ends_at"] != nil {
				t.Errorf("the deadline of a provider's run, %s: %s", deadline, body)
			}
		}
	}
	for _, host := range x.r.beta.hosts {
		if code, _, body := get(x.me, host); code != http.StatusNotFound {
			t.Errorf("a host of another client: %d %s", code, body)
		}
	}
}
