package queue

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/gorilla/websocket"
)

func setMultiContext(t *testing.T, on bool) {
	t.Helper()
	prev := multiContextEnabled
	multiContextEnabled = func() bool { return on }
	t.Cleanup(func() { multiContextEnabled = prev })
}

func connectTaskAgent(t *testing.T, reg *agentregistry.Registry, apiID, scope string) <-chan string {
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
	reg.Register(apiID, false, scope)
	reg.SetConnection(apiID, conn)
	return got
}

func taskAgentGot(ch <-chan string, wait time.Duration) (string, bool) {
	select {
	case m := <-ch:
		return m, true
	case <-time.After(wait):
		return "", false
	}
}

func TestTaskAgentScope(t *testing.T) {
	const scope = "ctx1.example.test"
	cases := []struct {
		name       string
		multi      bool
		agentScope string
		taskHost   string
		want       bool
	}{
		{"one context, proxy header on the task", false, "", "patchmon.example.test", true},
		{"one context, no header", false, "", "", true},
		{"same context", true, scope, scope, true},
		{"same context, header case and spacing", true, scope, " CTX1.Example.Test ", true},
		{"default context on both sides", true, "", "", true},
		{"task of another context", true, scope, "ctx2.example.test", false},
		{"task without a context, agent in one", true, scope, "", false},
		{"task of a context, agent in the default one", true, "", scope, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setMultiContext(t, tc.multi)
			reg := agentregistry.New()
			agent := connectTaskAgent(t, reg, "api-1", tc.agentScope)

			if got := agentInTaskScope(reg, "api-1", tc.taskHost); got != tc.want {
				t.Fatalf("agentInTaskScope = %v, want %v", got, tc.want)
			}
			jsonErr := sendJSONInTaskScope(reg, "api-1", tc.taskHost, map[string]string{"type": "json"})
			msgErr := sendMessageInTaskScope(reg, "api-1", tc.taskHost, websocket.TextMessage, []byte(`{"type":"message"}`))
			if !tc.want {
				if !errors.Is(jsonErr, agentregistry.ErrNotConnected) || !errors.Is(msgErr, agentregistry.ErrNotConnected) {
					t.Fatalf("want ErrNotConnected, got %v and %v", jsonErr, msgErr)
				}
				if m, ok := taskAgentGot(agent, 150*time.Millisecond); ok {
					t.Fatalf("the agent was sent %q", m)
				}
				return
			}
			if jsonErr != nil || msgErr != nil {
				t.Fatalf("send: %v, %v", jsonErr, msgErr)
			}
			for _, want := range []string{"json", "message"} {
				if m, ok := taskAgentGot(agent, 2*time.Second); !ok || m != want {
					t.Fatalf("the agent got %q, want %q", m, want)
				}
			}
		})
	}
	if agentInTaskScope(agentregistry.New(), "api-unknown", "") {
		t.Fatal("an unknown agent is not connected")
	}
}

func TestRebootDispatchTreatsAnAgentOfAnotherContextAsOffline(t *testing.T) {
	setMultiContext(t, true)
	s, host := rebootFixture(store.RebootSourceManual, false)
	agents := &fakeAgents{connected: true, scope: "ctx2.example.test"}
	h := newTestRebootHandler(s, host, agents, &fakeEnqueuer{})
	if err := h.dispatch(context.Background(), nil, RebootHostPayload{RebootID: "r1", Host: "ctx1.example.test"}); err != nil {
		t.Fatal(err)
	}
	if s.sent || agents.sent != nil || s.endedAs != store.RebootStatusFailed || !strings.HasPrefix(s.endedMsg, "Host offline") {
		t.Fatalf("sent=%v message=%s ended=%q %q", s.sent, agents.sent, s.endedAs, s.endedMsg)
	}

	s, host = rebootFixture(store.RebootSourceManual, false)
	agents = &fakeAgents{connected: true, scope: "ctx1.example.test"}
	h = newTestRebootHandler(s, host, agents, &fakeEnqueuer{})
	if err := h.dispatch(context.Background(), nil, RebootHostPayload{RebootID: "r1", Host: "CTX1.example.test"}); err != nil {
		t.Fatal(err)
	}
	if !s.sent || agents.sent == nil {
		t.Fatalf("sent=%v message=%s", s.sent, agents.sent)
	}
}

func TestScopeMismatchIsLoggedOncePerAgentAndContext(t *testing.T) {
	setMultiContext(t, true)
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	reg := agentregistry.New()
	reg.Register("api-log-once", false, "ctx2.example.test")
	reg.Register("api-log-other", false, "ctx2.example.test")
	for range 3 {
		if agentInTaskScope(reg, "api-log-once", "ctx1.example.test") {
			t.Fatal("want a refusal")
		}
		if err := sendJSONInTaskScope(reg, "api-log-once", "ctx1.example.test", "x"); !errors.Is(err, agentregistry.ErrNotConnected) {
			t.Fatalf("want ErrNotConnected, got %v", err)
		}
	}
	if n := strings.Count(buf.String(), "agent command not sent"); n != 1 {
		t.Fatalf("logged %d times, want 1:\n%s", n, buf.String())
	}
	agentInTaskScope(reg, "api-log-other", "ctx1.example.test")
	if n := strings.Count(buf.String(), "agent command not sent"); n != 2 {
		t.Fatalf("another agent: logged %d times, want 2", n)
	}
}
