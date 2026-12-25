package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

func TestASecondStatusRefreshIsAnsweredAsInProgress(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	hosts := store.NewHostsStore(d)
	client := asynq.NewClient(asynq.RedisClientOpt{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = client.Close() })
	h := &HostsHandler{hosts: hosts, queueClient: client}

	host := newPendingHost("refresh-"+uuid.NewString()[:8], "pending-"+uuid.NewString(), "patchmon_"+uuid.NewString()[:16], "hash")
	host.ID = uuid.NewString()
	if err := hosts.Create(ctx, host); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(ctx, `DELETE FROM hosts WHERE id = $1`, host.ID) })

	call := func(fn http.HandlerFunc) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("hostId", host.ID)
		rec := httptest.NewRecorder()
		fn(rec, req.WithContext(context.WithValue(ctx, chi.RouteCtxKey, rctx)))
		return rec
	}
	if rec := call(h.RefreshIntegrationStatus); rec.Code != http.StatusOK {
		t.Fatalf("first refresh: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(h.RefreshIntegrationStatus); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "already in progress") {
		t.Errorf("second refresh: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(h.RequestComplianceStatus); rec.Code != http.StatusOK {
		t.Errorf("compliance status request while one is queued: %d %s", rec.Code, rec.Body.String())
	}
}
