package handler

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

type closeRecorder struct {
	t  *testing.T
	ch chan string
}

func newCloseRecorder(t *testing.T) *closeRecorder {
	return &closeRecorder{t: t, ch: make(chan string, 32)}
}

func (r *closeRecorder) open(tc *TerminalConns, ctx context.Context, userID, name string) {
	r.openSession(tc, ctx, userID, "", name)
}

func (r *closeRecorder) openSession(tc *TerminalConns, ctx context.Context, userID, sessionID, name string) {
	tc.add(ctx, userID, sessionID, func(reason string) { r.ch <- name + ":" + reason })
}

func (r *closeRecorder) expect(want ...string) {
	r.t.Helper()
	got := map[string]bool{}
	for range want {
		select {
		case v := <-r.ch:
			got[v] = true
		case <-time.After(5 * time.Second):
			r.t.Fatalf("closed %v, want %v", got, want)
		}
	}
	for _, w := range want {
		if !got[w] {
			r.t.Fatalf("closed %v, want %v", got, want)
		}
	}
	select {
	case extra := <-r.ch:
		r.t.Fatalf("also closed %q", extra)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestAdminTfaResetClosesTheUsersTerminalsInThatContext(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	x := newTfaResetHarness(t, d, d)
	tc := NewTerminalConns()
	x.h.terminals = tc
	rec := newCloseRecorder(t)
	a := hostctx.WithEntry(ctx, &hostctx.Entry{ID: "ctx-a", Host: "a.example"})
	b := hostctx.WithEntry(ctx, &hostctx.Entry{ID: "ctx-b", Host: "b.example"})

	admin := x.mkUser(ctx, "admin", false)
	target := x.mkUser(ctx, "user", true)
	bystander := x.mkUser(ctx, "user", true)
	rec.open(tc, a, target.ID, "a-target")
	rec.open(tc, b, target.ID, "b-target")
	rec.open(tc, a, bystander.ID, "a-bystander")

	if r := x.post(a, admin, target.ID, map[string]string{"password": "wrong"}); r.Code != http.StatusForbidden {
		t.Fatalf("wrong password: %d", r.Code)
	}
	rec.expect()

	if r := x.post(a, admin, target.ID, map[string]string{"password": tfaResetTestPassword}); r.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", r.Code, r.Body.String())
	}
	rec.expect("a-target:" + TerminalCloseAccountChanged)
	if n := tc.CloseUser(b, target.ID, "x"); n != 1 {
		t.Fatalf("terminals left in the other context: %d, want 1", n)
	}
	rec.expect("b-target:x")
}

func TestLogoutWithAnExpiredAccessTokenEndsTheSession(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	users := store.NewUsersStore(d)
	sessions := store.NewSessionsStore(d)
	cfg := &config.Config{JWTSecret: "logout-test-secret-0123456789abcdef"}
	tc := NewTerminalConns()
	auth := (&AuthHandler{cfg: cfg, users: users, sessions: sessions, log: slog.New(slog.NewTextHandler(io.Discard, nil))}).WithTerminalConns(tc)
	r := chi.NewRouter()
	r.With(middleware.OptionalAuth(cfg)).Post("/api/v1/auth/logout", auth.Logout)
	rec := newCloseRecorder(t)

	type login struct{ userID, sessionID, access, refresh string }
	signIn := func(userID string) login {
		t.Helper()
		refresh, err := auth.createRefreshToken(userID, "admin", 3600)
		if err != nil {
			t.Fatal(err)
		}
		sess, err := sessions.Create(ctx, userID, refresh, "", "", "", "", "", time.Now().Add(time.Hour), false, nil)
		if err != nil {
			t.Fatal(err)
		}
		access, err := auth.createAccessToken(userID, "admin", sess.ID, -60)
		if err != nil {
			t.Fatal(err)
		}
		return login{userID, sess.ID, access, refresh}
	}
	live := func(sessionID string) bool {
		t.Helper()
		var n int
		if err := d.RawQueryRow(ctx, `SELECT count(*) FROM user_sessions WHERE id=$1 AND is_revoked=false`, sessionID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n == 1
	}
	logout := func(access, refresh string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
		if access != "" {
			req.Header.Set("Authorization", "Bearer "+access)
		}
		if refresh != "" {
			req.AddCookie(&http.Cookie{Name: "refresh_token", Value: refresh})
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	u := seedEditUser(t, users, "admin").ID
	a, b := signIn(u), signIn(u)
	rec.openSession(tc, ctx, u, a.sessionID, "a")
	rec.openSession(tc, ctx, u, b.sessionID, "b")

	if w := logout(a.access, ""); w.Code != http.StatusOK {
		t.Fatalf("logout without a refresh cookie: %d", w.Code)
	}
	rec.expect()
	if !live(a.sessionID) {
		t.Fatal("an expired access token alone revoked the session")
	}

	if w := logout("", a.access); w.Code != http.StatusOK {
		t.Fatalf("access token in the refresh cookie: %d", w.Code)
	}
	rec.expect()
	if !live(a.sessionID) {
		t.Fatal("an access token was accepted as a refresh token")
	}

	w := logout(a.access, a.refresh)
	if w.Code != http.StatusOK {
		t.Fatalf("logout: %d", w.Code)
	}
	rec.expect("a:" + TerminalCloseSessionEnded)
	if live(a.sessionID) {
		t.Fatal("session still live after sign-out")
	}
	if !live(b.sessionID) {
		t.Fatal("sign-out ended another session")
	}
	cleared := 0
	for _, c := range w.Result().Cookies() {
		if (c.Name == "token" || c.Name == "refresh_token") && c.MaxAge < 0 {
			cleared++
		}
	}
	if cleared != 2 {
		t.Fatalf("cleared %d auth cookies, want 2", cleared)
	}

	fresh, err := auth.createAccessToken(u, "admin", b.sessionID, 600)
	if err != nil {
		t.Fatal(err)
	}
	if w := logout(fresh, ""); w.Code != http.StatusOK {
		t.Fatalf("logout with a live token: %d", w.Code)
	}
	rec.expect("b:" + TerminalCloseSessionEnded)
	if live(b.sessionID) {
		t.Fatal("live-token sign-out did not revoke the session")
	}
}
