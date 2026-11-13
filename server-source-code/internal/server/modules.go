package server

import (
	"log/slog"
	"net/http"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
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
	// VulnScanGate is always non-nil once the server is assembled.
	VulnScanGate vulngate.VulnScanGate
}

// ModuleRoutes mounts a module's routes: Agent under /api/v1 without user auth, User inside the session-authenticated group.
type ModuleRoutes struct {
	Agent func(r chi.Router, d ModuleDeps)
	User  func(r chi.Router, d ModuleDeps)
}

var moduleRoutes []ModuleRoutes

var vulnScanStarter func(ModuleDeps) handler.VulnScanStarter

// RegisterVulnScanStarter sets what starts a CVE scan when a policy change turns scanning on; only ee.Register calls it, before NewRouter.
func RegisterVulnScanStarter(f func(ModuleDeps) handler.VulnScanStarter) {
	vulnScanStarter = f
}

// RegisterModuleRoutes adds a module's routes; only ee.Register calls it, before NewRouter.
func RegisterModuleRoutes(m ModuleRoutes) {
	moduleRoutes = append(moduleRoutes, m)
}
