package vuln

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestIngestCredentialLookupFailureIsUnavailable(t *testing.T) {
	ingest := func(err error) *httptest.ResponseRecorder {
		a := &api{d: server.ModuleDeps{Hosts: store.NewHostsStore(pgtest.Failing(err))}}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/hosts/vuln-inventory", strings.NewReader("{}"))
		req.Header.Set("X-API-ID", "patchmon_x")
		req.Header.Set("X-API-KEY", "key")
		rec := httptest.NewRecorder()
		a.ingest(rec, req)
		return rec
	}
	rec := ingest(errors.New("failed to connect to `host=database`: dial tcp: connect: connection refused"))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("status = %d, Retry-After %q, want 503 with Retry-After", rec.Code, rec.Header().Get("Retry-After"))
	}
	if rec := ingest(pgx.ErrNoRows); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unknown API ID: status = %d, want 401", rec.Code)
	}
}
