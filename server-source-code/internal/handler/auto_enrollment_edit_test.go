package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestATokenIsReadAfterTheRequestBody(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	if _, err := d.Exec(ctx, `INSERT INTO auto_enrollment_tokens (id, token_name, token_key, token_secret, is_active, allowed_ip_ranges, metadata, updated_at) VALUES ('t1', 'old', 'k', 's', true, '{}', '{}', NOW())`); err != nil {
		t.Fatal(err)
	}
	h := NewAutoEnrollmentHandler(store.NewAutoEnrollmentStore(d), store.NewHostGroupsStore(d), store.NewHostsStore(d), store.NewSettingsStore(d), nil, nil, nil)
	body := &bodyAfter{Reader: strings.NewReader(`{"token_name":"new"}`), before: func() {
		if _, err := d.Exec(ctx, `SET lock_timeout = '5s'; UPDATE auto_enrollment_tokens SET is_active = false WHERE id = 't1'`); err != nil {
			t.Errorf("the row was locked before the body was read: %v", err)
		}
	}}
	rc := chi.NewRouteContext()
	rc.URLParams.Add("tokenId", "t1")
	req := httptest.NewRequest(http.MethodPatch, "/", body)
	rec := httptest.NewRecorder()
	h.Update(rec, req.WithContext(context.WithValue(ctx, chi.RouteCtxKey, rc)))
	var got string
	if err := d.RawQueryRow(ctx, `SELECT token_name||' '||is_active FROM auto_enrollment_tokens WHERE id = 't1'`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || got != "new false" {
		t.Errorf("%d %s, stored %q", rec.Code, rec.Body, got)
	}
}
