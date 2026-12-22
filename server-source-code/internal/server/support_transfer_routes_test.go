package server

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
	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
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
			ctx = context.WithValue(ctx, middleware.SessionIDKey, "s1")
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

func TestAccountRoutesNeedASession(t *testing.T) {
	cfg := &config.Config{JWTSecret: "session-test-secret-0123456789abcdef"}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"sub": "u1", "role": "r", "typ": "access", "exp": time.Now().Add(time.Hour).Unix()}).SignedString([]byte(cfg.JWTSecret))
	if err != nil {
		t.Fatal(err)
	}
	links := accountlink.NewService(accountlink.Config{Enabled: true, MultiContext: true, PortalLinks: true}, nil, nil, nil, nil, &hostctx.RedisResolver{}, nil)
	h := handler.NewAccountLinkHandler(links, nil, nil, nil, nil, nil, nil, true, nil)
	entry := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(hostctx.WithEntry(r.Context(), &hostctx.Entry{Host: "a.example.test"})))
		})
	}
	signedIn := middleware.AuthWithSessionCheck(cfg, nil, hostctx.NewConfigResolver(cfg, nil, nil), slog.New(slog.DiscardHandler))
	noRole := store.NewPermissionsStore(pgtest.Failing(pgx.ErrNoRows))
	r := chi.NewRouter()
	mountSupportTransfers(r, h, nil, noRole, entry, signedIn)
	r.Route("/api/v1", func(r chi.Router) {
		r.Use(entry, signedIn)
		mountAccountLink(r, h, nil, noRole)
	})
	routes := append(append([]struct{ method, path string }{}, accountLinkRoutes...), supportRoutes...)
	for _, rt := range routes {
		req := httptest.NewRequest(rt.method, rt.path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		refused := rec.Code == http.StatusUnauthorized && strings.Contains(rec.Body.String(), "session_ended")
		if want := rt.path != "/api/v1/support/cover"; refused != want {
			t.Errorf("%s %s: %d %s", rt.method, rt.path, rec.Code, rec.Body)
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

type pendingSession struct {
	db.DBTX
	tfa, password bool
}

func (p pendingSession) QueryRow(context.Context, string, ...any) pgx.Row { return p }

func (p pendingSession) Scan(dest ...any) error {
	*dest[1].(*bool), *dest[2].(*bool) = p.tfa, p.password
	return nil
}

func TestTransferRoutesRefuseAnUnfinishedSignIn(t *testing.T) {
	cfg := &config.Config{JWTSecret: "transfer-test-secret-0123456789abcdef"}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"sub": "u1", "role": "r", "sessionId": "s1", "typ": "access", "exp": time.Now().Add(time.Hour).Unix()}).SignedString([]byte(cfg.JWTSecret))
	if err != nil {
		t.Fatal(err)
	}
	links := accountlink.NewService(accountlink.Config{Enabled: true, MultiContext: true}, nil, nil, nil, nil, &hostctx.RedisResolver{}, nil)
	for name, tc := range map[string]struct {
		session pendingSession
		want    string
	}{
		"2FA set-up":      {pendingSession{tfa: true}, middleware.TfaEnrolmentRequiredCode},
		"password set-up": {pendingSession{password: true}, middleware.PasswordChangeRequiredCode},
	} {
		sessions := store.NewSessionsStore(&database.DB{Queries: db.New(tc.session)})
		r := chi.NewRouter()
		mountSupportTransfers(r, handler.NewAccountLinkHandler(links, nil, nil, nil, nil, nil, nil, true, nil), nil, nil,
			middleware.AuthWithSessionCheck(cfg, sessions, hostctx.NewConfigResolver(cfg, nil, nil), slog.New(slog.DiscardHandler)))
		for _, rt := range transferRoutes {
			req := httptest.NewRequest(rt.method, rt.path, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), tc.want) {
				t.Errorf("%s, %s %s: %d %s", name, rt.method, rt.path, rec.Code, rec.Body)
			}
		}
	}
}
