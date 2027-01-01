package commands

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestTheAgentSaysWhetherItRunsARequestedScan(t *testing.T) {
	f := newNoteFixture(t)
	f.restart()
	t.Cleanup(func() { requestedScans.Store(0) })
	said, ask := make(chan string, 1), true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		said <- r.Header.Get("X-Agent-Compliance-Scan")
		if ask {
			_ = conn.WriteJSON(map[string]string{"type": "compliance_scan"})
			_ = conn.WriteControl(websocket.CloseMessage, nil, time.Now().Add(time.Second))
		}
	}))
	defer srv.Close()
	cfgManager.GetConfig().PatchmonServer = srv.URL

	connect := func(out chan wsMsg, want string) {
		t.Helper()
		backoff := time.Millisecond
		if connected, err := connectOnce(out, &backoff); !connected {
			t.Fatal(err)
		}
		if got := <-said; got != want {
			t.Errorf("the agent said %q, want %q", got, want)
		}
	}
	out := make(chan wsMsg, 1)
	connect(out, "none")
	ask = false
	connect(out, "running")
	if m := <-out; m.kind != "compliance_scan" {
		t.Fatalf("got %q", m.kind)
	}
	requestedScans.Add(-1)
	connect(out, "none")
}
