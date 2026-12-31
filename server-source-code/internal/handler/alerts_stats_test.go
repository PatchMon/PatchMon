package handler

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestAlertStatsReadsHostID(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	if _, err := d.Exec(t.Context(), `INSERT INTO alerts (id, type, severity, title, message, metadata, created_at, updated_at) VALUES
		('mine', 'host_down', 'error', 't', 'm', '{"host_id":"h1"}', NOW(), NOW()), ('other', 'host_down', 'error', 't', 'm', '{"host_id":"h2"}', NOW(), NOW())`); err != nil {
		t.Fatal(err)
	}
	h := NewAlertsHandler(store.NewAlertsStore(d), nil, d)
	for url, want := range map[string]int{"/alerts/stats": 2, "/alerts/stats?host_id=h1": 1, "/alerts/stats?host_id=missing": 0} {
		rec := httptest.NewRecorder()
		h.GetStats(rec, httptest.NewRequestWithContext(t.Context(), "GET", url, nil))
		var body struct {
			Data map[string]int `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != 200 || body.Data["error"] != want {
			t.Errorf("%s: %d %s, want %d errors", url, rec.Code, rec.Body, want)
		}
	}
}
