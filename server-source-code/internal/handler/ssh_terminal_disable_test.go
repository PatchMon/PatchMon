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

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/sshproxy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store/storetest"
)

func TestTerminalConnsClosesOnlyThatContextAndUser(t *testing.T) {
	a := hostctx.WithEntry(context.Background(), &hostctx.Entry{ID: "ctx-a", Host: "a.example"})
	b := hostctx.WithEntry(context.Background(), &hostctx.Entry{ID: "ctx-b", Host: "b.example"})
	none := context.Background()
	tc := NewTerminalConns()
	closed := make(chan string, 16)
	open := func(ctx context.Context, user, name string) func() {
		return tc.add(ctx, user, "", func(string) { closed <- name })
	}
	expect := func(want ...string) {
		t.Helper()
		got := map[string]bool{}
		for range want {
			select {
			case name := <-closed:
				got[name] = true
			case <-time.After(5 * time.Second):
				t.Fatalf("closed %v, want %v", got, want)
			}
		}
		for _, w := range want {
			if !got[w] {
				t.Fatalf("closed %v, want %v", got, want)
			}
		}
		select {
		case extra := <-closed:
			t.Fatalf("also closed %q", extra)
		case <-time.After(100 * time.Millisecond):
		}
	}
	open(a, "u1", "a-u1-1")
	open(a, "u1", "a-u1-2")
	open(a, "u2", "a-u2")
	open(b, "u1", "b-u1")
	open(none, "u1", "default-u1")
	removed := open(a, "u1", "a-u1-removed")
	removed()

	if n := tc.CloseUser(a, "u1", "r"); n != 2 {
		t.Fatalf("closed %d terminals, want 2", n)
	}
	expect("a-u1-1", "a-u1-2")
	if n := tc.CloseUser(a, "u1", "r"); n != 0 {
		t.Fatalf("second close found %d terminals", n)
	}
	if n := tc.CloseUser(b, "u1", "r"); n != 1 {
		t.Fatalf("other context: closed %d", n)
	}
	expect("b-u1")
	if n := tc.CloseUser(none, "u1", "r"); n != 1 {
		t.Fatalf("default context: closed %d", n)
	}
	expect("default-u1")
	var nilConns *TerminalConns
	if nilConns.CloseUser(a, "u1", "r") != 0 {
		t.Fatal("nil registry closed something")
	}
}

func TestDisablingAUserClosesTheirTerminalsInThatContextOnly(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	mr := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rc.Close() })
	users := store.NewUsersStore(d)
	tickets := store.NewSshTicketStore(&hostctx.RedisResolver{Default: rc})
	terminals := NewTerminalConns()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sessions := store.NewSessionsStore(d)
	ws := NewSshTerminalWSHandler(tickets, store.NewHostsStore(d), users, sessions, store.NewPermissionsStore(d), nil, sshproxy.NewSessions(), log).WithTerminalConns(terminals)
	uh := &UsersHandler{users: users, sessions: store.NewSessionsStore(d), permissions: store.NewPermissionsStore(d), terminals: terminals}

	hostID := uuid.New().String()
	if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ($1, $1, 'linux', '1', NOW(), $1, $1)`, hostID); err != nil {
		t.Fatal(err)
	}
	caller := seedEditUser(t, users, "superadmin")
	target := seedEditUser(t, users, "admin")
	entryA := &hostctx.Entry{ID: "ctx-a", Host: "a.example"}
	entryB := &hostctx.Entry{ID: "ctx-b", Host: "b.example"}

	mint := func(e *hostctx.Entry) string {
		t.Helper()
		ticket, err := tickets.CreateTicket(hostctx.WithEntry(ctx, e), target.ID, seedSession(t, d, target.ID), hostID)
		if err != nil {
			t.Fatal(err)
		}
		return ticket
	}
	wsURL := func(e *hostctx.Entry, ticket string) string {
		t.Helper()
		mux := http.NewServeMux()
		mux.HandleFunc("/ssh/{hostId}", func(w http.ResponseWriter, r *http.Request) {
			ws.ServeWS(w, r.WithContext(hostctx.WithEntry(r.Context(), e)))
		})
		srv := httptest.NewServer(mux)
		t.Cleanup(srv.Close)
		return "ws" + strings.TrimPrefix(srv.URL, "http") + "/ssh/" + hostID + "?ticket=" + ticket
	}
	refused := func(e *hostctx.Entry, ticket string) int {
		t.Helper()
		c, resp, err := websocket.DefaultDialer.Dial(wsURL(e, ticket), nil)
		if err == nil {
			_ = c.Close()
			return http.StatusSwitchingProtocols
		}
		if resp == nil {
			t.Fatalf("dial: %v", err)
		}
		return resp.StatusCode
	}
	dial := func(e *hostctx.Entry) *websocket.Conn {
		t.Helper()
		c, resp, err := websocket.DefaultDialer.Dial(wsURL(e, mint(e)), nil)
		if err != nil {
			code := 0
			if resp != nil {
				code = resp.StatusCode
			}
			t.Fatalf("dial %s: %v (%d)", e.ID, err, code)
		}
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	closedWith := func(c *websocket.Conn, within time.Duration) (int, bool) {
		t.Helper()
		_ = c.SetReadDeadline(time.Now().Add(within))
		for {
			if _, _, err := c.ReadMessage(); err != nil {
				var ce *websocket.CloseError
				if errors.As(err, &ce) {
					return ce.Code, true
				}
				var ne interface{ Timeout() bool }
				if errors.As(err, &ne) && ne.Timeout() {
					return 0, false
				}
				return -1, true
			}
		}
	}
	admin := func(e *hostctx.Entry, method, body string) int {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/auth/admin/users/"+target.ID, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("userId", target.ID)
		c := context.WithValue(hostctx.WithEntry(req.Context(), e), chi.RouteCtxKey, rctx)
		c = context.WithValue(c, middleware.UserIDKey, caller.ID)
		c = context.WithValue(c, middleware.UserRoleKey, caller.Role)
		c = context.WithValue(c, middleware.SessionIDKey, liveSession(t, c, d, caller.ID))
		rec := httptest.NewRecorder()
		fn := uh.Update
		switch method {
		case http.MethodDelete:
			fn = uh.Delete
		case http.MethodPost:
			fn = uh.ResetPassword
		}
		fn(rec, req.WithContext(c))
		return rec.Code
	}

	termA := dial(entryA)
	termB := dial(entryB)
	waitOpen := func(e *hostctx.Entry, want int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for countOpen(terminals, e, target.ID) != want {
			if time.Now().After(deadline) {
				t.Fatalf("%s: %d terminals registered, want %d", e.ID, countOpen(terminals, e, target.ID), want)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	waitOpen(entryA, 1)
	waitOpen(entryB, 1)

	if code := admin(entryA, http.MethodPut, `{"is_active":false}`); code != http.StatusOK {
		t.Fatalf("disable: %d", code)
	}
	if code, closed := closedWith(termA, 5*time.Second); !closed || code != websocket.ClosePolicyViolation {
		t.Fatalf("terminal in the disabling context: closed=%v code=%d, want closed with %d", closed, code, websocket.ClosePolicyViolation)
	}
	time.Sleep(300 * time.Millisecond)
	if n := countOpen(terminals, entryB, target.ID); n != 1 {
		t.Fatalf("terminals open in another context: %d, want 1", n)
	}

	if code := admin(entryB, http.MethodDelete, ""); code != http.StatusOK {
		t.Fatalf("delete: %d", code)
	}
	if code, closed := closedWith(termB, 5*time.Second); !closed || code != websocket.ClosePolicyViolation {
		t.Fatalf("terminal of a deleted user: closed=%v code=%d", closed, code)
	}
	waitOpen(entryA, 0)
	waitOpen(entryB, 0)

	target = seedEditUser(t, users, "admin")
	termC := dial(entryA)
	waitOpen(entryA, 1)
	_ = termC.Close()
	waitOpen(entryA, 0)

	target = seedEditUser(t, users, "admin")
	termRole := dial(entryA)
	waitOpen(entryA, 1)
	if code := admin(entryA, http.MethodPut, `{"role":"user"}`); code != http.StatusOK {
		t.Fatalf("role change: %d", code)
	}
	if code, closed := closedWith(termRole, 5*time.Second); !closed || code != websocket.ClosePolicyViolation {
		t.Fatalf("terminal after a role change: closed=%v code=%d", closed, code)
	}

	target = seedEditUser(t, users, "admin")
	termReset := dial(entryA)
	waitOpen(entryA, 1)
	if code := admin(entryA, http.MethodPost, `{"newPassword":"Reset-Passw0rd-9x!Q"}`); code != http.StatusOK {
		t.Fatalf("password reset: %d", code)
	}
	if code, closed := closedWith(termReset, 5*time.Second); !closed || code != websocket.ClosePolicyViolation {
		t.Fatalf("terminal after a password reset: closed=%v code=%d", closed, code)
	}
	waitOpen(entryA, 0)

	for _, tc := range []struct{ name, method, body string }{
		{"password reset", http.MethodPost, `{"newPassword":"Reset-Passw0rd-9x!Q"}`},
		{"role change", http.MethodPut, `{"role":"user"}`},
	} {
		target = seedEditUser(t, users, "admin")
		early := mint(entryA)
		if code := admin(entryA, tc.method, tc.body); code != http.StatusOK {
			t.Fatalf("%s: %d", tc.name, code)
		}
		if code := refused(entryA, early); code != http.StatusUnauthorized {
			t.Fatalf("ticket minted before a %s: dial status %d, want 401", tc.name, code)
		}
	}

	target = seedEditUser(t, users, "admin")
	sid := seedSession(t, d, target.ID)
	early, err := tickets.CreateTicket(hostctx.WithEntry(ctx, entryA), target.ID, sid, hostID)
	if err != nil {
		t.Fatal(err)
	}
	if err := sessions.RevokeByID(ctx, sid, target.ID); err != nil {
		t.Fatal(err)
	}
	if code := refused(entryA, early); code != http.StatusUnauthorized {
		t.Fatalf("ticket from a signed-out session: dial status %d, want 401", code)
	}
	waitOpen(entryA, 0)
}

func seedSession(t *testing.T, d *database.DB, userID string) string {
	t.Helper()
	sess, err := storetest.Session(context.Background(), d, userID)
	if err != nil {
		t.Fatal(err)
	}
	return sess.ID
}

func liveSession(t *testing.T, ctx context.Context, d database.DBProvider, userID string) string {
	t.Helper()
	id, err := storetest.LiveSession(ctx, d, userID)
	if err != nil {
		t.Error(err)
	}
	return id
}

func countOpen(t *TerminalConns, e *hostctx.Entry, userID string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.m[terminalKey{context: terminalContextKey(hostctx.WithEntry(context.Background(), e)), user: userID}])
}

func TestTerminalOpenedDuringAnAccountChangeIsClosed(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	mr := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rc.Close() })
	tickets := store.NewSshTicketStore(&hostctx.RedisResolver{Default: rc})
	seedUsers := store.NewUsersStore(d)
	hostID := uuid.New().String()
	if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ($1, $1, 'linux', '1', NOW(), $1, $1)`, hostID); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	sessions := store.NewSessionsStore(d)
	for _, change := range []string{
		`UPDATE users SET is_active = false WHERE id = $1`,
		`UPDATE users SET role = 'host_manager' WHERE id = $1`,
		`UPDATE users SET password_hash = 'changed' WHERE id = $1`,
		`UPDATE user_sessions SET is_revoked = true WHERE user_id = $1`,
	} {
		u := seedEditUser(t, seedUsers, "admin")
		prov := &hookProvider{d: d, at: 2}
		prov.hook = func() {
			if _, err := d.Exec(ctx, change, u.ID); err != nil {
				t.Error(err)
			}
		}
		terminals := NewTerminalConns()
		ws := NewSshTerminalWSHandler(tickets, store.NewHostsStore(d), store.NewUsersStore(prov), sessions, store.NewPermissionsStore(d), nil, sshproxy.NewSessions(), log).WithTerminalConns(terminals)
		mux := http.NewServeMux()
		mux.HandleFunc("/ssh/{hostId}", ws.ServeWS)
		srv := httptest.NewServer(mux)
		ticket, err := tickets.CreateTicket(ctx, u.ID, seedSession(t, d, u.ID), hostID)
		if err != nil {
			t.Fatal(err)
		}
		c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/ssh/"+hostID+"?ticket="+ticket, nil)
		if err != nil {
			srv.Close()
			t.Fatalf("%s: dial: %v", change, err)
		}
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, _, err = c.ReadMessage()
		var ce *websocket.CloseError
		if !errors.As(err, &ce) || ce.Code != websocket.ClosePolicyViolation {
			t.Fatalf("%s: terminal opened during the change: %v, want a 1008 close", change, err)
		}
		_ = c.Close()
		srv.Close()
	}
}

func TestSshTicketMintNeedsASession(t *testing.T) {
	mr := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rc.Close() })
	h := NewSshTicketHandler(store.NewSshTicketStore(&hostctx.RedisResolver{Default: rc}), nil, nil, nil)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/ssh-ticket", strings.NewReader(`{"hostId":"h1"}`))
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, "u1"))
	rec := httptest.NewRecorder()
	h.ServeCreate(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("mint without a session: %d, want 401", rec.Code)
	}
	if n := len(mr.Keys()); n != 0 {
		t.Fatalf("%d tickets stored", n)
	}
}
