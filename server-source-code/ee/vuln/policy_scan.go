package vuln

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/hibiken/asynq"
)

type scanAgents interface {
	Get(apiID string) agentregistry.ConnectionInfo
	SendJSONScopedWithTimeout(apiID, scope string, v any, timeout time.Duration) error
}

// scanSendTimeout keeps one agent that stopped reading from holding up the scans of the others.
const scanSendTimeout = 5 * time.Second

type scanLicence interface {
	Refuse(ctx context.Context, key string) *license.Refusal
	Entitlements(ctx context.Context) license.Entitlements
	Elsewhere(ctx context.Context) (license.Usage, error)
}

const auditEventPolicyVulnScansStarted = "policy_vuln_scans_started"

type policyScanWorker struct {
	o   queue.MuxOpts
	lic *license.Service
}

// ProcessTask handles queue.TypePolicyVulnScan in the context named by the payload.
func (w *policyScanWorker) ProcessTask(ctx context.Context, t *asynq.Task) error {
	var p queue.PolicyVulnScanPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return fmt.Errorf("policy vuln scan payload: %v: %w", err, asynq.SkipRetry)
	}
	ctx, d, err := queue.ResolveDBForHost(ctx, p.Host, w.o.DB, w.o.PoolCache)
	if err != nil {
		return err
	}
	if d == nil {
		return fmt.Errorf("no database for policy vuln scan: %w", asynq.SkipRetry)
	}
	var agents scanAgents
	if w.o.Registry != nil {
		agents = w.o.Registry
	}
	var lic scanLicence
	if w.lic != nil {
		lic = w.lic
	}
	return runPolicyVulnScan(ctx, d, agents, lic, p)
}

// runPolicyVulnScan re-reads CVE scanning for the payload's hosts in ctx's context and asks the agents of
// those now on to scan. ctx must already carry the payload's context (queue.ResolveDBForHost does this).
func runPolicyVulnScan(ctx context.Context, d *database.DB, agents scanAgents, lic scanLicence, p queue.PolicyVulnScanPayload) error {
	if agents == nil || len(p.HostIDs) == 0 {
		return nil
	}
	ctx = hostctx.WithDB(ctx, d)
	on, err := policy.NewResolver(store.NewPoliciesStore(d)).VulnScanningEnabledFor(ctx, p.HostIDs)
	if err != nil {
		return fmt.Errorf("read CVE scanning: %w", err)
	}
	var now []string
	for _, id := range p.HostIDs {
		if on[id] {
			now = append(now, id)
		}
	}
	if len(now) == 0 {
		return nil
	}
	sent := startPolicyScans(agents, d, lic)(ctx, now)
	slog.Info("vuln: CVE scanning turned on by a policy change; asked agents to scan", "candidates", len(now), "sent", len(sent))
	if len(sent) == 0 {
		return nil
	}
	sort.Strings(sent)
	entry := store.AuditEntry{Event: auditEventPolicyVulnScansStarted, ActorUserID: p.ActorID, IPAddress: p.IPAddress, UserAgent: p.UserAgent,
		RequestID: p.RequestID, Success: true, Metadata: map[string]any{"count": len(sent), "host_ids": sent[:min(len(sent), 20)]}}
	if err := store.NewAuditLogsStore(d).Record(ctx, entry); err != nil {
		slog.Warn("vuln: audit write failed", "event", auditEventPolicyVulnScansStarted, "error", err)
	}
	return nil
}

// startPolicyScans sends vuln_scan to hosts whose CVE scanning a policy change turned on, with the same
// licence, limit, OS, connection and capability checks as a manual scan; hosts that fail one, or were
// asked to scan in the last hour, are skipped.
func startPolicyScans(agents scanAgents, dbp database.DBProvider, lic scanLicence) func(ctx context.Context, hostIDs []string) []string {
	return func(ctx context.Context, hostIDs []string) []string {
		if len(hostIDs) == 0 {
			return nil
		}
		if lic != nil && lic.Refuse(ctx, Module) != nil {
			return nil
		}
		q := dbp.DB(ctx).Queries
		states, err := q.ListVulnHostStates(ctx, nil)
		if err != nil {
			slog.Warn("vuln: could not load hosts to start policy scans", "error", err)
			return nil
		}
		want := make(map[string]bool, len(hostIDs))
		for _, id := range hostIDs {
			want[id] = true
		}
		recent, err := q.ListRecentVulnManualRequests(ctx, hostIDs)
		if err != nil {
			slog.Warn("vuln: could not read recent scan requests", "error", err)
			return nil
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
		scanned, _ := q.CountMacOrVulnHosts(ctx, "")
		if hasHostLimit {
			elsewhere, err := lic.Elsewhere(ctx)
			if err != nil {
				slog.Warn("vuln: could not count the hosts of the licence to start policy scans", "error", err)
				return nil
			}
			scanned += int64(elsewhere.Limits["pmvas"])
		}
		scope := hostctx.TenantHostKey(ctx)
		var sent []string
		for _, s := range states {
			if !want[s.HostID] || unsupportedOS(s.OsType) {
				continue
			}
			if hasHostLimit && !s.HasSlot && !s.CountedMac && scanned >= int64(hostLimit) {
				continue
			}
			if hasDayLimit {
				if day, err := scanDay(ctx, q, s.HostID); err == nil {
					if reason, _ := dayBlock(day, dayLimit); reason != "" {
						continue
					}
				}
			}
			info := agents.Get(s.ApiID)
			if agentSkipReason(info, scope) != "" {
				continue
			}
			_ = q.SetVulnManualRequest(ctx, s.HostID)
			if err := agents.SendJSONScopedWithTimeout(s.ApiID, info.Scope, map[string]any{"type": "vuln_scan"}, scanSendTimeout); err != nil {
				continue
			}
			sent = append(sent, s.HostID)
			if !s.Scanned && !s.HasSlot && !s.CountedMac {
				scanned++
			}
		}
		return sent
	}
}
