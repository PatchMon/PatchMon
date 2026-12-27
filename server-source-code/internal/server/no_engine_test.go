package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hibiken/asynq"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
)

// A build without ee has no engine. Even with the setting on and a workspace in the database it is a plain install.
func TestAServerWithoutTheEngineIsAPlainInstall(t *testing.T) {
	const acme = "acme.example.test"
	m := newMCPRouter(t, false, "MSP_WORKSPACES_ENABLED", "true",
		"CORS_ORIGIN", "http://example.com,https://patch.example.test,https://"+acme+",http://192.168.1.10:3000")
	ctx := context.Background()
	if _, err := m.d.Exec(ctx, `INSERT INTO msp_workspaces (id, name, address, state, database_name, password_enc, admin_username, admin_email, admin_first_name, admin_last_name, active_at)
		VALUES ('w', 'Acme', $1, 'active', 'patchmon_ws_0123456789abcdef', 'x', 'ana', 'ana@example.test', 'Ana', 'A', now())`, acme); err != nil {
		t.Fatal(err)
	}
	id, token := m.user("superadmin")
	if hostctx.ProcessMode() != hostctx.ModePlain {
		t.Fatalf("mode %v", hostctx.ProcessMode())
	}

	send := func(path, host, forwarded string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = host
		if forwarded != "" {
			req.Header.Set("X-Forwarded-Host", forwarded)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		m.h.ServeHTTP(rec, req)
		return rec
	}
	for _, path := range []string{"/health", "/api/v1/auth/profile", "/api/v1/me/context", "/api/v1/license/entitlements", "/api/v1/settings/public"} {
		want := send(path, "patch.example.test", "")
		if want.Code != http.StatusOK || strings.Contains(want.Body.String(), "workspace") {
			t.Errorf("%s: %d %s", path, want.Code, want.Body)
		}
		for _, names := range [][2]string{{acme, ""}, {"patch.example.test", acme}, {acme, "patch.example.test"}, {"192.168.1.10:3000", ""}} {
			if got := send(path, names[0], names[1]); got.Code != want.Code || got.Body.String() != want.Body.String() {
				t.Errorf("%s at %q: %d %s", path, names, got.Code, got.Body)
			}
		}
	}
	const page = "/api/v1/auth/profile"
	if rec := send(page, "other.example.test", ""); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "host_mismatch") {
		t.Errorf("a name that is not in CORS_ORIGIN: %d %s", rec.Code, rec.Body)
	}
	if rec := send(page, acme, acme); !strings.Contains(rec.Body.String(), id) {
		t.Errorf("somebody else answers: %s", rec.Body)
	}

	var ran *database.DB
	kind := hostctx.Kind(0)
	mux := queue.Mux(queue.MuxOpts{DB: m.d, RDB: m.rdb, PolicySweep: func(ctx context.Context, d *database.DB, _, _ string) error {
		ran, kind = d, hostctx.KindOf(ctx)
		return nil
	}})
	for _, host := range []string{"", "patch.example.test", acme} {
		ran = nil
		task, err := queue.NewPolicySchedulerHostTask(host, "h1")
		if err != nil {
			t.Fatal(err)
		}
		if err := mux.ProcessTask(ctx, asynq.NewTask(task.Type(), task.Payload())); err != nil || ran != m.d || kind != hostctx.KindPlain {
			t.Errorf("a job of %q: %v, main's database %v, %v", host, err, ran == m.d, kind)
		}
	}
}
