package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/patchstream"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"
)

func TestPatchStreamUpgradeChecksOrigin(t *testing.T) {
	t.Parallel()
	for origin, want := range map[string]bool{
		"https://a.example.com": true,
		"https://b.example.com": false,
		"null":                  false,
		"":                      true,
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/patching/runs/x/stream", nil)
		req.Host = "a.example.com"
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if got := patchStreamUpgrader.CheckOrigin(req); got != want {
			t.Errorf("Origin %q: got %v, want %v", origin, got, want)
		}
	}
}

func TestTheLiveViewStaysOpenWhileARunIsStopping(t *testing.T) {
	f := newPostPatchFixture(t)
	f.h.hub = patchstream.NewHub()
	hostID := newAgentHost(t, f.d)
	runID := f.runningRun(hostID, store.RebootPolicyNever)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rc := chi.NewRouteContext()
		rc.URLParams.Add("id", runID)
		f.h.ServeRunStream(w, r.WithContext(context.WithValue(hostctx.WithDB(r.Context(), f.d), chi.RouteCtxKey, rc)))
	}))
	t.Cleanup(srv.Close)
	open := func() func() map[string]any {
		t.Helper()
		conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		return func() map[string]any {
			t.Helper()
			_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
			var m map[string]any
			if err := conn.ReadJSON(&m); err != nil {
				t.Fatal(err)
			}
			return m
		}
	}

	if n, err := f.runs.Cancel(f.ctx, runID, "Cancelled by user"); err != nil || n != 1 {
		t.Fatalf("cancel: %d %v", n, err)
	}
	next := open()
	if m := next(); m["type"] != "snapshot" {
		t.Fatalf("first message %v", m)
	}
	const line = "[patchmon] Waiting for dpkg (PID 12)"
	f.complete(hostID, runID, `{"stage":"progress","output":"`+line+`"}`)
	if m := next(); m["type"] != "chunk" || m["chunk"] != line {
		t.Fatalf("while the run is stopping: %v", m)
	}
	if m := open()(); m["shell_output"] != line {
		t.Fatalf("a page opened later shows %v", m)
	}
	f.complete(hostID, runID, `{"stage":"cancelled","output":"all"}`)
	if m := next(); m["type"] != "done" {
		t.Fatalf("at the end: %v", m)
	}

	next = open()
	if m := next(); m["type"] != "snapshot" || m["shell_output"] != "all" {
		t.Fatalf("after the end: %v", m)
	}
	if m := next(); m["type"] != "done" {
		t.Fatalf("a run whose end is reported has nothing live: %v", m)
	}
}
