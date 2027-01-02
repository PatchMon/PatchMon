package handler

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/logref"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/gorilla/websocket"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func captureLogs(t *testing.T) (*syncBuffer, *slog.Logger) {
	t.Helper()
	buf := &syncBuffer{}
	log := slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	prev := slog.Default()
	slog.SetDefault(log)
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf, log
}

func TestAgentConnectionLogsNameTheHostNotTheAPIID(t *testing.T) {
	f := newEnrolFixture(t)
	_, key, secret := f.token(100, 0)
	_, out := f.enrol(key, secret, map[string]interface{}{"friendly_name": "ws-host"})
	hostID, apiID, apiKey := hostField(out, "id"), hostField(out, "api_id"), hostField(out, "api_key")

	buf, log := captureLogs(t)
	registry := agentregistry.New()
	ws := NewAgentWSHandler(f.hosts, registry, nil,
		WithOnAgentConnect(NewAgentConnectHandler(f.d, nil, nil, nil, nil, log)),
		WithOnAgentDisconnect(NewAgentDisconnectHandler(f.d, f.hosts, store.NewPatchRunsStore(f.d), registry, (*notifications.Emitter)(nil), log)))
	srv := httptest.NewServer(http.HandlerFunc(ws.ServeWS))
	defer srv.Close()
	conn, _, err := websocket.DefaultDialer.DialContext(context.Background(), "ws"+strings.TrimPrefix(srv.URL, "http"), http.Header{"X-Api-Id": {apiID}, "X-Api-Key": {apiKey}})
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(buf.String(), "agent ws disconnected") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	srv.Close()

	got := buf.String()
	if !strings.Contains(got, `msg="agent ws connected" host_id=`+hostID+" agent_ref="+logref.Agent(apiID)) ||
		!strings.Contains(got, `msg="agent ws disconnected" host_id=`+hostID) {
		t.Errorf("log does not follow the host:\n%s", got)
	}
	if strings.Contains(got, apiID) {
		t.Errorf("log carries the API ID:\n%s", got)
	}
}

func TestAgentCredentialOutageLogsAReference(t *testing.T) {
	buf, _ := captureLogs(t)
	const apiID = "patchmon_0123456789abcdef"
	rec := httptest.NewRecorder()
	if AuthenticateAgentKey(context.Background(), rec, store.NewHostsStore(pgtest.Failing(errDBDown)), apiID, "key") != nil {
		t.Fatal("authenticated during an outage")
	}
	if got := buf.String(); strings.Contains(got, apiID) || !strings.Contains(got, "agent_ref="+logref.Agent(apiID)) {
		t.Errorf("log = %s", got)
	}
}
