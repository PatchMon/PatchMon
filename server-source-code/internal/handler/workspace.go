package handler

import (
	"context"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

// inWorkspace reports whether ctx belongs to a workspace, whose administrators do not run this server.
func inWorkspace(ctx context.Context) bool { return hostctx.KindOf(ctx) == hostctx.KindWorkspace }

// markWorkspace tells the pages that they are in a workspace. The answer of every other context stays as it is.
func markWorkspace(ctx context.Context, answer map[string]interface{}) map[string]interface{} {
	if inWorkspace(ctx) {
		answer["workspace"] = true
	}
	return answer
}

func workspaceOrigin(ctx context.Context) string { return "https://" + hostctx.TenantHostKey(ctx) }

// ContextConfig is cfg as far as it counts in ctx: a workspace does not take the sign-in, time zone and addresses of the server it is on.
func ContextConfig(ctx context.Context, cfg *config.Config) *config.Config {
	if cfg == nil || !inWorkspace(ctx) {
		return cfg
	}
	return cfg.ForWorkspace(workspaceOrigin(ctx))
}

func signupOpen(ctx context.Context, s *models.Settings) bool {
	return s.SignupEnabled && !inWorkspace(ctx)
}
