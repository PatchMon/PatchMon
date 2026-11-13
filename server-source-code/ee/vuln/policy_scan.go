package vuln

import (
	"context"
	"log/slog"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
)

// policyScanStarter sends vuln_scan to hosts whose CVE scanning a policy change turned on, with the same
// licence, limit, OS, connection and capability checks as a manual scan; hosts that fail one are skipped.
func policyScanStarter(d server.ModuleDeps) handler.VulnScanStarter {
	return func(ctx context.Context, hostIDs []string) {
		if d.Registry == nil || d.DB == nil || len(hostIDs) == 0 {
			return
		}
		if d.License != nil && d.License.Refuse(ctx, Module) != nil {
			return
		}
		q := d.DB.DB(ctx).Queries
		states, err := q.ListVulnHostStates(ctx)
		if err != nil {
			slog.Warn("vuln: could not load hosts to start policy scans", "error", err)
			return
		}
		want := make(map[string]bool, len(hostIDs))
		for _, id := range hostIDs {
			want[id] = true
		}
		var hostLimit, dayLimit int
		var hasHostLimit, hasDayLimit bool
		if d.License != nil {
			limits := d.License.Entitlements(ctx).Limits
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
			if agentSkipReason(d.Registry.Get(s.ApiID), scope) != "" {
				continue
			}
			_ = q.SetVulnManualRequest(ctx, s.HostID)
			if err := d.Registry.SendJSON(s.ApiID, map[string]any{"type": "vuln_scan"}); err != nil {
				continue
			}
			if !s.Scanned {
				scanned++
			}
		}
	}
}
