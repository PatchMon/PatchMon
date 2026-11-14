package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveConfigDropsRemovedRDPIntegration(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yml")
	yml := testConfigYAML + "  rdp-proxy-enabled: true\n"
	if err := os.WriteFile(cfgPath, []byte(yml), 0o600); err != nil {
		t.Fatalf("writing test config: %v", err)
	}

	m := New()
	m.SetConfigFile(cfgPath)
	cfg := m.GetConfig()
	cfg.CredentialsFile = filepath.Join(dir, "credentials.yml")
	cfg.LogFile = filepath.Join(dir, "agent.log")
	if err := m.LoadConfig(); err != nil {
		t.Fatalf("LoadConfig with a leftover rdp-proxy-enabled key: %v", err)
	}
	if err := m.SaveConfig(); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	out, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("reading saved config: %v", err)
	}
	if strings.Contains(string(out), "rdp-proxy-enabled") {
		t.Fatalf("saved config still carries rdp-proxy-enabled:\n%s", out)
	}
	if !strings.Contains(string(out), "ssh-proxy-enabled") {
		t.Fatalf("saved config lost ssh-proxy-enabled:\n%s", out)
	}
	if err := m.LoadConfig(); err != nil {
		t.Fatalf("reloading saved config: %v", err)
	}
}
