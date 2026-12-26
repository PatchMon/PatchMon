package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/go-chi/chi/v5"
)

func TestScheduledReportDestinationsOnSave(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := context.Background()
	var all []string
	for i := range 25 {
		id := fmt.Sprintf("dest-%02d", i)
		all = append(all, id)
		if _, err := d.Exec(ctx, `INSERT INTO notification_destinations (id, channel_type, display_name, config_encrypted, enabled, created_at, updated_at)
			VALUES ($1, 'webhook', $1, '{}', true, now(), now())`, id); err != nil {
			t.Fatal(err)
		}
	}
	stored := func(id string) (ids []string, enabled bool) {
		t.Helper()
		var raw []byte
		if err := d.RawQueryRow(ctx, `SELECT destination_ids, enabled FROM scheduled_reports WHERE id = $1`, id).Scan(&raw, &enabled); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &ids); err != nil {
			t.Fatal(err)
		}
		return ids, enabled
	}
	h := &NotificationsHandler{db: d}
	save := func(fn http.HandlerFunc, id string, body map[string]any) (int, map[string]any) {
		t.Helper()
		b, _ := json.Marshal(body)
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("id", id)
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(b)))
		rec := httptest.NewRecorder()
		fn(rec, req.WithContext(context.WithValue(ctx, chi.RouteCtxKey, rctx)))
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		return rec.Code, out
	}

	code, out := save(h.CreateScheduledReport, "", map[string]any{"name": "a", "destination_ids": append(slices.Repeat(all[:2], 20), "deleted")})
	if code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}
	if got, _ := stored(out["id"].(string)); !slices.Equal(got, all[:2]) {
		t.Errorf("stored %v, want each existing destination once", got)
	}
	if code, out := save(h.CreateScheduledReport, "", map[string]any{"name": "b", "destination_ids": all[:20]}); code != http.StatusCreated {
		t.Errorf("20 destinations: %d %v", code, out)
	}
	const refusal = "A report can be sent to at most 20 destinations. This one has 21: remove some and save again."
	if code, out := save(h.CreateScheduledReport, "", map[string]any{"name": "c", "destination_ids": all[:21]}); code != http.StatusBadRequest || out["error"] != refusal {
		t.Errorf("21 destinations: %d %v", code, out)
	}

	raw, _ := json.Marshal(all)
	if _, err := d.Exec(ctx, `INSERT INTO scheduled_reports (id, name, destination_ids) VALUES ('old', 'old', $1)`, raw); err != nil {
		t.Fatal(err)
	}
	if code, out := save(h.UpdateScheduledReport, "old", map[string]any{"name": "old", "destination_ids": all}); code != http.StatusBadRequest || !strings.Contains(fmt.Sprint(out["error"]), "This one has 25") {
		t.Errorf("saving an older report with 25: %d %v", code, out)
	}
	if code, out := save(h.UpdateScheduledReport, "old", map[string]any{"enabled": false}); code != http.StatusOK {
		t.Errorf("switching an older report off: %d %v", code, out)
	}
	if got, enabled := stored("old"); len(got) != 25 || enabled {
		t.Errorf("older report = %d destinations, enabled %v", len(got), enabled)
	}
}
