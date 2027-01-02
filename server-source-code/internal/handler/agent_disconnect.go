package handler

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/alerts"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/logref"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// agentDisconnectDBTimeout bounds the DB calls that happen after a WebSocket
// drop, when the caller's ctx, the WS request context, is already cancelled.
const agentDisconnectDBTimeout = 5 * time.Second

// ChainOnAgentDisconnect runs each callback in turn.
func ChainOnAgentDisconnect(fns ...OnAgentDisconnect) OnAgentDisconnect {
	return func(ctx context.Context, apiID string) {
		for _, f := range fns {
			f(ctx, apiID)
		}
	}
}

// NewAgentDisconnectHandler returns an OnAgentDisconnect callback that:
//   - creates host_down alerts via alerts.OnDisconnect (immediate alerting in
//     the Reporting module without waiting for the host status monitor),
//   - marks any in-flight patch_runs for the host as agent_disconnected so a
//     dropped agent can't leave runs stuck in "running" indefinitely.
//
// Both side effects are gated on the agent still being gone at the moment they
// run. Agent reconnect backoff starts at ~1s and each of the DB calls below can
// take seconds, so a reconnect very often lands mid-callback: without the
// re-check we would raise a host_down alert for a host that is already back and
// kill a patch run the reconnected agent is still executing.
//
// registry may be nil, in which case the re-checks are skipped.
func NewAgentDisconnectHandler(
	db database.DBProvider,
	hostsStore *store.HostsStore,
	patchRuns *store.PatchRunsStore,
	registry *agentregistry.Registry,
	emit *notifications.Emitter,
	log *slog.Logger,
) OnAgentDisconnect {
	reconnected := func(ctx context.Context, apiID string) bool {
		return agentConnectedHere(ctx, registry, apiID)
	}
	return func(ctx context.Context, apiID string) {
		disconnectedAt := time.Now()
		// ctx is cancelled by now, but its values must stay: the queued alert is
		// tied to its context by the entry they hold.
		resolvedDB := db.DB(ctx)
		tenantHost := hostctx.TenantHostKey(ctx)
		dbCtx, cancel := context.WithTimeout(hostctx.WithDB(context.WithoutCancel(ctx), resolvedDB), agentDisconnectDBTimeout)
		defer cancel()

		if reconnected(ctx, apiID) {
			log.Debug("agent disconnect: agent already reconnected, skipping host_down alert", logref.AgentKey, logref.Agent(apiID))
		} else {
			alerts.OnDisconnect(dbCtx, resolvedDB, apiID, tenantHost, disconnectedAt, emit, log)
		}

		if patchRuns == nil || hostsStore == nil {
			return
		}

		host, err := hostsStore.GetByApiID(dbCtx, apiID)
		if err != nil || host == nil {
			if err != nil && !errors.Is(err, context.Canceled) {
				log.Debug("agent disconnect: host lookup failed", logref.AgentKey, logref.Agent(apiID), "error", err)
			}
			return
		}
		// Re-check immediately before the write: the lookup above is another
		// round-trip's worth of time for a reconnect to land, and marking a run
		// agent_disconnected while the agent is actively patching discards the
		// real outcome.
		if reconnected(ctx, apiID) {
			log.Debug("agent disconnect: agent already reconnected, leaving patch runs running", "host_id", host.ID)
			return
		}
		count, err := patchRuns.MarkRunsAgentDisconnected(dbCtx, host.ID, "Agent disconnected during patch run")
		if err != nil {
			log.Warn("agent disconnect: mark runs agent_disconnected failed", "host_id", host.ID, "error", err)
			return
		}
		if count > 0 {
			log.Info("patching: marked runs as agent_disconnected", "count", count, "host_id", host.ID)
		}
	}
}
