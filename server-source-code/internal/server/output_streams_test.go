package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

func TestModulesCanCloseAUsersOutputStreams(t *testing.T) {
	saved := moduleRoutes
	t.Cleanup(func() { moduleRoutes = saved })
	var deps *ModuleDeps
	RegisterModuleRoutes(ModuleRoutes{User: func(_ chi.Router, d ModuleDeps) { deps = &d }})
	r := newSignInRig(t, signInRigOptions{link: "off"})
	id := r.account(account{name: "watcher", role: "superadmin"})
	var signedIn struct{ Token string }
	if rec := r.browser("d").login("watcher", pathsPassword); json.Unmarshal(rec.Body.Bytes(), &signedIn) != nil || signedIn.Token == "" {
		t.Fatalf("login: %d %s", rec.Code, rec.Body)
	}
	run := uuid.NewString()
	r.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ('h', 'h', 'linux', '1', NOW(), 'h', 'h')`)
	r.exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, updated_at) VALUES ($1, 'h', $1, 'patch_all', 'running', NOW())`, run)
	srv := httptest.NewServer(r.h)
	t.Cleanup(srv.Close)
	conn, res, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/v1/patching/runs/"+run+"/stream", http.Header{"Authorization": {"Bearer " + signedIn.Token}})
	if err != nil {
		t.Fatalf("%v %+v", err, res)
	}
	t.Cleanup(func() { _ = conn.Close() })
	read := func() error {
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, _, err := conn.ReadMessage()
		return err
	}
	if err := read(); err != nil {
		t.Fatalf("no snapshot: %v", err)
	}
	deps.Users.CloseLiveConnections(httptest.NewRequest(http.MethodPut, "/", nil), id)
	if err := read(); !websocket.IsCloseError(err, websocket.ClosePolicyViolation) {
		t.Errorf("%v, want the stream closed", err)
	}
}
