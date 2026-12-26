package commands

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestDiesWithService(t *testing.T) {
	const ok = "MainPID=42\nKillMode=control-group\nSendSIGKILL=yes\n"
	for name, tc := range map[string]struct {
		show string
		pid  int
		want bool
	}{
		"the service's main process":       {ok, 42, true},
		"another process, started by hand": {ok, 43, false},
		"children are left alone":          {"MainPID=42\nKillMode=process\nSendSIGKILL=yes\n", 42, false},
		"children may ignore the signal":   {"MainPID=42\nKillMode=control-group\nSendSIGKILL=no\n", 42, false},
		"unit not loaded":                  {"MainPID=0\nKillMode=control-group\nSendSIGKILL=yes\n", 42, false},
		"no answer":                        {"", 42, false},
	} {
		if got := diesWithService(tc.show, tc.pid); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

func TestConnectNamesTheActiveRunsOnlyWhereTheAgentCanVouchForThem(t *testing.T) {
	fakeOutputServer(t)
	seen := make(chan []string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Header.Values(activeRunsHeader)
		if conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil); err == nil {
			_ = conn.Close()
		}
	}))
	t.Cleanup(srv.Close)
	cfgManager.GetConfig().PatchmonServer = srv.URL
	prev := childrenDieWithAgent
	t.Cleanup(func() { childrenDieWithAgent = prev })
	header := func(vouch bool) []string {
		t.Helper()
		childrenDieWithAgent = func() bool { return vouch }
		backoff := time.Millisecond
		_, _ = connectOnce(make(chan wsMsg, 1), &backoff)
		select {
		case v := <-seen:
			return v
		case <-time.After(10 * time.Second):
			t.Fatal("the agent did not connect")
			return nil
		}
	}

	if got := header(true); len(got) != 1 || got[0] != "none" {
		t.Fatalf("idle agent: %q, want none", got)
	}
	other := "22222222-2222-4222-8222-222222222222"
	for _, id := range []string{other, testRunID} {
		activeRunIDs.Store(id, struct{}{})
		t.Cleanup(func() { activeRunIDs.Delete(id) })
	}
	if got := header(true); len(got) != 1 || got[0] != testRunID+","+other {
		t.Fatalf("two active runs: %q", got)
	}
	if got := header(false); len(got) != 0 {
		t.Fatalf("an agent whose children may outlive it sent %q", got)
	}
}
