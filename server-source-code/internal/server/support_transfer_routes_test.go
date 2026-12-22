package server

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

var transferRoutes = []struct{ method, path string }{
	{http.MethodPost, "/api/v1/support/tickets"},
	{http.MethodPost, "/api/v1/support/tickets/T-2652-0007/replies"},
	{http.MethodGet, "/api/v1/support/tickets/T-2652-0007/attachments/77"},
}

func TestSupportTransferRoutesAuthenticateThemselves(t *testing.T) {
	links := accountlink.NewService(accountlink.Config{Enabled: true, MultiContext: true}, nil, nil, nil, nil, &hostctx.RedisResolver{}, nil)
	h := handler.NewAccountLinkHandler(links, nil, nil, nil, nil, nil, nil, true, nil)
	noRole := store.NewPermissionsStore(pgtest.Failing(pgx.ErrNoRows))
	entry := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(hostctx.WithEntry(r.Context(), &hostctx.Entry{Host: "a.example.test"})))
		})
	}
	user := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := context.WithValue(r.Context(), middleware.UserIDKey, "u1")
			next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, middleware.UserRoleKey, "r")))
		})
	}
	for name, tc := range map[string]struct {
		signedIn []func(http.Handler) http.Handler
		want     int
	}{
		"signed out":         {[]func(http.Handler) http.Handler{entry, middleware.AuthWithSessionCheck(&config.Config{JWTSecret: "x"}, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))}, http.StatusUnauthorized},
		"without permission": {[]func(http.Handler) http.Handler{entry, user}, http.StatusForbidden},
		"outside a context":  {[]func(http.Handler) http.Handler{user}, http.StatusNotFound},
	} {
		r := chi.NewRouter()
		mountSupportTransfers(r, h, nil, noRole, tc.signedIn...)
		for _, rt := range transferRoutes {
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, httptest.NewRequest(rt.method, rt.path, strings.NewReader("")))
			if rec.Code != tc.want {
				t.Errorf("%s, %s %s: %d, want %d", name, rt.method, rt.path, rec.Code, tc.want)
			}
		}
	}
}

func TestSupportReadsStayBehindTheMountedRoutes(t *testing.T) {
	mark := func(code int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
	}
	stop := func(http.Handler) http.Handler { return mark(http.StatusTeapot) }
	r := chi.NewRouter()
	mountSupportTransfers(r, handler.NewAccountLinkHandler(nil, nil, nil, nil, nil, nil, nil, true, nil), nil, nil, stop)
	r.Route("/api/v1", func(r chi.Router) {
		r.Get("/support/tickets", mark(http.StatusAccepted))
		r.Get("/support/tickets/{reference}", mark(http.StatusAccepted))
	})
	for _, rt := range append(transferRoutes, []struct{ method, path string }{{http.MethodGet, "/api/v1/support/tickets"}, {http.MethodGet, "/api/v1/support/tickets/T-2652-0007"}}...) {
		want := http.StatusTeapot
		if rt.method == http.MethodGet && !strings.Contains(rt.path, "/attachments/") {
			want = http.StatusAccepted
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(rt.method, rt.path, nil))
		if rec.Code != want {
			t.Errorf("%s %s: %d, want %d", rt.method, rt.path, rec.Code, want)
		}
	}
}

func TestExpectedUserHeaderOnACustomDomain(t *testing.T) {
	reached := false
	h := middleware.CORS("https://app.example.test", func(r *http.Request) (string, bool) {
		if r.Header.Get("X-Forwarded-Host") == "patch.customer.test" {
			return "https://patch.customer.test", true
		}
		return "", false
	})(middleware.RequireSameOrigin(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true })))
	for origin, want := range map[string]bool{"https://patch.customer.test": true, "https://evil.example": false, "https://app.example.test": false} {
		reached = false
		r := httptest.NewRequest(http.MethodPost, "/api/v1/support/tickets", nil)
		r.Header.Set("X-Forwarded-Host", "patch.customer.test")
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Expected-User", "u1")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if reached != want {
			t.Errorf("%s: reached %v, %d %s", origin, reached, rec.Code, rec.Body)
		}
	}
}
