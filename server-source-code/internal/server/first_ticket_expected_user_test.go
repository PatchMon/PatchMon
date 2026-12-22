package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	goredis "github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
)

func TestJoiningRoutesCheckTheExpectedUserBeforeAnyLimit(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	redis := &hostctx.RedisResolver{Default: rdb}
	links := accountlink.NewService(accountlink.Config{Enabled: true, Joining: true, MultiContext: true}, nil, nil, nil, nil, redis, nil)
	h := handler.NewAccountLinkHandler(links, nil, nil, nil, nil, nil, nil, true, nil)
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := hostctx.WithEntry(r.Context(), &hostctx.Entry{Host: "a.example.test"})
			ctx = context.WithValue(context.WithValue(ctx, middleware.UserIDKey, "u1"), middleware.SessionIDKey, "s1")
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	})
	r.Route("/api/v1", func(r chi.Router) {
		mountEnrolment(r, h, redis, func(next http.Handler) http.Handler { return next })
	})
	for _, path := range joiningRoutes {
		for given, want := range map[string]int{"": http.StatusBadRequest, "u 1": http.StatusBadRequest, "u2": http.StatusConflict} {
			for range 30 {
				req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"code":"123456"}`))
				if given != "" {
					req.Header.Set("X-Expected-User", given)
				}
				rec := httptest.NewRecorder()
				r.ServeHTTP(rec, req)
				if rec.Code != want || (want == http.StatusConflict && !strings.Contains(rec.Body.String(), `"code":"user_changed"`)) {
					t.Fatalf("%s for %q: %d %s, want %d", path, given, rec.Code, rec.Body, want)
				}
			}
		}
	}
	if keys := mr.Keys(); len(keys) != 0 {
		t.Errorf("counted: %v", keys)
	}
}
