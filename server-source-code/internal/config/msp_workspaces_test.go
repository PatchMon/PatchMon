package config

import (
	"strings"
	"testing"
)

func TestWorkspacesAndARegistryRefuseToStartTogether(t *testing.T) {
	for _, tc := range []struct {
		name, setting, registry string
		on, fail                bool
	}{
		{"neither", "", "", false, false},
		{"registry", "", "postgresql://registry", false, false},
		{"workspaces", "true", "", true, false},
		{"workspaces off", "false", "", false, false},
		{"both", "true", "postgresql://registry", false, true},
		{"registry, workspaces off", "false", "postgresql://registry", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for k, v := range map[string]string{"ENV_FILE": "/nonexistent", "DATABASE_URL": "postgresql://localhost/x", "JWT_SECRET": "config-test-secret-0123456789abcdef",
				"MSP_WORKSPACES_ENABLED": tc.setting, "REGISTRY_DATABASE_URL": tc.registry} {
				t.Setenv(k, v)
			}
			cfg, err := Load()
			if tc.fail {
				if err == nil || !strings.Contains(err.Error(), "MSP_WORKSPACES_ENABLED") || !strings.Contains(err.Error(), "REGISTRY_DATABASE_URL") {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if err != nil || cfg.MSPWorkspacesEnabled != tc.on {
				t.Fatalf("on = %v, err = %v", cfg != nil && cfg.MSPWorkspacesEnabled, err)
			}
		})
	}
}
