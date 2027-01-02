package policy

import (
	"context"
	"encoding/json"
	"errors"
	"sort"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/jackc/pgx/v5"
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
	type pendingRow struct {
		HostID                       string `json:"host_id"`
		DockerEnabled                *bool  `json:"docker_enabled"`
		ComplianceEnabled            *bool  `json:"compliance_enabled"`
		ComplianceOnDemandOnly       *bool  `json:"compliance_on_demand_only"`
		ComplianceOpenscapEnabled    *bool  `json:"compliance_openscap_enabled"`
		ComplianceDockerBenchEnabled *bool  `json:"compliance_docker_bench_enabled"`
	}
	var wrote []string
	var rows []pendingRow
	for _, st := range states {
		p, ok := pendingFor(st, after[st.ID])
		if !ok {
			continue
		}
		rows = append(rows, pendingRow{HostID: st.ID, DockerEnabled: p.DockerEnabled, ComplianceEnabled: p.ComplianceEnabled, ComplianceOnDemandOnly: p.ComplianceOnDemandOnly,
			ComplianceOpenscapEnabled: p.ComplianceOpenscapEnabled, ComplianceDockerBenchEnabled: p.ComplianceDockerBenchEnabled})
		wrote = append(wrote, st.ID)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	payload, err := json.Marshal(rows)
	if err != nil {
		return nil, err
	}
	return wrote, q.UpsertPendingConfigBatch(ctx, payload)
}

// SyncPermissionChange writes pending config for a host whose reported policy.yaml changed from before:
// a new lock queues off, and a lifted CVE scanning lock stamps the host. It reports whether CVE
// scanning turned on.
func SyncPermissionChange(ctx context.Context, d *database.DB, hostID string, before []byte) (bool, error) {
	if d == nil {
		return false, nil
	}
	tx, err := d.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := d.Queries.WithTx(tx)
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('policies_write'))"); err != nil {
		return false, err
	}
	rows, err := q.ListPolicyScheduleLayers(ctx, []string{hostID})
	if err != nil || len(rows) == 0 {
		return false, err
	}
	def, defSrc, err := DefaultLayer(ctx, q)
	if err != nil {
		return false, err
	}
	now, _, _, err := FromScheduleLayers(rows[0], def, defSrc)
	if err != nil {
		return false, err
	}
	old := rows[0]
	old.AgentPermissions = before
	was, _, _, err := FromScheduleLayers(old, def, defSrc)
	if err != nil {
		return false, err
	}
	if _, err := SyncPendingConfig(ctx, q, map[string]IntegrationSettings{hostID: was.Integrations}, map[string]IntegrationSettings{hostID: now.Integrations}); err != nil {
		return false, err
	}
	return isOn(now.Integrations.VulnScanningEnabled) && !isOn(was.Integrations.VulnScanningEnabled), tx.Commit(ctx)
}

// LocksDiffer reports whether two reported policy.yaml documents differ in any allow_* key.
func LocksDiffer(a, b []byte) bool {
	x, y := parseHostLocks(a), parseHostLocks(b)
	if len(x) != len(y) {
		return true
	}
	for k, v := range x {
		if w, ok := y[k]; !ok || w != v {
			return true
		}
	}
	return false
}

// SameIntegrations reports whether two effective integration settings are identical.
func SameIntegrations(a, b IntegrationSettings) bool { return sameIntegrations(a, b) }

// NewHostMode returns the compliance mode the policies give a host that joins only groupIDs, nil when none sets one, and
// whether it comes from a policy of those groups.
func NewHostMode(ctx context.Context, q *db.Queries, groupIDs []string) (mode *string, fromGroup bool, err error) {
	l := HostLayers{}
	if l.Default, l.DefaultSrc, err = DefaultLayer(ctx, q); err != nil {
		return nil, false, err
	}
	row, err := q.GetGroupsWinningPolicySettings(ctx, groupIDs)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, false, err
	}
	if err == nil {
		s, err := Parse(row.Settings)
		if err != nil {
			return nil, false, err
		}
		l.Assigned, l.AssignedSrc = &s, Source{Kind: SourceGroup, PolicyID: row.ID, PolicyName: row.Name}
	}
	e := Combine(l)
	return e.Integrations.ComplianceMode, e.Sources["integrations.compliance_mode"].Kind == SourceGroup && e.Integrations.ComplianceMode != nil, nil
}

// NewHostCompliance is what a new host starts with where no policy sets a compliance mode.
type NewHostCompliance struct {
	// Mode is the starting mode. When Chosen, a person asked for it, so it also wins over the default policy's.
	Mode   string
	Chosen bool
}

// SettleNewHost gives a host that was just created its compliance mode, which its agent reads when it first
// connects, and queues the rest of its policy's integrations as pending config. It returns the override it stored, if any.
func SettleNewHost(ctx context.Context, d *database.DB, hostID string, start NewHostCompliance) (override []byte, err error) {
	if d == nil {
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
	rows, err := q.ListPolicyScheduleLayers(ctx, []string{hostID})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	def, defSrc, err := DefaultLayer(ctx, q)
	if err != nil {
		return nil, err
	}
	e, _, _, err := FromScheduleLayers(rows[0], def, defSrc)
	if err != nil {
		return nil, err
	}
	mode, fromPolicy := start.Mode, e.Integrations.ComplianceMode
	if fromPolicy != nil {
		mode = *fromPolicy
		if start.Chosen && mode != start.Mode && e.Sources["integrations.compliance_mode"].Kind == SourceDefault {
			mode = start.Mode
			override, err = Settings{Integrations: &IntegrationsDoc{ComplianceMode: &mode}}.Marshal()
			if err != nil {
				return nil, err
			}
			if err := q.UpsertHostPolicyOverride(ctx, db.UpsertHostPolicyOverrideParams{HostID: hostID, Settings: override}); err != nil {
				return nil, err
			}
			e.Integrations.ComplianceMode = &mode
		}
	}
	enabled, onDemand := ComplianceColumns(mode)
	if !enabled {
		onDemand = fromPolicy == nil || *fromPolicy != "scheduled"
	}
	if err := q.UpdateHostComplianceMode(ctx, db.UpdateHostComplianceModeParams{ID: hostID, ComplianceEnabled: enabled, ComplianceOnDemandOnly: onDemand}); err != nil {
		return nil, err
	}
	if err := q.DeletePendingConfig(ctx, hostID); err != nil {
		return nil, err
	}
	if _, err := SyncPendingConfig(ctx, q, nil, map[string]IntegrationSettings{hostID: e.Integrations}); err != nil {
		return nil, err
	}
	return override, tx.Commit(ctx)
}

func isOn(b *bool) bool { return b != nil && *b }

func sameBool(a, b *bool) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

func sameString(a, b *string) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

func sameInt(a, b *int32) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

func sameIntegrations(a, b IntegrationSettings) bool {
	return sameBool(a.DockerEnabled, b.DockerEnabled) && sameString(a.ComplianceMode, b.ComplianceMode) &&
		sameInt(a.ComplianceScanIntervalMinutes, b.ComplianceScanIntervalMinutes) &&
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
