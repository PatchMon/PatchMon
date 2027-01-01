// Package policy resolves the effective policy for a host: host override, then the
// winning assigned policy, then the default policy, with policy.yaml locks applied last.
package policy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy/vulngate"
)

// Source kinds.
const (
	SourceHost     = "host"
	SourceGroup    = "group"
	SourceDefault  = "default"
	SourceHostLock = "host_lock"
	// SourceAlertSettings is the global alert settings, beneath the default policy.
	SourceAlertSettings = "alert_settings"
)

// ErrHostNotFound is returned by ForHost when the host does not exist in the request's context.
var ErrHostNotFound = errors.New("host not found")

// Source says where an effective value came from. A host source with a PolicyID is a policy
// assigned directly to the host; without one it is the host's own override.
type Source struct {
	Kind       string `json:"kind"`
	PolicyID   string `json:"policy_id,omitempty"`
	PolicyName string `json:"policy_name,omitempty"`
	GroupID    string `json:"group_id,omitempty"`
	GroupName  string `json:"group_name,omitempty"`
}

// ScheduleSettings is the effective patch schedule.
type ScheduleSettings struct {
	Trigger        string  `json:"trigger"`
	DelayMinutes   *int32  `json:"delay_minutes"`
	Recurrence     *string `json:"recurrence"`
	Weekdays       []int32 `json:"weekdays"`
	Monthday       *int32  `json:"monthday"`
	WindowStart    *string `json:"window_start"`
	WindowMinutes  *int32  `json:"window_minutes"`
	Timezone       *string `json:"timezone"`
	Scope          string  `json:"scope"`
	Approval       string  `json:"approval"`
	PatchDelayType string  `json:"patch_delay_type"`
	FixedTimeUTC   *string `json:"fixed_time_utc"`
	MaxConcurrent  int32   `json:"max_concurrent"`
	StaggerSeconds int32   `json:"stagger_seconds"`
	// AllowMajorOSUpgrade lets rollout rings install macOS major upgrades.
	AllowMajorOSUpgrade bool   `json:"allow_major_os_upgrade"`
	Nth                 *Nth   `json:"nth"`
	Weekday             *int32 `json:"weekday"`
	OffsetDays          *int32 `json:"offset_days"`
	// ManualDelayMinutes and ManualFixedTime are the number or time of PatchDelayType. They come from the layer
	// that sets the type, unlike DelayMinutes, which the on_available_delay trigger uses.
	ManualDelayMinutes *int32  `json:"manual_delay_minutes"`
	ManualFixedTime    *string `json:"manual_fixed_time"`
}

// ApprovalSettings is who may approve a run that waits for approval.
type ApprovalSettings struct {
	ApproverMustDiffer bool `json:"approver_must_differ"`
}

// RebootSettings is the effective reboot behaviour after a patch run.
type RebootSettings struct {
	RebootPolicy string `json:"reboot_policy"`
	WaitMinutes  int32  `json:"wait_minutes"`
}

// RunOptions are the effective package manager options for a patch run.
type RunOptions struct {
	Autoremove         bool   `json:"autoremove"`
	Purge              bool   `json:"purge"`
	CleanCache         bool   `json:"clean_cache"`
	AptLockWaitSeconds *int32 `json:"apt_lock_wait_seconds"`
}

// IntegrationSettings are the effective integration states; nil means leave the host as it is.
type IntegrationSettings struct {
	DockerEnabled                 *bool   `json:"docker_enabled"`
	ComplianceMode                *string `json:"compliance_mode"`
	ComplianceScanIntervalMinutes *int32  `json:"compliance_scan_interval_minutes"`
	OpenSCAPEnabled               *bool   `json:"openscap_enabled"`
	DockerBenchEnabled            *bool   `json:"docker_bench_enabled"`
	VulnScanningEnabled           *bool   `json:"vuln_scanning_enabled"`
}

// ReportingSettings are the effective host-down alert settings; nil means the global alert settings decide.
type ReportingSettings struct {
	HostDownAlerts           *bool  `json:"host_down_alerts"`
	HostDownThresholdSeconds *int32 `json:"host_down_threshold_seconds"`
}

// Effective is a host's resolved policy.
type Effective struct {
	Schedule     ScheduleSettings    `json:"schedule"`
	Reboot       RebootSettings      `json:"reboot"`
	RunOptions   RunOptions          `json:"run_options"`
	Integrations IntegrationSettings `json:"integrations"`
	Approval     ApprovalSettings    `json:"approval"`
	Reporting    ReportingSettings   `json:"reporting"`
	Actions      []ActionDoc         `json:"actions"`
	// Sources is keyed by field path, e.g. "integrations.docker_enabled".
	Sources map[string]Source `json:"sources"`
	// WinningPolicy is the policy that applies to the host, whether or not it sets any field.
	WinningPolicy WinningPolicy `json:"winning_policy"`
	// HostLocks maps each policy.yaml allow_* key the agent reported to whether the host allows it.
	HostLocks map[string]bool `json:"host_locks"`
}

// WinningPolicy names the policy a host gets and how: "host" or "group" assignment, or "default".
type WinningPolicy struct {
	ID        string `json:"id,omitempty"`
	Name      string `json:"name,omitempty"`
	Via       string `json:"via"`
	GroupID   string `json:"group_id,omitempty"`
	GroupName string `json:"group_name,omitempty"`
}

// Store is what the resolver reads.
type Store interface {
	DefaultPolicy(ctx context.Context) (*db.GetDefaultPolicyRow, error)
	AssignedPolicyForHost(ctx context.Context, hostID string) (*db.GetAssignedPolicyForHostRow, error)
	PolicySettings(ctx context.Context, policyID string) (*db.GetPolicySettingsRow, error)
	HostOverride(ctx context.Context, hostID string) (*db.HostPolicyOverride, error)
	HostAgentPermissions(ctx context.Context, hostID string) ([]byte, bool, error)
	VulnScanningEnabledFor(ctx context.Context, hostIDs []string) (map[string]bool, error)
	ApprovalLayers(ctx context.Context, hostIDs []string) ([]db.ListPolicyApprovalLayersRow, error)
}

// Resolver resolves policies against the database of the request's context.
type Resolver struct {
	store Store
}

var _ vulngate.VulnScanGate = (*Resolver)(nil)

// NewResolver creates a resolver.
func NewResolver(s Store) *Resolver {
	return &Resolver{store: s}
}

type layer struct {
	src Source
	s   *Settings
}

func (r *Resolver) policyLayer(ctx context.Context, id string, src Source) (*layer, error) {
	row, err := r.store.PolicySettings(ctx, id)
	if err != nil || row == nil {
		return nil, err
	}
	s, err := Parse(row.Settings)
	if err != nil {
		return nil, fmt.Errorf("policy %s: %w", id, err)
	}
	return &layer{src: src, s: &s}, nil
}

// ForHost returns the effective policy for hostID. Each field comes from the first layer that
// sets it: the host override, the winning assigned policy, the default policy, then a built-in.
func (r *Resolver) ForHost(ctx context.Context, hostID string) (*Effective, error) {
	return r.forHost(ctx, hostID, true)
}

// InheritedLayers returns the documents a host override sits on, highest first: the winning assigned policy,
// then the default policy.
func (r *Resolver) InheritedLayers(ctx context.Context, hostID string) ([]*Settings, error) {
	var out []*Settings
	if a, err := r.store.AssignedPolicyForHost(ctx, hostID); err != nil {
		return nil, err
	} else if a != nil {
		l, err := r.policyLayer(ctx, a.ID, Source{})
		if err != nil {
			return nil, err
		}
		if l != nil {
			out = append(out, l.s)
		}
	}
	if d, err := r.store.DefaultPolicy(ctx); err != nil {
		return nil, err
	} else if d != nil {
		l, err := r.policyLayer(ctx, d.ID, Source{})
		if err != nil {
			return nil, err
		}
		if l != nil {
			out = append(out, l.s)
		}
	}
	return out, nil
}

// InheritedForHost resolves hostID as if it had no override: what the override would inherit.
func (r *Resolver) InheritedForHost(ctx context.Context, hostID string) (*Effective, error) {
	return r.forHost(ctx, hostID, false)
}

func (r *Resolver) forHost(ctx context.Context, hostID string, withOverride bool) (*Effective, error) {
	perms, found, err := r.store.HostAgentPermissions(ctx, hostID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrHostNotFound
	}

	var layers []*layer
	if withOverride {
		ov, err := r.store.HostOverride(ctx, hostID)
		if err != nil {
			return nil, err
		}
		if ov != nil {
			s, err := Parse(ov.Settings)
			if err != nil {
				return nil, fmt.Errorf("host override: %w", err)
			}
			layers = append(layers, &layer{src: Source{Kind: SourceHost}, s: &s})
		}
	}
	if a, err := r.store.AssignedPolicyForHost(ctx, hostID); err != nil {
		return nil, err
	} else if a != nil {
		src := Source{Kind: SourceHost, PolicyID: a.ID, PolicyName: a.Name}
		if a.TargetType == "group" {
			src = Source{Kind: SourceGroup, PolicyID: a.ID, PolicyName: a.Name, GroupID: a.GroupID, GroupName: a.GroupName}
		}
		l, err := r.policyLayer(ctx, a.ID, src)
		if err != nil {
			return nil, err
		}
		if l != nil {
			layers = append(layers, l)
		}
	}
	builtin := Source{Kind: SourceDefault}
	if d, err := r.store.DefaultPolicy(ctx); err != nil {
		return nil, err
	} else if d != nil {
		builtin = Source{Kind: SourceDefault, PolicyID: d.ID, PolicyName: d.Name}
		l, err := r.policyLayer(ctx, d.ID, builtin)
		if err != nil {
			return nil, err
		}
		if l != nil {
			layers = append(layers, l)
		}
	}

	return combine(layers, builtin, perms), nil
}

// ApproverMustDifferFor is ForHost's approval.approver_must_differ for many hosts, read in three queries.
// Hosts that do not exist, and hosts whose override or policy cannot be read, are left out.
func (r *Resolver) ApproverMustDifferFor(ctx context.Context, hostIDs []string) (map[string]bool, error) {
	out := make(map[string]bool, len(hostIDs))
	if len(hostIDs) == 0 {
		return out, nil
	}
	rows, err := r.store.ApprovalLayers(ctx, hostIDs)
	if err != nil {
		return nil, err
	}
	l := HostLayers{DefaultSrc: Source{Kind: SourceDefault}}
	if d, err := r.store.DefaultPolicy(ctx); err != nil {
		return nil, err
	} else if d != nil {
		l.DefaultSrc = Source{Kind: SourceDefault, PolicyID: d.ID, PolicyName: d.Name}
		def, err := r.policyLayer(ctx, d.ID, l.DefaultSrc)
		if err != nil {
			return nil, err
		}
		if def != nil {
			l.Default = def.s
		}
	}
	for _, row := range rows {
		ov, err := Parse(row.OverrideSettings)
		if err != nil {
			continue
		}
		h := l
		h.Perms, h.Override, h.Assigned = row.AgentPermissions, &ov, nil
		if row.PolicyID != "" {
			s, err := Parse(row.PolicySettings)
			if err != nil {
				continue
			}
			kind := SourceGroup
			if row.TargetType == "host" {
				kind = SourceHost
			}
			h.Assigned, h.AssignedSrc = &s, Source{Kind: kind, PolicyID: row.PolicyID, PolicyName: row.PolicyName}
		}
		out[row.HostID] = Combine(h).Approval.ApproverMustDiffer
	}
	return out, nil
}

// HostLayers are the documents that decide one host's policy, for resolving many hosts from one query.
type HostLayers struct {
	Perms       []byte
	Override    *Settings
	Assigned    *Settings
	AssignedSrc Source
	Default     *Settings
	DefaultSrc  Source
}

// Combine resolves a host from its layers exactly as ForHost does.
func Combine(l HostLayers) *Effective {
	var layers []*layer
	if l.Override != nil {
		layers = append(layers, &layer{src: Source{Kind: SourceHost}, s: l.Override})
	}
	if l.Assigned != nil {
		layers = append(layers, &layer{src: l.AssignedSrc, s: l.Assigned})
	}
	builtin := l.DefaultSrc
	if builtin.Kind == "" {
		builtin = Source{Kind: SourceDefault}
	}
	if l.Default != nil {
		layers = append(layers, &layer{src: builtin, s: l.Default})
	}
	return combine(layers, builtin, l.Perms)
}

func combine(layers []*layer, builtin Source, perms []byte) *Effective {
	e := &Effective{Sources: map[string]Source{}, HostLocks: parseHostLocks(perms)}
	f := fields{e: e, layers: layers, builtin: builtin}
	win := builtin
	for _, l := range layers {
		if l.src.PolicyID != "" {
			win = l.src
			break
		}
	}
	e.WinningPolicy = WinningPolicy{ID: win.PolicyID, Name: win.PolicyName, Via: win.Kind, GroupID: win.GroupID, GroupName: win.GroupName}

	val(f, "schedule.trigger", &e.Schedule.Trigger, "manual", func(s *Settings) *string { return s.schedule().Trigger })
	opt(f, "schedule.delay_minutes", &e.Schedule.DelayMinutes, func(s *Settings) *int32 { return s.schedule().DelayMinutes })
	opt(f, "schedule.recurrence", &e.Schedule.Recurrence, func(s *Settings) *string { return s.schedule().Recurrence })
	if w, src := first(f, func(s *Settings) *[]int32 { return s.schedule().Weekdays }); w != nil {
		e.Schedule.Weekdays, e.Sources["schedule.weekdays"] = *w, src
	} else {
		e.Sources["schedule.weekdays"] = src
	}
	opt(f, "schedule.monthday", &e.Schedule.Monthday, func(s *Settings) *int32 { return s.schedule().Monthday })
	opt(f, "schedule.window_start", &e.Schedule.WindowStart, func(s *Settings) *string { return s.schedule().WindowStart })
	opt(f, "schedule.window_minutes", &e.Schedule.WindowMinutes, func(s *Settings) *int32 { return s.schedule().WindowMinutes })
	opt(f, "schedule.timezone", &e.Schedule.Timezone, func(s *Settings) *string { return s.schedule().Timezone })
	val(f, "schedule.scope", &e.Schedule.Scope, "all", func(s *Settings) *string { return s.schedule().Scope })
	val(f, "schedule.approval", &e.Schedule.Approval, "auto", func(s *Settings) *string { return s.schedule().Approval })
	val(f, "schedule.patch_delay_type", &e.Schedule.PatchDelayType, "immediate", func(s *Settings) *string { return s.schedule().PatchDelayType })
	opt(f, "schedule.fixed_time_utc", &e.Schedule.FixedTimeUTC, func(s *Settings) *string { return s.schedule().FixedTimeUTC })
	docs := make([]*Settings, len(layers))
	for i, l := range layers {
		docs[i] = l.s
	}
	_, e.Schedule.ManualDelayMinutes, e.Schedule.ManualFixedTime = manualFields(docs)
	val(f, "schedule.max_concurrent", &e.Schedule.MaxConcurrent, DefaultMaxConcurrent, func(s *Settings) *int32 { return s.schedule().MaxConcurrent })
	val(f, "schedule.stagger_seconds", &e.Schedule.StaggerSeconds, 0, func(s *Settings) *int32 { return s.schedule().StaggerSeconds })
	val(f, "schedule.allow_major_os_upgrade", &e.Schedule.AllowMajorOSUpgrade, false, func(s *Settings) *bool { return s.schedule().AllowMajorOSUpgrade })
	opt(f, "schedule.nth", &e.Schedule.Nth, func(s *Settings) *Nth { return s.schedule().Nth })
	opt(f, "schedule.weekday", &e.Schedule.Weekday, func(s *Settings) *int32 { return s.schedule().Weekday })
	opt(f, "schedule.offset_days", &e.Schedule.OffsetDays, func(s *Settings) *int32 { return s.schedule().OffsetDays })
	val(f, "approval.approver_must_differ", &e.Approval.ApproverMustDiffer, false, func(s *Settings) *bool { return s.approval().ApproverMustDiffer })
	if !e.Approval.ApproverMustDiffer && e.Sources["approval.approver_must_differ"].Kind == SourceHost && e.Sources["approval.approver_must_differ"].PolicyID == "" && len(layers) > 1 {
		inherited := fields{e: e, layers: layers[1:], builtin: builtin}
		if v, src := first(inherited, func(s *Settings) *bool { return s.approval().ApproverMustDiffer }); v != nil && *v {
			e.Approval.ApproverMustDiffer, e.Sources["approval.approver_must_differ"] = true, src
		}
	}

	e.Actions = []ActionDoc{}
	if a, src := first(f, func(s *Settings) *[]ActionDoc { return s.Actions }); a != nil {
		e.Actions, e.Sources["actions"] = append(e.Actions, *a...), src
	} else {
		e.Sources["actions"] = src
	}

	val(f, "reboot.reboot_policy", &e.Reboot.RebootPolicy, "never", func(s *Settings) *string { return s.reboot().RebootPolicy })
	val(f, "reboot.wait_minutes", &e.Reboot.WaitMinutes, 0, func(s *Settings) *int32 { return s.reboot().WaitMinutes })

	val(f, "run_options.autoremove", &e.RunOptions.Autoremove, false, func(s *Settings) *bool { return s.runOptions().Autoremove })
	val(f, "run_options.purge", &e.RunOptions.Purge, false, func(s *Settings) *bool { return s.runOptions().Purge })
	val(f, "run_options.clean_cache", &e.RunOptions.CleanCache, false, func(s *Settings) *bool { return s.runOptions().CleanCache })
	opt(f, "run_options.apt_lock_wait_seconds", &e.RunOptions.AptLockWaitSeconds, func(s *Settings) *int32 { return s.runOptions().AptLockWaitSeconds })

	opt(f, "integrations.docker_enabled", &e.Integrations.DockerEnabled, func(s *Settings) *bool { return s.integrations().DockerEnabled })
	opt(f, "integrations.compliance_mode", &e.Integrations.ComplianceMode, func(s *Settings) *string { return s.integrations().ComplianceMode })
	opt(f, "integrations.compliance_scan_interval_minutes", &e.Integrations.ComplianceScanIntervalMinutes, func(s *Settings) *int32 { return s.integrations().ComplianceScanIntervalMinutes })
	opt(f, "integrations.openscap_enabled", &e.Integrations.OpenSCAPEnabled, func(s *Settings) *bool { return s.integrations().OpenSCAPEnabled })
	opt(f, "integrations.docker_bench_enabled", &e.Integrations.DockerBenchEnabled, func(s *Settings) *bool { return s.integrations().DockerBenchEnabled })
	opt(f, "integrations.vuln_scanning_enabled", &e.Integrations.VulnScanningEnabled, func(s *Settings) *bool { return s.integrations().VulnScanningEnabled })

	opt(f, "reporting.host_down_alerts", &e.Reporting.HostDownAlerts, func(s *Settings) *bool { return s.reporting().HostDownAlerts })
	opt(f, "reporting.host_down_threshold_seconds", &e.Reporting.HostDownThresholdSeconds, func(s *Settings) *int32 { return s.reporting().HostDownThresholdSeconds })
	if e.Reporting.HostDownAlerts == nil {
		e.Sources["reporting.host_down_alerts"] = Source{Kind: SourceAlertSettings}
	}
	if e.Reporting.HostDownThresholdSeconds == nil {
		e.Sources["reporting.host_down_threshold_seconds"] = Source{Kind: SourceAlertSettings}
	}

	e.applyHostLocks()
	return e
}

func (e *Effective) applyHostLocks() {
	lock := Source{Kind: SourceHostLock}
	off, never, offMode := false, "never", "off"
	if e.forbids("allow_docker_socket") {
		e.Integrations.DockerEnabled, e.Sources["integrations.docker_enabled"] = &off, lock
	}
	if e.forbids("allow_compliance") {
		e.Integrations.ComplianceMode, e.Sources["integrations.compliance_mode"] = &offMode, lock
		e.Integrations.OpenSCAPEnabled, e.Sources["integrations.openscap_enabled"] = &off, lock
		e.Integrations.DockerBenchEnabled, e.Sources["integrations.docker_bench_enabled"] = &off, lock
	}
	if e.forbids("allow_vuln_inventory") {
		e.Integrations.VulnScanningEnabled, e.Sources["integrations.vuln_scanning_enabled"] = &off, lock
	}
	if e.forbids("allow_reboot") {
		e.Reboot.RebootPolicy, e.Sources["reboot.reboot_policy"] = never, lock
	}
	if e.forbids("allow_package_cleanup") {
		e.RunOptions.Autoremove, e.Sources["run_options.autoremove"] = false, lock
		e.RunOptions.Purge, e.Sources["run_options.purge"] = false, lock
		e.RunOptions.CleanCache, e.Sources["run_options.clean_cache"] = false, lock
	}
	if e.forbids("allow_package_purge") {
		e.RunOptions.Purge, e.Sources["run_options.purge"] = false, lock
	}
}

func (e *Effective) forbids(key string) bool {
	allowed, ok := e.HostLocks[key]
	return ok && !allowed
}

// VulnScanningEnabled implements vulngate.VulnScanGate.
func (r *Resolver) VulnScanningEnabled(ctx context.Context, hostID string) (bool, error) {
	m, err := r.store.VulnScanningEnabledFor(ctx, []string{hostID})
	if err != nil {
		return false, err
	}
	return m[hostID], nil
}

// VulnScanningEnabledFor implements vulngate.VulnScanGate.
func (r *Resolver) VulnScanningEnabledFor(ctx context.Context, hostIDs []string) (map[string]bool, error) {
	m, err := r.store.VulnScanningEnabledFor(ctx, hostIDs)
	if err != nil {
		return nil, err
	}
	return m, nil
}

func parseHostLocks(perms []byte) map[string]bool {
	locks := map[string]bool{}
	if len(perms) == 0 {
		return locks
	}
	var raw map[string]any
	if err := json.Unmarshal(perms, &raw); err != nil {
		return locks
	}
	for k, v := range raw {
		if b, ok := v.(bool); ok && strings.HasPrefix(k, "allow_") {
			locks[k] = b
		}
	}
	return locks
}

type fields struct {
	e       *Effective
	layers  []*layer
	builtin Source
}

func first[T any](f fields, get func(*Settings) *T) (*T, Source) {
	for _, l := range f.layers {
		if v := get(l.s); v != nil {
			return v, l.src
		}
	}
	return nil, f.builtin
}

func val[T any](f fields, key string, dst *T, fallback T, get func(*Settings) *T) {
	v, src := first(f, get)
	if v == nil {
		v = &fallback
	}
	*dst, f.e.Sources[key] = *v, src
}

func opt[T any](f fields, key string, dst **T, get func(*Settings) *T) {
	*dst, f.e.Sources[key] = first(f, get)
}
