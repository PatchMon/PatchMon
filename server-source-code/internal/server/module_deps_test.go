package server

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	goredis "github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestRouterHandsModulesANonNilVulnScanGate(t *testing.T) {
	t.Setenv("ENV_FILE", "/nonexistent")
	t.Setenv("DATABASE_URL", pgtest.URL(t))
	t.Setenv("JWT_SECRET", "router-test-secret-0123456789abcdef")
	t.Setenv("AI_ENCRYPTION_KEY", "router-test-encryption-key-0123456")
	t.Setenv("APP_ENV", "development")
	t.Setenv("CORS_ORIGIN", "http://example.com")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	d := pgtest.Open(t)
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	saved := moduleRoutes
	t.Cleanup(func() { moduleRoutes = saved })
	var agentDeps, userDeps *ModuleDeps
	RegisterModuleRoutes(ModuleRoutes{
		Agent: func(_ chi.Router, d ModuleDeps) { agentDeps = &d },
		User:  func(_ chi.Router, d ModuleDeps) { userDeps = &d },
	})

	NewRouter(context.Background(), cfg, d, rdb, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)

	if agentDeps == nil || userDeps == nil {
		t.Fatal("module routes were not mounted")
	}
	if agentDeps.VulnScanGate == nil || userDeps.VulnScanGate == nil {
		t.Fatal("modules received a nil VulnScanGate")
	}
	if userDeps.Users == nil || userDeps.Users.Store() == nil {
		t.Fatal("modules received no users handler")
	}
	ok, err := userDeps.VulnScanGate.VulnScanningEnabled(context.Background(), "no-such-host")
	if err != nil || ok {
		t.Fatalf("unknown host: got %v, %v; want false, nil", ok, err)
	}
}
