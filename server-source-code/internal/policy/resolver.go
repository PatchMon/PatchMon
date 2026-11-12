// Package policy resolves the effective policy for a host: host override, then the
// winning assigned policy, then the default policy, with policy.yaml locks applied last.
package policy

import (
	"context"
	"encoding/json"
	"errors"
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
	Confold            bool   `json:"confold"`
	AptLockWaitSeconds *int32 `json:"apt_lock_wait_seconds"`
}

// IntegrationSettings are the effective integration states; nil means leave the host as it is.
type IntegrationSettings struct {
	DockerEnabled       *bool   `json:"docker_enabled"`
	ComplianceMode      *string `json:"compliance_mode"`
	OpenSCAPEnabled     *bool   `json:"openscap_enabled"`
	DockerBenchEnabled  *bool   `json:"docker_bench_enabled"`
	VulnScanningEnabled *bool   `json:"vuln_scanning_enabled"`
}

// Effective is a host's resolved policy.
type Effective struct {
	Schedule     ScheduleSettings    `json:"schedule"`
	Reboot       RebootSettings      `json:"reboot"`
	RunOptions   RunOptions          `json:"run_options"`
	Integrations IntegrationSettings `json:"integrations"`
	// Sources is keyed by field path, e.g. "integrations.docker_enabled".
	Sources map[string]Source `json:"sources"`
	// HostLocks maps each policy.yaml allow_* key the agent reported to whether the host allows it.
	HostLocks map[string]bool `json:"host_locks"`
}

// Store is what the resolver reads.
type Store interface {
	DefaultPolicy(ctx context.Context) (*db.GetDefaultPolicyRow, error)
	AssignedPolicyForHost(ctx context.Context, hostID string) (*db.GetAssignedPolicyForHostRow, error)
	PolicySettings(ctx context.Context, policyID string) (*db.GetPolicySettingsRow, error)
	HostOverride(ctx context.Context, hostID string) (*db.HostPolicyOverride, error)
	HostAgentPermissions(ctx context.Context, hostID string) ([]byte, bool, error)
	VulnScanningEnabledFor(ctx context.Context, hostIDs []string) (map[string]bool, error)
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
	row *db.GetPolicySettingsRow
}

// ForHost returns the effective policy for hostID.
func (r *Resolver) ForHost(ctx context.Context, hostID string) (*Effective, error) {
	perms, found, err := r.store.HostAgentPermissions(ctx, hostID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrHostNotFound
	}
	ov, err := r.store.HostOverride(ctx, hostID)
	if err != nil {
		return nil, err
	}

	var def, win *layer
	if d, err := r.store.DefaultPolicy(ctx); err != nil {
		return nil, err
	} else if d != nil {
		row, err := r.store.PolicySettings(ctx, d.ID)
		if err != nil {
			return nil, err
		}
		if row != nil {
			def = &layer{src: Source{Kind: SourceDefault, PolicyID: d.ID, PolicyName: d.Name}, row: row}
		}
	}
	if a, err := r.store.AssignedPolicyForHost(ctx, hostID); err != nil {
		return nil, err
	} else if a != nil {
		row, err := r.store.PolicySettings(ctx, a.ID)
		if err != nil {
			return nil, err
		}
		if row != nil {
			src := Source{Kind: SourceHost, PolicyID: a.ID, PolicyName: a.Name}
			if a.TargetType == "group" {
				src = Source{Kind: SourceGroup, PolicyID: a.ID, PolicyName: a.Name, GroupID: a.GroupID, GroupName: a.GroupName}
			}
			win = &layer{src: src, row: row}
		}
	}
	if win == nil {
		win = def
	}
	if win == nil {
		win = &layer{src: Source{Kind: SourceDefault}, row: &db.GetPolicySettingsRow{}}
	}
	if ov == nil {
		ov = &db.HostPolicyOverride{}
	}

	e := &Effective{Sources: map[string]Source{}, HostLocks: parseHostLocks(perms)}
	w, src := win.row, win.src
	hostSrc := Source{Kind: SourceHost}

	val(e, "schedule.trigger", &e.Schedule.Trigger, or(w.Trigger, "manual"), src, ov.Trigger)
	opt(e, "schedule.delay_minutes", &e.Schedule.DelayMinutes, w.DelayMinutes, src, ov.DelayMinutes)
	opt(e, "schedule.recurrence", &e.Schedule.Recurrence, w.Recurrence, src, ov.Recurrence)
	e.Schedule.Weekdays, e.Sources["schedule.weekdays"] = w.Weekdays, src
	if ov.Weekdays != nil {
		e.Schedule.Weekdays, e.Sources["schedule.weekdays"] = ov.Weekdays, hostSrc
	}
	opt(e, "schedule.monthday", &e.Schedule.Monthday, w.Monthday, src, ov.Monthday)
	opt(e, "schedule.window_start", &e.Schedule.WindowStart, w.WindowStart, src, ov.WindowStart)
	opt(e, "schedule.window_minutes", &e.Schedule.WindowMinutes, w.WindowMinutes, src, ov.WindowMinutes)
	opt(e, "schedule.timezone", &e.Schedule.Timezone, w.Timezone, src, ov.Timezone)
	val(e, "schedule.scope", &e.Schedule.Scope, or(w.Scope, "all"), src, ov.Scope)
	val(e, "schedule.approval", &e.Schedule.Approval, or(w.Approval, "auto"), src, ov.Approval)
	val(e, "schedule.patch_delay_type", &e.Schedule.PatchDelayType, or(w.PatchDelayType, "immediate"), src, ov.PatchDelayType)
	opt(e, "schedule.fixed_time_utc", &e.Schedule.FixedTimeUTC, w.FixedTimeUtc, src, ov.FixedTimeUtc)

	val(e, "reboot.reboot_policy", &e.Reboot.RebootPolicy, or(w.RebootPolicy, "never"), src, ov.RebootPolicy)
	val(e, "reboot.wait_minutes", &e.Reboot.WaitMinutes, or(w.RebootWaitMinutes, 0), src, ov.RebootWaitMinutes)

	val(e, "run_options.autoremove", &e.RunOptions.Autoremove, or(w.Autoremove, false), src, ov.Autoremove)
	val(e, "run_options.purge", &e.RunOptions.Purge, or(w.Purge, false), src, ov.Purge)
	val(e, "run_options.clean_cache", &e.RunOptions.CleanCache, or(w.CleanCache, false), src, ov.CleanCache)
	val(e, "run_options.confold", &e.RunOptions.Confold, or(w.Confold, false), src, ov.Confold)
	opt(e, "run_options.apt_lock_wait_seconds", &e.RunOptions.AptLockWaitSeconds, w.AptLockWaitSeconds, src, ov.AptLockWaitSeconds)

	integ := func(key string, dst **bool, pick func(*db.GetPolicySettingsRow) *bool, ovv *bool) {
		v, s := inherit(win, def, pick)
		opt(e, key, dst, v, s, ovv)
	}
	integ("integrations.docker_enabled", &e.Integrations.DockerEnabled, func(r *db.GetPolicySettingsRow) *bool { return r.DockerEnabled }, ov.DockerEnabled)
	integ("integrations.openscap_enabled", &e.Integrations.OpenSCAPEnabled, func(r *db.GetPolicySettingsRow) *bool { return r.OpenscapEnabled }, ov.OpenscapEnabled)
	integ("integrations.docker_bench_enabled", &e.Integrations.DockerBenchEnabled, func(r *db.GetPolicySettingsRow) *bool { return r.DockerBenchEnabled }, ov.DockerBenchEnabled)
	integ("integrations.vuln_scanning_enabled", &e.Integrations.VulnScanningEnabled, func(r *db.GetPolicySettingsRow) *bool { return r.VulnScanningEnabled }, ov.VulnScanningEnabled)
	mode, modeSrc := inherit(win, def, func(r *db.GetPolicySettingsRow) *string { return r.ComplianceMode })
	opt(e, "integrations.compliance_mode", &e.Integrations.ComplianceMode, mode, modeSrc, ov.ComplianceMode)

	e.applyHostLocks()
	return e, nil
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

// inherit takes the winning policy's value, falling back to the default policy's when it is unset.
func inherit[T any](win, def *layer, pick func(*db.GetPolicySettingsRow) *T) (*T, Source) {
	if v := pick(win.row); v != nil || def == nil || win == def {
		return v, win.src
	}
	return pick(def.row), def.src
}

func val[T any](e *Effective, key string, dst *T, base T, src Source, ov *T) {
	*dst, e.Sources[key] = base, src
	if ov != nil {
		*dst, e.Sources[key] = *ov, Source{Kind: SourceHost}
	}
}

func opt[T any](e *Effective, key string, dst **T, base *T, src Source, ov *T) {
	*dst, e.Sources[key] = base, src
	if ov != nil {
		*dst, e.Sources[key] = ov, Source{Kind: SourceHost}
	}
}

func or[T any](p *T, fallback T) T {
	if p == nil {
		return fallback
	}
	return *p
}
