package server

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
)

func TestAbortBreaksTheConnectionThroughTheWholeChain(t *testing.T) {
	var logs, serverLog bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	r := chi.NewRouter()
	r.Use(middleware.RequestID(), middleware.Recovery(log), hostctx.Middleware(nil, nil, nil, nil, nil, ""),
		middleware.CORS("*", nil), middleware.RealIP(nil, log), middleware.HSTS(true), middleware.Timeout(30*time.Second))
	r.Use(chimw.Compress(5, "application/octet-stream"), func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(chimw.NewWrapResponseWriter(w, r.ProtoMajor), r)
		})
	})
	send := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(bytes.Repeat([]byte("part"), 1<<16))
	}
	r.Get("/api/abort", func(w http.ResponseWriter, _ *http.Request) { send(w); panic(http.ErrAbortHandler) })
	r.Get("/api/abort-early", func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
	r.Get("/api/panic", func(http.ResponseWriter, *http.Request) { panic("broken") })
	r.Get("/page", func(http.ResponseWriter, *http.Request) { panic(io.ErrUnexpectedEOF) })
	srv := httptest.NewUnstartedServer(r)
	srv.Config.ErrorLog = slog.NewLogLogger(slog.NewTextHandler(&serverLog, nil), slog.LevelError)
	srv.Start()
	get := func(path string) (int, string, error) {
		resp, err := srv.Client().Get(srv.URL + path)
		if err != nil {
			return 0, "", err
		}
		defer func() { _ = resp.Body.Close() }()
		b, err := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b), err
	}
	for _, path := range []string{"/api/abort", "/api/abort-early"} {
		if code, _, err := get(path); err == nil {
			t.Errorf("%s looks complete: %d", path, code)
		}
	}
	if s := logs.String() + serverLog.String(); strings.Contains(s, "panic") || strings.Contains(s, "level=ERROR") {
		t.Errorf("an abort was logged: %s", s)
	}
	if code, body, err := get("/api/panic"); code != 500 || !strings.Contains(body, `"error":"Internal Server Error"`) || err != nil {
		t.Errorf("panic under /api: %d %s, %v", code, body, err)
	}
	if code, body, err := get("/page"); code != 500 || !strings.Contains(body, "Internal Server Error") || err != nil {
		t.Errorf("panic elsewhere: %d %s, %v", code, body, err)
	}
	srv.Close()
	if n := strings.Count(logs.String(), "panic recovered"); n != 2 || !strings.Contains(logs.String(), "stack=") {
		t.Errorf("%d panics logged: %s", n, logs.String())
	}
}
