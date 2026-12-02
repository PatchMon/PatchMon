package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
)

// Bulk patching treats 404 as "host deleted" and leaves it out, so a failed
// lookup must not look like one.
func TestHostDetailSeparatesMissingFromFailed(t *testing.T) {
	d := pgtest.Open(t)
	h := &DashboardHandler{dashboard: store.NewDashboardStore(d)}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()

	for _, tc := range []struct {
		name string
		ctx  context.Context
		want int
	}{
		{"missing", context.Background(), http.StatusNotFound},
		{"lookup failed", cancelled, http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(tc.ctx)
			rec := httptest.NewRecorder()
			h.HostDetail(rec, withHostIDParam(req, uuid.NewString()))
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d (body %s)", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}
