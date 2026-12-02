package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
)

// Browsers read a timestamp without a zone as local time, so every scan
// endpoint must send an explicit UTC offset.
func TestComplianceTimestampsCarryUTCOffset(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	hosts := store.NewHostsStore(d)
	h := &ComplianceHandler{hostsStore: hosts, complianceStore: store.NewComplianceStore(d)}

	host := newPendingHost("key-"+uuid.NewString()[:8], "pending-"+uuid.NewString(), "patchmon_"+uuid.NewString()[:16], "hash")
	host.ID = uuid.NewString()
	if err := hosts.Create(ctx, host); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(ctx, `DELETE FROM hosts WHERE id = $1`, host.ID) })
	profileID := uuid.NewString()
	if _, err := d.Exec(ctx, `INSERT INTO compliance_profiles (id, name, type, updated_at) VALUES ($1, $1, 'openscap', now())`, profileID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(ctx, `DELETE FROM compliance_profiles WHERE id = $1`, profileID) })
	if _, err := d.Exec(ctx, `INSERT INTO compliance_scans (id, host_id, profile_id, started_at, completed_at, status, score, updated_at)
		VALUES ($1, $2, $3, date_trunc('second', now() at time zone 'utc'), date_trunc('second', now() at time zone 'utc'), 'completed', 50, now())`,
		uuid.NewString(), host.ID, profileID); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name    string
		handler http.HandlerFunc
		fields  []string
	}{
		{"history", h.GetScanHistory, []string{"started_at", "completed_at"}},
		{"host scans", h.GetHostScans, []string{"started_at", "completed_at"}},
		{"latest", h.GetLatestScan, []string{"started_at", "completed_at"}},
		{"trends", h.GetTrends, []string{"completed_at"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.handler(rec, withHostIDParam(httptest.NewRequest(http.MethodGet, "/?host_id="+host.ID, nil), host.ID))
			body := rec.Body.String()
			for _, f := range tc.fields {
				_, after, ok := strings.Cut(body, `"`+f+`":"`)
				value, _, _ := strings.Cut(after, `"`)
				if !ok || !strings.HasSuffix(value, "Z") {
					t.Errorf("%s = %q, want a UTC timestamp (status %d, body %.300s)", f, value, rec.Code, body)
				}
			}
		})
	}
}
