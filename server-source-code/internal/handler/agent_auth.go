package handler

import (
	"context"
	"net/http"

	"github.com/PatchMon/PatchMon/server-source-code/internal/authfail"
	"github.com/PatchMon/PatchMon/server-source-code/internal/logref"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

// AgentHostLookup finds a host by its agent API ID.
type AgentHostLookup interface {
	GetByApiID(ctx context.Context, apiID string) (*models.Host, error)
}

// AuthenticateAgentKey returns the host whose API ID and key match, or writes the
// response and returns nil: 401 for unknown or wrong credentials, 503 when the lookup failed,
// 402 on a gated route when the host is read-only.
func AuthenticateAgentKey(ctx context.Context, w http.ResponseWriter, hosts AgentHostLookup, apiID, apiKey string) *models.Host {
	host, err := hosts.GetByApiID(ctx, apiID)
	if authfail.Outage(err) {
		authfail.WriteUnavailable(w, "agent credentials", err, logref.AgentKey, logref.Agent(apiID))
		return nil
	}
	if err != nil || host == nil {
		Error(w, http.StatusUnauthorized, "Invalid API credentials")
		return nil
	}
	if ok, err := util.VerifyAPIKey(apiKey, host.ApiKey); err != nil || !ok {
		Error(w, http.StatusUnauthorized, "Invalid API credentials")
		return nil
	}
	if refuseReadOnlyAgent(ctx, w, host, apiID, apiKey) {
		return nil
	}
	return host
}
