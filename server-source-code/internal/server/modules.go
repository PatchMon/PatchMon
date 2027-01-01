package server

import (
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"log/slog"
	"net/http"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy/vulngate"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/hibiken/asynq"
)

// ModuleDeps are the shared dependencies handed to Enterprise module routes.
type ModuleDeps struct {
	DB          database.DBProvider
	Permissions *store.PermissionsStore
	Hosts       *store.HostsStore
	License     *license.Service
	Registry    *agentregistry.Registry
	Queue       *asynq.Client
	AgentLimit  func(http.Handler) http.Handler
	Log         *slog.Logger
	Redis       *hostctx.RedisResolver
	// MultiContext is true when the server has a context registry.
	MultiContext bool
	// Workspaces is nil unless this server has workspaces.
	Workspaces hostctx.Workspaces
	// VulnScanGate is always non-nil once the server is assembled.
	VulnScanGate vulngate.VulnScanGate
	Users        *handler.UsersHandler
}

// ModuleRoutes mounts a module's routes: Agent under /api/v1 without user auth, User inside the session-authenticated group,
// API under /api/v1/api for scoped credentials.
type ModuleRoutes struct {
	Agent func(r chi.Router, d ModuleDeps)
	User  func(r chi.Router, d ModuleDeps)
	API   func(r APIRoutes, d ModuleDeps)
	// APIModule is the licence module that every API route needs.
	APIModule string
}

// APIRoutes adds routes under /api/v1/api. Each has one scope and says how it is kept to the credential's host groups.
type APIRoutes interface {
	Handle(method, pattern, resource, action string, limit apiscope.Limit, h http.HandlerFunc, cost ...middleware.Cost)
}

var moduleRoutes []ModuleRoutes

// RegisterModuleRoutes adds a module's routes; only ee.Register calls it, before NewRouter.
func RegisterModuleRoutes(m ModuleRoutes) {
	moduleRoutes = append(moduleRoutes, m)
}
