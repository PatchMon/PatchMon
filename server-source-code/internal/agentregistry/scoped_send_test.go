package agentregistry

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gorilla/websocket"
	redisclient "github.com/redis/go-redis/v9"
)

func newAgentSocket(t *testing.T) (*websocket.Conn, <-chan string) {
	t.Helper()
	serverSide := make(chan *websocket.Conn, 1)
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		serverSide <- c
	}))
	t.Cleanup(srv.Close)
	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	server := <-serverSide
	t.Cleanup(func() { _ = client.Close(); _ = server.Close() })
	got := make(chan string, 4096)
	go func() {
		defer close(got)
		for {
			_, b, err := client.ReadMessage()
			if err != nil {
				return
			}
			got <- strings.TrimSpace(string(b))
		}
	}()
	return server, got
}

func received(ch <-chan string, wait time.Duration) (string, bool) {
	select {
	case m, ok := <-ch:
		return m, ok
	case <-time.After(wait):
		return "", false
	}
}

func scopedSenders(r *Registry) map[string]func(apiID, scope string) error {
	return map[string]func(apiID, scope string) error{
		"SendJSONScoped": func(apiID, scope string) error {
			return r.SendJSONScoped(apiID, scope, "x")
		},
		"SendJSONScopedWithTimeout": func(apiID, scope string) error {
			return r.SendJSONScopedWithTimeout(apiID, scope, "x", time.Second)
		},
		"SendMessageScoped": func(apiID, scope string) error {
			return r.SendMessageScoped(apiID, scope, websocket.TextMessage, []byte(`"x"`))
		},
		"SendMessageScopedWithTimeout": func(apiID, scope string) error {
			return r.SendMessageScopedWithTimeout(apiID, scope, websocket.TextMessage, []byte(`"x"`), time.Second)
		},
	}
}

func TestScopedSendReachesOnlyTheAgentInThatScope(t *testing.T) {
	t.Parallel()
	for _, agentScope := range []string{"", "a.example.test"} {
		r := New()
		conn, got := newAgentSocket(t)
		r.Register("api-1", true, agentScope)
		r.SetConnection("api-1", conn)

		for name, send := range scopedSenders(r) {
			for _, other := range []string{"b.example.test", "A.example.test", " "} {
				if err := send("api-1", other); !errors.Is(err, ErrNotConnected) {
					t.Fatalf("%s agent scope %q, send scope %q: want ErrNotConnected, got %v", name, agentScope, other, err)
				}
			}
			if agentScope != "" {
				if err := send("api-1", ""); !errors.Is(err, ErrNotConnected) {
					t.Fatalf("%s agent scope %q, empty send scope: want ErrNotConnected, got %v", name, agentScope, err)
				}
			}
			if m, ok := received(got, 100*time.Millisecond); ok {
				t.Fatalf("%s: agent in scope %q received %q from another scope", name, agentScope, m)
			}
			if err := send("api-1", agentScope); err != nil {
				t.Fatalf("%s matching scope %q: %v", name, agentScope, err)
			}
			if m, ok := received(got, 2*time.Second); !ok || m != `"x"` {
				t.Fatalf("%s matching scope %q: received %q, %v", name, agentScope, m, ok)
			}
		}
		if err := r.SendJSONScoped("api-unknown", agentScope, "x"); !errors.Is(err, ErrNotConnected) {
			t.Fatalf("unknown agent: want ErrNotConnected, got %v", err)
		}
	}
}

func TestScopedSendRefusedWhileAnotherScopeIsRegistering(t *testing.T) {
	t.Parallel()
	r := New()
	connA, gotA := newAgentSocket(t)
	r.Register("api-1", true, "a.example.test")
	r.SetConnection("api-1", connA)

	r.Register("api-1", true, "b.example.test")

	for name, send := range scopedSenders(r) {
		for _, scope := range []string{"a.example.test", "b.example.test"} {
			if err := send("api-1", scope); !errors.Is(err, ErrNotConnected) {
				t.Fatalf("%s scope %q: want ErrNotConnected, got %v", name, scope, err)
			}
		}
	}
	if m, ok := received(gotA, 100*time.Millisecond); ok {
		t.Fatalf("the first connection received %q", m)
	}

	connB, gotB := newAgentSocket(t)
	r.SetConnection("api-1", connB)
	if err := r.SendJSONScoped("api-1", "a.example.test", "for-a"); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("replaced scope: want ErrNotConnected, got %v", err)
	}
	if err := r.SendJSONScoped("api-1", "b.example.test", "for-b"); err != nil {
		t.Fatalf("new scope: %v", err)
	}
	if m, ok := received(gotB, 2*time.Second); !ok || m != `"for-b"` {
		t.Fatalf("new connection received %q, %v", m, ok)
	}
	if m, ok := received(gotA, 100*time.Millisecond); ok {
		t.Fatalf("the first connection received %q", m)
	}
}

func TestScopedSendDuringConcurrentReplace(t *testing.T) {
	t.Parallel()
	r := New()
	scopes := []string{"a.example.test", "b.example.test"}
	const replacements = 60
	gots := make([]<-chan string, replacements)
	conns := make([]*websocket.Conn, replacements)
	for n := range replacements {
		conns[n], gots[n] = newAgentSocket(t)
	}
	r.Register("api-1", true, scopes[0])
	r.SetConnection("api-1", conns[0])

	stop := make(chan struct{})
	var sent [2]atomic.Int64
	var wg sync.WaitGroup
	for i, scope := range scopes {
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					select {
					case <-stop:
						return
					default:
					}
					var err error
					if sent[i].Load()%2 == 0 {
						err = r.SendJSONScoped("api-1", scope, scope)
					} else {
						err = r.SendMessageScopedWithTimeout("api-1", scope, websocket.TextMessage, []byte(`"`+scope+`"`), time.Second)
					}
					if err == nil {
						sent[i].Add(1)
					} else if !errors.Is(err, ErrNotConnected) {
						t.Errorf("scope %q: %v", scope, err)
						return
					}
					time.Sleep(50 * time.Microsecond)
				}
			}()
		}
	}
	for n := 1; n < replacements; n++ {
		time.Sleep(2 * time.Millisecond)
		r.Register("api-1", true, scopes[n%2])
		r.SetConnection("api-1", conns[n])
	}
	time.Sleep(2 * time.Millisecond)
	close(stop)
	wg.Wait()

	var got [2]int64
	for n := range replacements {
		scope := scopes[n%2]
		for {
			m, ok := received(gots[n], 150*time.Millisecond)
			if !ok {
				break
			}
			if m != `"`+scope+`"` {
				t.Fatalf("connection %d in scope %q received %q", n, scope, m)
			}
			got[n%2]++
		}
	}
	for i, scope := range scopes {
		if sent[i].Load() == 0 {
			t.Fatalf("scope %q: no send succeeded, the test proved nothing", scope)
		}
		if got[i] != sent[i].Load() {
			t.Fatalf("scope %q: %d sends succeeded, %d arrived", scope, sent[i].Load(), got[i])
		}
	}
}

func newForwardingRegistry(t *testing.T, podID string) (*Registry, <-chan string) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redisclient.NewClient(&redisclient.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	ps := client.Subscribe(context.Background(), "agent:pod:pod-b")
	t.Cleanup(func() { _ = ps.Close() })
	if _, err := ps.Receive(context.Background()); err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	published := make(chan string, 16)
	go func() {
		for m := range ps.Channel() {
			published <- m.Payload
		}
	}()
	r := New()
	r.distCtx = context.Background()
	r.rdb = client
	r.podID = podID
	return r, published
}

func TestScopedSendForwardsWithTheScopeAndThePeerChecksIt(t *testing.T) {
	t.Parallel()
	sender, published := newForwardingRegistry(t, "pod-a")
	sender.mu.Lock()
	sender.meta["api-1"] = ConnectionInfo{Connected: true, Scope: "a.example.test"}
	sender.podMap["api-1"] = "pod-b"
	sender.mu.Unlock()

	if err := sender.SendMessageScoped("api-1", "b.example.test", websocket.TextMessage, []byte(`"x"`)); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("other scope: want ErrNotConnected, got %v", err)
	}
	if err := sender.SendJSONScopedWithTimeout("api-1", "", "x", time.Second); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("empty scope: want ErrNotConnected, got %v", err)
	}
	if m, ok := received(published, 150*time.Millisecond); ok {
		t.Fatalf("a refused send was published: %s", m)
	}

	if err := sender.SendJSONScopedWithTimeout("api-1", "a.example.test", "for-a", time.Second); err != nil {
		t.Fatalf("matching scope: %v", err)
	}
	envelope, ok := received(published, 2*time.Second)
	if !ok {
		t.Fatal("matching scope: nothing published")
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(envelope), &fields); err != nil {
		t.Fatalf("envelope: %v", err)
	}
	if fields["scope"] != "a.example.test" || fields["api_id"] != "api-1" {
		t.Fatalf("envelope fields: %v", fields)
	}

	peer := New()
	peer.podID = "pod-b"
	connB, gotB := newAgentSocket(t)
	peer.Register("api-1", true, "b.example.test")
	peer.SetConnection("api-1", connB)
	peer.handlePubSubMessage("agent:pod:pod-b", []byte(envelope))
	if m, ok := received(gotB, 150*time.Millisecond); ok {
		t.Fatalf("the peer delivered %q to a connection in another scope", m)
	}

	connA, gotA := newAgentSocket(t)
	peer.Register("api-1", true, "a.example.test")
	peer.SetConnection("api-1", connA)
	peer.handlePubSubMessage("agent:pod:pod-b", []byte(envelope))
	if m, ok := received(gotA, 2*time.Second); !ok || m != `"for-a"` {
		t.Fatalf("the peer delivered %q, %v", m, ok)
	}
}

func TestForwardWithoutAScopeIsDeliveredAsBefore(t *testing.T) {
	t.Parallel()
	sender, published := newForwardingRegistry(t, "pod-a")
	sender.mu.Lock()
	sender.meta["api-1"] = ConnectionInfo{Connected: true, Scope: "a.example.test"}
	sender.podMap["api-1"] = "pod-b"
	sender.mu.Unlock()

	if err := sender.SendMessage("api-1", websocket.TextMessage, []byte(`"plain"`)); err != nil {
		t.Fatalf("unscoped send: %v", err)
	}
	envelope, ok := received(published, 2*time.Second)
	if !ok {
		t.Fatal("nothing published")
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(envelope), &fields); err != nil {
		t.Fatalf("envelope: %v", err)
	}
	if _, has := fields["scope"]; has {
		t.Fatalf("an unscoped send must not carry a scope: %v", fields)
	}

	peer := New()
	peer.podID = "pod-b"
	conn, got := newAgentSocket(t)
	peer.Register("api-1", true, "a.example.test")
	peer.SetConnection("api-1", conn)
	peer.handlePubSubMessage("agent:pod:pod-b", []byte(envelope))
	if m, ok := received(got, 2*time.Second); !ok || m != `"plain"` {
		t.Fatalf("the peer delivered %q, %v", m, ok)
	}
}

func TestTimedSendsGiveUpWaitingForABusyConnection(t *testing.T) {
	t.Parallel()
	r := New()
	conn, _ := newAgentSocket(t)
	r.Register("api-1", true, "")
	r.SetConnection("api-1", conn)
	e := r.getEntry("api-1")
	e.writeMu.Lock()
	defer e.writeMu.Unlock()
	for name, send := range map[string]func() error{
		"SendJSONWithTimeout":       func() error { return r.SendJSONWithTimeout("api-1", "x", 50*time.Millisecond) },
		"SendJSONScopedWithTimeout": func() error { return r.SendJSONScopedWithTimeout("api-1", "", "x", 50*time.Millisecond) },
		"SendMessageWithTimeout": func() error {
			return r.SendMessageWithTimeout("api-1", websocket.TextMessage, []byte("x"), 50*time.Millisecond)
		},
		"SendMessageScopedWithTimeout": func() error {
			return r.SendMessageScopedWithTimeout("api-1", "", websocket.TextMessage, []byte("x"), 50*time.Millisecond)
		},
	} {
		result := make(chan error, 1)
		go func() { result <- send() }()
		select {
		case err := <-result:
			if !errors.Is(err, ErrSendTimeout) {
				t.Errorf("%s: %v, want ErrSendTimeout", name, err)
			}
		case <-time.After(2 * time.Second):
			t.Errorf("%s still waits for the connection", name)
		}
	}
}

func TestASendThatTimesOutClosesTheConnection(t *testing.T) {
	t.Parallel()
	for name, hold := range map[string]bool{"while another write holds it": true, "while writing": false} {
		t.Run(name, func(t *testing.T) {
			r := New()
			conn := newStalledSocket(t)
			r.Register("api-1", true, "")
			r.SetConnection("api-1", conn)
			if hold {
				e := r.getEntry("api-1")
				e.writeMu.Lock()
				defer e.writeMu.Unlock()
			}
			err := r.SendMessageWithTimeout("api-1", websocket.TextMessage, make([]byte, 16<<20), 100*time.Millisecond)
			if !IsSendTimeout(err) {
				t.Fatalf("send: %v, want a timeout", err)
			}
			if _, _, err := conn.ReadMessage(); !errors.Is(err, net.ErrClosed) {
				t.Fatalf("the connection is still open: %v", err)
			}
		})
	}
	if IsSendTimeout(ErrNotConnected) || IsSendTimeout(nil) {
		t.Fatal("an offline agent counts as a timeout")
	}
}

func newStalledSocket(t *testing.T) *websocket.Conn {
	t.Helper()
	quit := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		<-quit
		_ = c.Close()
	}))
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	t.Cleanup(func() { close(quit); _ = conn.Close(); srv.Close() })
	return conn
}

func TestATimedSendLeavesNoDeadlineBehind(t *testing.T) {
	t.Parallel()
	r := New()
	conn, got := newAgentSocket(t)
	r.Register("api-1", true, "")
	r.SetConnection("api-1", conn)
	if err := r.SendMessageWithTimeout("api-1", websocket.TextMessage, []byte("one"), 50*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if err := r.SendMessage("api-1", websocket.TextMessage, []byte("two")); err != nil {
		t.Fatalf("a later send failed: %v", err)
	}
	for _, want := range []string{"one", "two"} {
		if m, ok := received(got, 2*time.Second); !ok || m != want {
			t.Fatalf("the agent got %q, %v, want %q", m, ok, want)
		}
	}
}

func TestAConfirmedSendNeedsTheOtherServerToHaveWrittenIt(t *testing.T) {
	t.Parallel()
	sender, published := newForwardingRegistry(t, "pod-a")
	sender.mu.Lock()
	sender.meta["api-1"] = ConnectionInfo{Connected: true, Scope: "a.example.test"}
	sender.podMap["api-1"] = "pod-b"
	sender.mu.Unlock()
	peer := New()
	peer.podID, peer.distCtx, peer.rdb = "pod-b", context.Background(), sender.rdb
	conn, got := newAgentSocket(t)
	peer.Register("api-1", true, "a.example.test")
	peer.SetConnection("api-1", conn)

	sends := func(handle func(envelope string)) error {
		go func() {
			if envelope, ok := received(published, 5*time.Second); ok {
				handle(envelope)
			}
		}()
		return sender.SendJSONConfirmed(t.Context(), "api-1", "a.example.test", "x", time.Second)
	}
	if err := sends(func(e string) { peer.handlePubSubMessage("agent:pod:pod-b", []byte(e)) }); err != nil {
		t.Errorf("the other server wrote it: %v", err)
	}
	if m, ok := received(got, 2*time.Second); !ok || m != `"x"` {
		t.Errorf("the agent got %q, %v", m, ok)
	}
	if err := sends(func(string) {}); !errors.Is(err, ErrNotConfirmed) {
		t.Errorf("published, but nobody wrote it: %v", err)
	}
	_ = conn.Close()
	if err := sends(func(e string) { peer.handlePubSubMessage("agent:pod:pod-b", []byte(e)) }); !errors.Is(err, ErrNotConfirmed) {
		t.Errorf("the other server's connection is dead: %v", err)
	}
	if err := sender.SendJSONConfirmed(t.Context(), "api-1", "b.example.test", "x", time.Second); !errors.Is(err, ErrNotConnected) {
		t.Errorf("another scope: %v", err)
	}
}
