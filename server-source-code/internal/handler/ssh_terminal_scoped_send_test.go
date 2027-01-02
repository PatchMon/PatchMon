package handler

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/sshproxy"
	"github.com/gorilla/websocket"
)

func TestTerminalProxyStopsSendingWhenTheAgentLeavesItsScope(t *testing.T) {
	const scope = "here.example.test"
	reg := agentregistry.New()
	h := &SshTerminalWSHandler{
		registry:   reg,
		proxySess:  sshproxy.NewSessions(),
		log:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		pongWait:   5 * time.Second,
		pingPeriod: time.Second,
	}
	agent := connectRecordingAgent(t, reg, "api-1", scope)

	upgrader := websocket.Upgrader{}
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		h.handleConnection(r.Context(), conn, &models.Host{ID: "host", ApiID: "api-1"}, &models.User{}, scope)
		close(done)
	}))
	t.Cleanup(srv.Close)
	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	write := func(msg map[string]any) {
		t.Helper()
		if err := client.WriteJSON(msg); err != nil {
			t.Fatal(err)
		}
	}

	write(map[string]any{"type": "connect", "connection_mode": "proxy", "proxy_host": "localhost", "username": "root"})
	if msg, ok := agentReceived(agent, 2*time.Second); !ok || msg != "ssh_proxy" {
		t.Fatalf("agent in this scope got %v", msg)
	}
	write(map[string]any{"type": "input", "data": "ls\n"})
	if msg, ok := agentReceived(agent, 2*time.Second); !ok || msg != "ssh_proxy_input" {
		t.Fatalf("agent in this scope got %v", msg)
	}
	write(map[string]any{"type": "resize", "cols": 100, "rows": 30})
	if msg, ok := agentReceived(agent, 2*time.Second); !ok || msg != "ssh_proxy_resize" {
		t.Fatalf("agent in this scope got %v", msg)
	}

	replacement := connectRecordingAgent(t, reg, "api-1", otherScope)
	write(map[string]any{"type": "input", "data": "secret\n"})
	_ = client.SetReadDeadline(time.Now().Add(5 * time.Second))
	var reply map[string]string
	if err := client.ReadJSON(&reply); err != nil {
		t.Fatal(err)
	}
	if reply["type"] != "closed" {
		t.Fatalf("the terminal was told %v", reply)
	}
	write(map[string]any{"type": "input", "data": "more\n"})
	write(map[string]any{"type": "resize", "cols": 90, "rows": 20})
	write(map[string]any{"type": "disconnect"})
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the terminal connection did not end")
	}
	if msg, ok := agentReceived(replacement, 200*time.Millisecond); ok {
		t.Fatalf("the connection of another scope was sent %v", msg)
	}
	if msg, ok := agentReceived(agent, 50*time.Millisecond); ok {
		t.Fatalf("the replaced connection was sent %v", msg)
	}
}
