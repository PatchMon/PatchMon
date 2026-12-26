package handler

import (
	"context"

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

func signupOpen(ctx context.Context, s *models.Settings) bool {
	return s.SignupEnabled && !inWorkspace(ctx)
}
