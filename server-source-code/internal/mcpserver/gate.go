package mcpserver

import (
	"context"
	"net/http"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientip"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const ModuleKey = "core"

type ContextSettings struct {
	Enabled       bool
	PatchingWrite bool
}

type gateState struct {
	licensed     func(context.Context) bool
	multiContext bool
}

type requestIPKey struct{}

func (s *Server) SetLicence(fn func(context.Context) bool) { s.gate.licensed = fn }

func (s *Server) SetMultiContext(on bool) { s.gate.multiContext = on }

func (s *Server) licensed(ctx context.Context) bool {
	return s.gate.licensed != nil && s.gate.licensed(ctx)
}

func (s *Server) contextResolved(ctx context.Context) bool {
	return !s.gate.multiContext || hostctx.EntryFromContext(ctx) != nil || hostctx.KindOf(ctx) == hostctx.KindMain
}

func (s *Server) contextSettings(ctx context.Context) (ContextSettings, error) {
	set, err := store.NewMCPAdminStore(s.db).Settings(ctx)
	if err != nil {
		return ContextSettings{}, err
	}
	return ContextSettings{Enabled: set.Enabled, PatchingWrite: set.PatchingWrite}, nil
}

func (s *Server) audit(ctx context.Context, userID, clientID, event, detail string) {
	ip, _ := ctx.Value(requestIPKey{}).(string)
	actor, _ := ctx.Value(middleware.UserIDKey).(string)
	if actor == "" {
		actor = userID
	}
	e := store.MCPAuditEntry{UserID: userID, ActorID: actor, ClientID: clientID, Event: event, Detail: detail, IP: ip}
	if err := store.NewMCPAdminStore(s.db).Audit(ctx, e); err != nil {
		s.log.Error("MCP audit write failed", "event", event, "user_id", userID, "client_id", clientID, "error", err)
	}
}

func (s *Server) available(ctx context.Context) bool {
	if !s.contextResolved(ctx) || !s.licensed(ctx) {
		return false
	}
	set, err := s.contextSettings(ctx)
	if err != nil {
		s.log.Error("MCP settings read failed", "error", err)
		return false
	}
	return set.Enabled
}

func withRequestIP(r *http.Request) *http.Request {
	ip := clientip.FromRequest(r)
	if ip == "" {
		ip = r.RemoteAddr
	}
	return r.WithContext(context.WithValue(r.Context(), requestIPKey{}, ip))
}

func NotFound(w http.ResponseWriter, _ *http.Request) {
	fail(w, http.StatusNotFound, "not_found")
}

func (s *Server) Gate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.available(r.Context()) {
			NotFound(w, r)
			return
		}
		next.ServeHTTP(w, withRequestIP(r))
	})
}

func (s *Server) RequireContext(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.contextResolved(r.Context()) {
			NotFound(w, r)
			return
		}
		next.ServeHTTP(w, withRequestIP(r))
	})
}
