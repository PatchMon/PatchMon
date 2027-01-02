package vuln

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
	"github.com/gorilla/websocket"
)

func connectScanAgent(t *testing.T, reg *agentregistry.Registry, apiID, scope string) <-chan string {
	t.Helper()
	got := make(chan string, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		go func() {
			defer func() { _ = conn.Close() }()
			for {
				_, data, err := conn.ReadMessage()
				if err != nil {
					return
				}
				m := map[string]string{}
				_ = json.Unmarshal(data, &m)
				got <- m["type"]
			}
		}()
	}))
	t.Cleanup(srv.Close)
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	reg.Register(apiID, false, scope, AgentCapability)
	reg.SetConnection(apiID, conn)
	return got
}

func scanAgentGot(ch <-chan string, wait time.Duration) (string, bool) {
	select {
	case m := <-ch:
		return m, true
	case <-time.After(wait):
		return "", false
	}
}

func TestScanSendsReachOnlyAConnectionInTheRequestScope(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := context.Background()
	if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key)
	    VALUES ('here', 'here', 'linux', '1', NOW(), 'api-here', 'here'), ('taken', 'taken', 'linux', '1', NOW(), 'api-taken', 'taken')`); err != nil {
		t.Fatal(err)
	}
	reg := agentregistry.New()
	here := connectScanAgent(t, reg, "api-here", "")
	// The registry names this scope for api-taken while the only socket it holds belongs to another scope.
	taken := connectScanAgent(t, reg, "api-taken", "other-context.example.com")
	reg.Register("api-taken", false, "", AgentCapability)
	if agentSkipReason(reg.Get("api-taken"), "") != "" {
		t.Fatal("the scope check is expected to pass in this state")
	}

	t.Run("manual scan", func(t *testing.T) {
		a := &api{d: server.ModuleDeps{DB: d, Registry: reg}}
		rec := httptest.NewRecorder()
		a.triggerScan(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"all":true}`)))
		var body struct {
			Queued  []map[string]any `json:"queued"`
			Skipped []map[string]any `json:"skipped"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%d %s %v", rec.Code, rec.Body.String(), err)
		}
		if len(body.Queued) != 1 || body.Queued[0]["host_id"] != "here" || len(body.Skipped) != 1 || body.Skipped[0]["reason"] != "offline" {
			t.Fatalf("queued %v skipped %v", body.Queued, body.Skipped)
		}
		if m, ok := scanAgentGot(here, 2*time.Second); !ok || m != "vuln_scan" {
			t.Fatalf("agent in this scope got %q", m)
		}
		if m, ok := scanAgentGot(taken, 200*time.Millisecond); ok {
			t.Fatalf("the connection of another scope was sent %q", m)
		}
	})

	t.Run("policy scan", func(t *testing.T) {
		if _, err := d.Exec(ctx, `DELETE FROM vuln_manual_requests`); err != nil {
			t.Fatal(err)
		}
		sent := startPolicyScans(reg, d, nil)(ctx, []string{"here", "taken"})
		if len(sent) != 1 || sent[0] != "here" {
			t.Fatalf("sent %v", sent)
		}
		if m, ok := scanAgentGot(here, 2*time.Second); !ok || m != "vuln_scan" {
			t.Fatalf("agent in this scope got %q", m)
		}
		if m, ok := scanAgentGot(taken, 200*time.Millisecond); ok {
			t.Fatalf("the connection of another scope was sent %q", m)
		}
	})
}
