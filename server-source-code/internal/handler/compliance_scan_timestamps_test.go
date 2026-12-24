package handler

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
)

func TestComplianceScanTimesCarryAZone(t *testing.T) {
	f := newPoliciesFixture(t)
	hostID, profileID := uuid.NewString(), uuid.NewString()
	f.host(hostID)
	started := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	completed := started.Add(30 * time.Second)
	f.exec(`INSERT INTO compliance_profiles (id, name, type, updated_at) VALUES ($1, 'CIS', 'openscap', NOW())`, profileID)
	f.exec(`INSERT INTO compliance_scans (host_id, profile_id, started_at, completed_at, status, score, updated_at) VALUES ($1, $2, $3, $4, 'completed', 90, NOW())`,
		hostID, profileID, started, completed)

	h := &ComplianceHandler{complianceStore: store.NewComplianceStore(f.d)}
	get := func(name string, fn http.HandlerFunc) any {
		t.Helper()
		rec := f.do(fn, http.MethodGet, "/", "", "hostId", hostID)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
		var out any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	first := func(name string, v any) map[string]any {
		t.Helper()
		rows, _ := v.([]any)
		if len(rows) != 1 {
			t.Fatalf("%s: %d rows, want 1", name, len(rows))
		}
		return rows[0].(map[string]any)
	}
	check := func(name string, row map[string]any, want map[string]time.Time) {
		t.Helper()
		for field, at := range want {
			s, _ := row[field].(string)
			got, err := time.Parse(time.RFC3339, s)
			if err != nil {
				t.Errorf("%s: %s = %q has no zone: %v", name, field, s, err)
			} else if !got.Equal(at) {
				t.Errorf("%s: %s = %v, want %v", name, field, got, at)
			}
		}
	}

	both := map[string]time.Time{"started_at": started, "completed_at": completed}
	done := map[string]time.Time{"completed_at": completed}
	check("history", first("history", get("history", h.GetScanHistory).(map[string]any)["scans"]), both)
	check("host scans", first("host scans", get("host scans", h.GetHostScans).(map[string]any)["scans"]), both)
	check("latest", get("latest", h.GetLatestScan).(map[string]any), both)
	check("trends", first("trends", get("trends", h.GetTrends)), done)
	check("latest by type", get("latest by type", h.GetLatestScansByType).(map[string]any)["openscap"].(map[string]any), done)

	f.exec(`UPDATE compliance_scans SET status = 'running', completed_at = NULL`)
	row := first("running", get("running", h.GetHostScans).(map[string]any)["scans"])
	if v, ok := row["completed_at"]; !ok || v != nil {
		t.Errorf("running scan completed_at = %v, want null", v)
	}
}
