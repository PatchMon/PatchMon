package handler

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/sshproxy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestTerminalConnsClosesBySession(t *testing.T) {
	a := hostctx.WithEntry(context.Background(), &hostctx.Entry{ID: "ctx-a", Host: "a.example"})
	b := hostctx.WithEntry(context.Background(), &hostctx.Entry{ID: "ctx-b", Host: "b.example"})
	tc := NewTerminalConns()
	closed := make(chan string, 16)
	open := func(ctx context.Context, user, session, name string) {
		tc.add(ctx, user, session, func(string) { closed <- name })
	}
	drain := func() map[string]bool {
		got := map[string]bool{}
		for {
			select {
			case n := <-closed:
				got[n] = true
			case <-time.After(200 * time.Millisecond):
				return got
			}
		}
	}
	open(a, "u1", "s1", "a-s1")
	open(a, "u1", "s2", "a-s2")
	open(a, "u1", "s3", "a-s3")
	open(a, "u2", "s1", "a-u2-s1")
	open(b, "u1", "s1", "b-s1")

	if n := tc.CloseSession(a, "u1", "s1", "r"); n != 1 {
		t.Fatalf("CloseSession closed %d, want 1", n)
	}
	if got := drain(); len(got) != 1 || !got["a-s1"] {
		t.Fatalf("CloseSession closed %v", got)
	}
	if n := tc.CloseOtherSessions(a, "u1", "s2", "r"); n != 1 {
		t.Fatalf("CloseOtherSessions closed %d, want 1", n)
	}
	if got := drain(); len(got) != 1 || !got["a-s3"] {
		t.Fatalf("CloseOtherSessions closed %v", got)
	}
	if n := tc.CloseOtherSessions(a, "u1", "", "r"); n != 1 {
		t.Fatalf("CloseOtherSessions with no session to keep closed %d, want 1", n)
	}
	if got := drain(); len(got) != 1 || !got["a-s2"] {
		t.Fatalf("closed %v", got)
	}
	if n := tc.CloseSession(b, "u1", "s1", "r"); n != 1 {
		t.Fatalf("other context: closed %d", n)
	}
	if got := drain(); len(got) != 1 || !got["b-s1"] {
		t.Fatalf("other context closed %v", got)
	}
	if n := tc.CloseUser(a, "u2", "r"); n != 1 {
		t.Fatalf("other user: closed %d", n)
	}
	var nilConns *TerminalConns
	if nilConns.CloseSession(a, "u1", "s1", "r")+nilConns.CloseOtherSessions(a, "u1", "s1", "r") != 0 {
		t.Fatal("nil registry closed something")
	}
}

func TestEndingASessionClosesTheTerminalsItOpened(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	mr := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rc.Close() })
	users := store.NewUsersStore(d)
	sessions := store.NewSessionsStore(d)
	tickets := store.NewSshTicketStore(&hostctx.RedisResolver{Default: rc})
	terminals := NewTerminalConns()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ws := NewSshTerminalWSHandler(tickets, store.NewHostsStore(d), users, sessions, store.NewPermissionsStore(d), nil, sshproxy.NewSessions(), log).WithTerminalConns(terminals)
	auth := (&AuthHandler{users: users, sessions: sessions, log: log}).WithTerminalConns(terminals)

	hostID := uuid.New().String()
	if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ($1, $1, 'linux', '1', NOW(), $1, $1)`, hostID); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/ssh/{hostId}", ws.ServeWS)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	const password = "Current-Passw0rd-7x!Q"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	newUser := func() string {
		t.Helper()
		u := seedEditUser(t, users, "admin")
		if err := users.UpdatePasswordRevoking(ctx, u.ID, string(hash), store.AccessRevocation{}); err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	dial := func(userID, sessionID string) *websocket.Conn {
		t.Helper()
		ticket, err := tickets.CreateTicket(ctx, userID, sessionID, hostID)
		if err != nil {
			t.Fatal(err)
		}
		c, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/ssh/"+hostID+"?ticket="+ticket, nil)
		if err != nil {
			code := 0
			if resp != nil {
				code = resp.StatusCode
			}
			t.Fatalf("dial: %v (%d)", err, code)
		}
		t.Cleanup(func() { _ = c.Close() })
		if err := c.WriteMessage(websocket.TextMessage, []byte("{")); err != nil {
			t.Fatal(err)
		}
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		if _, msg, err := c.ReadMessage(); err != nil || !strings.Contains(string(msg), "Invalid message") {
			t.Fatalf("terminal for session %s not serving: %q, %v", sessionID, msg, err)
		}
		if !hasSession(terminals, userID, sessionID) {
			t.Fatalf("terminal for session %s not registered", sessionID)
		}
		return c
	}
	closeCode := func(c *websocket.Conn, within time.Duration) int {
		t.Helper()
		_ = c.SetReadDeadline(time.Now().Add(within))
		for {
			if _, _, err := c.ReadMessage(); err != nil {
				var ce *websocket.CloseError
				if errors.As(err, &ce) {
					return ce.Code
				}
				var ne interface{ Timeout() bool }
				if errors.As(err, &ne) && ne.Timeout() {
					return 0
				}
				return -1
			}
		}
	}
	call := func(fn http.HandlerFunc, method, userID, sessionID, param, body string) int {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/auth/x", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rctx := chi.NewRouteContext()
		if param != "" {
			rctx.URLParams.Add("sessionId", param)
		}
		c := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
		c = context.WithValue(c, middleware.UserIDKey, userID)
		c = context.WithValue(c, middleware.SessionIDKey, sessionID)
		rec := httptest.NewRecorder()
		fn(rec, req.WithContext(c))
		return rec.Code
	}
	expect := func(name string, closed, open []*websocket.Conn) {
		t.Helper()
		for i, c := range closed {
			if code := closeCode(c, 5*time.Second); code != websocket.ClosePolicyViolation {
				t.Fatalf("%s: terminal %d of an ended session: close code %d, want %d", name, i, code, websocket.ClosePolicyViolation)
			}
		}
		for i, c := range open {
			if code := closeCode(c, 300*time.Millisecond); code != 0 {
				t.Fatalf("%s: terminal %d of the session still signed in was closed: %d", name, i, code)
			}
		}
	}

	u := newUser()
	s1, s2 := seedSession(t, sessions, u), seedSession(t, sessions, u)
	t1, t2 := dial(u, s1), dial(u, s2)
	if code := call(auth.Logout, http.MethodPost, u, s1, "", ""); code != http.StatusOK {
		t.Fatalf("logout: %d", code)
	}
	expect("sign-out", []*websocket.Conn{t1}, []*websocket.Conn{t2})

	u = newUser()
	s1, s2 = seedSession(t, sessions, u), seedSession(t, sessions, u)
	t1, t2 = dial(u, s1), dial(u, s2)
	if code := call(auth.RevokeSession, http.MethodDelete, u, s1, s2, ""); code != http.StatusOK {
		t.Fatalf("revoke session: %d", code)
	}
	expect("revoke one session", []*websocket.Conn{t2}, []*websocket.Conn{t1})

	u = newUser()
	s1, s2, s3 := seedSession(t, sessions, u), seedSession(t, sessions, u), seedSession(t, sessions, u)
	t1, t2, t3 := dial(u, s1), dial(u, s2), dial(u, s3)
	if code := call(auth.RevokeAllSessions, http.MethodDelete, u, s1, "", ""); code != http.StatusOK {
		t.Fatalf("revoke other sessions: %d", code)
	}
	expect("revoke other sessions", []*websocket.Conn{t2, t3}, []*websocket.Conn{t1})

	u = newUser()
	s1, s2 = seedSession(t, sessions, u), seedSession(t, sessions, u)
	t1, t2 = dial(u, s1), dial(u, s2)
	if code := call(auth.ChangePassword, http.MethodPut, u, s1, "", `{"currentPassword":"`+password+`","newPassword":"Changed-Passw0rd-8y!R"}`); code != http.StatusOK {
		t.Fatalf("change password: %d", code)
	}
	expect("own password change", []*websocket.Conn{t2}, []*websocket.Conn{t1})
}

func hasSession(t *TerminalConns, userID, sessionID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for c := range t.m[terminalKey{context: terminalContextKey(context.Background()), user: userID}] {
		if c.session == sessionID {
			return true
		}
	}
	return false
}
