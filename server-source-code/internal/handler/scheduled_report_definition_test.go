package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

func TestSavingAReportChecksItsSections(t *testing.T) {
	d := pgtest.Open(t)
	id := uuid.NewString()
	if _, err := d.Exec(context.Background(), `INSERT INTO scheduled_reports (id, name, cron_expr, definition, timezone) VALUES ($1, 'o', '0 8 * * *', '{"sections":["open_alerts","open_alerts"]}', 'UTC')`, id); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(context.Background(), `DELETE FROM scheduled_reports WHERE id = $1 OR name = 'saved-by-test'`, id)
	})
	h := NewNotificationsHandler(d, nil, nil, nil, nil, nil, nil)
	for name, save := range map[string]http.HandlerFunc{"create": h.CreateScheduledReport, "update": h.UpdateScheduledReport} {
		for body, want := range map[string]string{
			`{"name":"saved-by-test","definition":{"sections":["open_alerts","open_alerts"]}}`: "is listed more than once",
			`{"name":"saved-by-test","definition":{"sections":["x"]}}`:                         "is not a section of a report",
			`{"name":"saved-by-test","definition":{"limits":{"top_hosts":501}}}`:               "top_hosts must be at most 500",
			`{"name":"saved-by-test","definition":{"host_group_ids":"g"}}`:                     "definition.host_group_ids has a value of the wrong type",
			`{"name":"saved-by-test","definition":{"host_group_ids":{"id":"g"}}}`:              "host_group_ids",
			`{"name":"saved-by-test","definition":{"host_groups":["g"]}}`:                      "host_groups",
			`{"name":"saved-by-test"}`: "",
			`{"name":"saved-by-test","definition":{"version":1,"sections":["open_alerts"],"host_group_ids":["g"],"limits":{"top_hosts":20}}}`: "",
			`{"name":"saved-by-test","definition":{"sections":["open_alerts","hosts_offline"],"limits":{"top_hosts":500}}}`:                   "",
		} {
			rc := chi.NewRouteContext()
			rc.URLParams.Add("id", id)
			rec := httptest.NewRecorder()
			save(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)).WithContext(context.WithValue(context.Background(), chi.RouteCtxKey, rc)))
			if refused := rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), want); refused != (want != "") || (want == "" && rec.Code >= 300) {
				t.Errorf("%s %s: %d %s", name, body, rec.Code, rec.Body)
			}
		}
	}
}
