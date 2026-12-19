package handler

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/jackc/pgx/v5/pgtype"
)

// compliance_scans timestamps are UTC without a zone in the database; the
// JSON must carry the zone so browsers do not read them as local time.
func TestComplianceScanTimestampsAreSentAsUTC(t *testing.T) {
	started := time.Date(2026, 12, 18, 14, 48, 57, 0, time.UTC)
	completed := started.Add(30 * time.Second)
	ts := func(t time.Time) pgtype.Timestamp { return pgtype.Timestamp{Time: t, Valid: true} }

	cases := map[string]map[string]interface{}{
		"host scans":  hostScanRow(db.ListComplianceScansByHostRow{StartedAt: ts(started), CompletedAt: ts(completed)}),
		"latest scan": latestScanResponse(&db.GetLatestComplianceScanByHostRow{StartedAt: ts(started), CompletedAt: ts(completed)}, nil),
	}
	for name, m := range cases {
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatalf("%s: marshal: %v", name, err)
		}
		var out struct {
			StartedAt   string `json:"started_at"`
			CompletedAt string `json:"completed_at"`
		}
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatalf("%s: unmarshal: %v", name, err)
		}
		for field, want := range map[string]time.Time{out.StartedAt: started, out.CompletedAt: completed} {
			got, err := time.Parse(time.RFC3339, field)
			if err != nil {
				t.Errorf("%s: %q is not RFC 3339 with a zone: %v", name, field, err)
				continue
			}
			if !got.Equal(want) {
				t.Errorf("%s: got %v, want %v", name, got, want)
			}
		}
	}

	b, err := json.Marshal(hostScanRow(db.ListComplianceScansByHostRow{StartedAt: ts(started)}))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var unset struct {
		CompletedAt *string `json:"completed_at"`
	}
	if err := json.Unmarshal(b, &unset); err != nil || unset.CompletedAt != nil {
		t.Errorf("unset completed_at = %v (err %v), want null", unset.CompletedAt, err)
	}
}
