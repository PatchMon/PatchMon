package vuln

import (
	"context"
	"log/slog"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
)

type scanAgents interface {
	Get(apiID string) agentregistry.ConnectionInfo
	SendJSON(apiID string, v any) error
}

type scanLicence interface {
	Refuse(ctx context.Context, key string) *license.Refusal
	Entitlements(ctx context.Context) license.Entitlements
}

func policyScanStarter(d server.ModuleDeps) handler.VulnScanStarter {
	if d.Registry == nil || d.DB == nil {
		return func(context.Context, []string) {}
	}
	var lic scanLicence
	if d.License != nil {
		lic = d.License
	}
	return startPolicyScans(d.Registry, d.DB, lic)
}

// startPolicyScans sends vuln_scan to hosts whose CVE scanning a policy change turned on, with the same
// licence, limit, OS, connection and capability checks as a manual scan; hosts that fail one, or were
// asked to scan in the last hour, are skipped.
func startPolicyScans(agents scanAgents, dbp database.DBProvider, lic scanLicence) handler.VulnScanStarter {
	return func(ctx context.Context, hostIDs []string) {
		if len(hostIDs) == 0 {
			return
		}
		if lic != nil && lic.Refuse(ctx, Module) != nil {
			return
		}
		q := dbp.DB(ctx).Queries
		states, err := q.ListVulnHostStates(ctx)
		if err != nil {
			slog.Warn("vuln: could not load hosts to start policy scans", "error", err)
			return
		}
		want := make(map[string]bool, len(hostIDs))
		for _, id := range hostIDs {
			want[id] = true
		}
		recent, err := q.ListRecentVulnManualRequests(ctx, hostIDs)
		if err != nil {
			slog.Warn("vuln: could not read recent scan requests", "error", err)
			return
		}
		for _, id := range recent {
			delete(want, id)
		}
		var hostLimit, dayLimit int
		var hasHostLimit, hasDayLimit bool
		if lic != nil {
			limits := lic.Entitlements(ctx).Limits
			hostLimit, hasHostLimit = limits["pmvas"]
			dayLimit, hasDayLimit = limits["pmvas_scans_day"]
		}
		scanned, _ := q.CountVulnScannedHosts(ctx)
		scope := hostctx.TenantHostKey(ctx)
		for _, s := range states {
			if !want[s.HostID] || unsupportedOS(s.OsType) {
				continue
			}
			if hasHostLimit && !s.HasSlot && scanned >= int64(hostLimit) {
				continue
			}
			if hasDayLimit {
				if n, err := q.GetVulnScanRequestCount(ctx, s.HostID); err == nil && int(n) >= dayLimit {
					continue
				}
			}
			if agentSkipReason(agents.Get(s.ApiID), scope) != "" {
				continue
			}
			_ = q.SetVulnManualRequest(ctx, s.HostID)
			if err := agents.SendJSON(s.ApiID, map[string]any{"type": "vuln_scan"}); err != nil {
				continue
			}
			if !s.Scanned {
				scanned++
			}
		}
	}
}
