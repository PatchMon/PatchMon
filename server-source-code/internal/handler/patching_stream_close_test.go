package handler

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/patchstream"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestOutputStreamsCloseWhenTheAccountChanges(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	users, streams := store.NewUsersStore(d), NewTerminalConns()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := (&PatchingHandler{patchRuns: store.NewPatchRunsStore(d), log: log}).WithOutputStreams(streams, store.NewSessionsStore(d))
	h.SetStreamDependencies(patchstream.NewHub(), nil)
	admin := (&UsersHandler{log: log}).WithOutputStreams(streams)
	host, run := newAgentHost(t, d), uuid.NewString()
	if _, err := d.Exec(ctx, `INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, updated_at) VALUES ($1, $2, $1, 'patch_all', 'running', NOW())`, run, host); err != nil {
		t.Fatal(err)
	}
	open := func(userID, sessionID string) *websocket.Conn {
		t.Helper()
		r := chi.NewRouter()
		r.Get("/runs/{id}/stream", func(w http.ResponseWriter, r *http.Request) {
			c := context.WithValue(r.Context(), middleware.UserIDKey, userID)
			h.ServeRunStream(w, r.WithContext(context.WithValue(c, middleware.SessionIDKey, sessionID)))
		})
		srv := httptest.NewServer(r)
		t.Cleanup(srv.Close)
		conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/runs/"+run+"/stream", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}
	read := func(conn *websocket.Conn) error {
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, _, err := conn.ReadMessage()
		return err
	}
	a, b := seedEditUser(t, users, "user"), seedEditUser(t, users, "user")
	mine, theirs := open(a.ID, liveSession(t, ctx, d, a.ID)), open(b.ID, liveSession(t, ctx, d, b.ID))
	for _, conn := range []*websocket.Conn{mine, theirs} {
		if err := read(conn); err != nil {
			t.Fatalf("no snapshot: %v", err)
		}
	}
	admin.CloseLiveConnections(httptest.NewRequest(http.MethodPut, "/", nil), a.ID)
	if err := read(mine); !websocket.IsCloseError(err, websocket.ClosePolicyViolation) {
		t.Errorf("the changed user's stream: %v, want it closed", err)
	}
	if n := streams.CloseUser(ctx, b.ID, "test"); n != 1 {
		t.Errorf("%d streams left for the other user, want 1", n)
	}

	ended := liveSession(t, ctx, d, a.ID)
	if _, err := d.Exec(ctx, `UPDATE user_sessions SET is_revoked = true WHERE id = $1`, ended); err != nil {
		t.Fatal(err)
	}
	if err := read(open(a.ID, ended)); err == nil {
		t.Error("a stream opened while the session was ended sends output")
	}
}
