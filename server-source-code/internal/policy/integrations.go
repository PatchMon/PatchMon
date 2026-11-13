package policy

import (
	"context"
	"sort"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

// IntegrationsFor returns the effective integrations of the hosts (every host when hostIDs is nil), host
// locks applied, read through q so a caller inside a transaction sees its own uncommitted changes.
func IntegrationsFor(ctx context.Context, q *db.Queries, hostIDs []string) (map[string]IntegrationSettings, error) {
	if hostIDs != nil && len(hostIDs) == 0 {
		return map[string]IntegrationSettings{}, nil
	}
	rows, err := q.ListPolicyScheduleLayers(ctx, hostIDs)
	if err != nil {
		return nil, err
	}
	def, defSrc, err := DefaultLayer(ctx, q)
	if err != nil {
		return nil, err
	}
	out := make(map[string]IntegrationSettings, len(rows))
	for _, row := range rows {
		e, _, _, err := FromScheduleLayers(row, def, defSrc)
		if err != nil {
			return nil, err
		}
		out[row.HostID] = e.Integrations
	}
	return out, nil
}

// SyncPendingConfig writes host_pending_config for the hosts whose effective integrations differ between
// before and after (every host in after when before is nil), for each field the host does not already
// have or have pending. Hosts whose CVE scanning turned on are stamped vuln_scan_enabled_at. It
// returns the hosts it wrote pending config for.
func SyncPendingConfig(ctx context.Context, q *db.Queries, before, after map[string]IntegrationSettings) ([]string, error) {
	var changed, turnedOn []string
	for id, a := range after {
		if before != nil {
			b := before[id]
			if sameIntegrations(b, a) {
				continue
			}
			if isOn(a.VulnScanningEnabled) && !isOn(b.VulnScanningEnabled) {
				turnedOn = append(turnedOn, id)
			}
		}
		changed = append(changed, id)
	}
	if len(turnedOn) > 0 {
		if err := q.MarkVulnScanningTurnedOn(ctx, turnedOn); err != nil {
			return nil, err
		}
	}
	if len(changed) == 0 {
		return nil, nil
	}
	sort.Strings(changed)
	states, err := q.ListHostIntegrationStates(ctx, changed)
	if err != nil {
		return nil, err
	}
	var wrote []string
	for _, st := range states {
		p, ok := pendingFor(st, after[st.ID])
		if !ok {
			continue
		}
		p.HostID = st.ID
		if err := q.UpsertPendingConfig(ctx, p); err != nil {
			return nil, err
		}
		wrote = append(wrote, st.ID)
	}
	return wrote, nil
}

// SyncHosts writes pending config for the hosts whose effective integrations differ from what they have
// or have pending, such as hosts just created or a host whose own override was just written.
func SyncHosts(ctx context.Context, d *database.DB, hostIDs []string) ([]string, error) {
	if d == nil || len(hostIDs) == 0 {
		return nil, nil
	}
	tx, err := d.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := d.Queries.WithTx(tx)
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('policies_write'))"); err != nil {
		return nil, err
	}
	after, err := IntegrationsFor(ctx, q, hostIDs)
	if err != nil {
		return nil, err
	}
	wrote, err := SyncPendingConfig(ctx, q, nil, after)
	if err != nil {
		return nil, err
	}
	return wrote, tx.Commit(ctx)
}

func isOn(b *bool) bool { return b != nil && *b }

func sameBool(a, b *bool) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

func sameString(a, b *string) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

func sameIntegrations(a, b IntegrationSettings) bool {
	return sameBool(a.DockerEnabled, b.DockerEnabled) && sameString(a.ComplianceMode, b.ComplianceMode) &&
		sameBool(a.OpenSCAPEnabled, b.OpenSCAPEnabled) && sameBool(a.DockerBenchEnabled, b.DockerBenchEnabled) &&
		sameBool(a.VulnScanningEnabled, b.VulnScanningEnabled)
}

// pendingFor is the pending config that brings the host to its effective integrations, for each field
// the policy sets and the host neither has nor has pending. A field the policy leaves unset is left alone.
func pendingFor(st db.ListHostIntegrationStatesRow, after IntegrationSettings) (db.UpsertPendingConfigParams, bool) {
	var p db.UpsertPendingConfigParams
	want := false
	set := func(desired *bool, applied bool, pending *bool) *bool {
		if desired == nil {
			return nil
		}
		current := applied
		if pending != nil {
			current = *pending
		}
		if current == *desired {
			return nil
		}
		want = true
		v := *desired
		return &v
	}
	p.DockerEnabled = set(after.DockerEnabled, st.DockerEnabled, st.PendingDockerEnabled)
	p.ComplianceOpenscapEnabled = set(after.OpenSCAPEnabled, st.ComplianceOpenscapEnabled, st.PendingComplianceOpenscapEnabled)
	p.ComplianceDockerBenchEnabled = set(after.DockerBenchEnabled, st.ComplianceDockerBenchEnabled, st.PendingComplianceDockerBenchEnabled)
	if after.ComplianceMode != nil {
		enabled, onDemand := ComplianceColumns(*after.ComplianceMode)
		p.ComplianceEnabled = set(&enabled, st.ComplianceEnabled, st.PendingComplianceEnabled)
		if enabled {
			p.ComplianceOnDemandOnly = set(&onDemand, st.ComplianceOnDemandOnly, st.PendingComplianceOnDemandOnly)
		}
	}
	return p, want
}

// ComplianceColumns maps a policy compliance_mode to the host's compliance_enabled and compliance_on_demand_only.
func ComplianceColumns(mode string) (enabled, onDemand bool) {
	switch mode {
	case "on_demand":
		return true, true
	case "scheduled":
		return true, false
	}
	return false, false
}
