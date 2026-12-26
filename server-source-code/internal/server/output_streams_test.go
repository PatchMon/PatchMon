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
	read := r.watchOutput(signedIn.Token)
	deps.Users.CloseLiveConnections(httptest.NewRequest(http.MethodPut, "/", nil), id)
	if err := read(); !websocket.IsCloseError(err, websocket.ClosePolicyViolation) {
		t.Errorf("%v, want the stream closed", err)
	}
}

// watchOutput opens the output stream of a running patch run and returns how to read its next message.
func (r *signInRig) watchOutput(token string) (read func() error) {
	r.t.Helper()
	run := uuid.NewString()
	r.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ($1, $1, 'linux', '1', NOW(), $1, $1)`, run)
	r.exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, updated_at) VALUES ($1, $1, $1, 'patch_all', 'running', NOW())`, run)
	srv := httptest.NewServer(r.h)
	r.t.Cleanup(srv.Close)
	conn, res, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/v1/patching/runs/"+run+"/stream", http.Header{"Authorization": {"Bearer " + token}})
	if err != nil {
		r.t.Fatalf("%v %+v", err, res)
	}
	r.t.Cleanup(func() { _ = conn.Close() })
	read = func() error {
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, _, err := conn.ReadMessage()
		return err
	}
	if err := read(); err != nil {
		r.t.Fatalf("no snapshot: %v", err)
	}
	return read
}

func TestTheUsersPageClosesAUsersOutputStreams(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{link: "off"})
	r.account(account{name: "boss", role: "superadmin"})
	boss := r.browser("b")
	boss.login("boss", pathsPassword)
	for name, tc := range map[string]struct {
		method, path string
		body         any
	}{
		"switched off":   {http.MethodPut, "", map[string]any{"is_active": false}},
		"role changed":   {http.MethodPut, "", map[string]any{"role": "readonly"}},
		"deleted":        {http.MethodDelete, "", nil},
		"SSO unlinked":   {http.MethodPost, "/unlink-oidc", nil},
		"password reset": {http.MethodPost, "/reset-password", map[string]any{"newPassword": pathsPassword + "x"}},
	} {
		user := strings.ReplaceAll(name, " ", "-")
		id := r.account(account{name: user, role: "admin", sso: "sub-" + user})
		read := r.watchOutput(jsonField(t, r.browser("d-"+user).login(user, pathsPassword), "token"))
		if rec := boss.do(tc.method, "/api/v1/auth/admin/users/"+id+tc.path, tc.body); rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
		if err := read(); !websocket.IsCloseError(err, websocket.ClosePolicyViolation) {
			t.Errorf("%s: %v, want the stream closed", name, err)
		}
	}
}
