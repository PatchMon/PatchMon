package config

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestLoadWarnsAboutReplacedCIMDHosts(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	t.Setenv("ENV_FILE", "/nonexistent")
	t.Setenv("DATABASE_URL", "postgresql://localhost/test")
	t.Setenv("JWT_SECRET", "test-secret")
	if _, err := Load(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "MCP_CIMD_TRUSTED_HOSTS") {
		t.Fatalf("warned without the variable: %s", buf.String())
	}
	t.Setenv("MCP_CIMD_TRUSTED_HOSTS", "claude.ai")
	if _, err := Load(); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(buf.String(), "replaced by MCP_CIMD_TRUSTED_PREFIXES"); n != 1 {
		t.Fatalf("warnings = %d: %s", n, buf.String())
	}
}

func TestCIMDTrustDefaultsToExactClaudeDocuments(t *testing.T) {
	t.Setenv("ENV_FILE", "/nonexistent")
	t.Setenv("DATABASE_URL", "postgresql://localhost/test")
	t.Setenv("JWT_SECRET", "test-secret")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if want := "https://claude.ai/oauth/claude-code-client-metadata,https://claude.ai/oauth/mcp-oauth-client-metadata"; cfg.MCPCIMDTrustedPrefixes != want {
		t.Fatalf("default = %q", cfg.MCPCIMDTrustedPrefixes)
	}
}
