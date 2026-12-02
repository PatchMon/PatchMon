package store

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
)

const (
	DefaultAutoPatchStaggerMinutes = 10
	MaxAutoPatchStaggerMinutes     = 240
)

// AutoPatchInputError describes settings the caller has to correct.
type AutoPatchInputError string

func (e AutoPatchInputError) Error() string { return string(e) }

// AutoPatchConfig is the automated patching part of a policy.
type AutoPatchConfig struct {
	Enabled        bool
	Days           string // "0,3", 0 is Sunday
	Time           string // HH:MM
	StaggerMinutes int32
	AutoReboot     bool
}

// AutoPatchChange holds the settings to change. Nil leaves one as it is.
type AutoPatchChange struct {
	Enabled        *bool
	Days           *string
	Time           *string
	StaggerMinutes *int32
	AutoReboot     *bool
}

// AutoPatchConfigOf returns the automated patching settings of a policy.
func AutoPatchConfigOf(p *db.PatchPolicy) AutoPatchConfig {
	c := AutoPatchConfig{Enabled: p.AutoPatchEnabled, StaggerMinutes: p.AutoPatchStaggerMinutes, AutoReboot: p.AutoReboot}
	if p.AutoPatchDays != nil {
		c.Days = *p.AutoPatchDays
	}
	if p.AutoPatchTime != nil {
		c.Time = *p.AutoPatchTime
	}
	return c
}

func (c AutoPatchConfig) sameSchedule(o AutoPatchConfig) bool {
	return c.Enabled == o.Enabled && c.Days == o.Days && c.Time == o.Time
}

func (c AutoPatchConfig) params(id string, now time.Time) db.UpdatePatchPolicyAutoPatchParams {
	p := db.UpdatePatchPolicyAutoPatchParams{
		ID:                      id,
		AutoPatchEnabled:        c.Enabled,
		AutoPatchStaggerMinutes: c.StaggerMinutes,
		AutoReboot:              c.AutoReboot,
		// Saving a schedule just after its time must not start it.
		AutoPatchLastSlot: pgtime.From(now),
	}
	if c.Days != "" {
		p.AutoPatchDays = &c.Days
	}
	if c.Time != "" {
		p.AutoPatchTime = &c.Time
	}
	return p
}

func (ch AutoPatchChange) apply(c AutoPatchConfig) (AutoPatchConfig, error) {
	if ch.Enabled != nil {
		c.Enabled = *ch.Enabled
	}
	if ch.AutoReboot != nil {
		c.AutoReboot = *ch.AutoReboot
	}
	if ch.Days != nil {
		days, err := normalizeAutoPatchDays(*ch.Days)
		if err != nil {
			return c, err
		}
		c.Days = days
	}
	if ch.Time != nil {
		c.Time = ""
		if strings.TrimSpace(*ch.Time) != "" {
			t, err := time.Parse("15:04", strings.TrimSpace(*ch.Time))
			if err != nil {
				return c, AutoPatchInputError("auto_patch_time must be HH:MM")
			}
			c.Time = t.Format("15:04")
		}
	}
	if ch.StaggerMinutes != nil {
		if *ch.StaggerMinutes < 1 || *ch.StaggerMinutes > MaxAutoPatchStaggerMinutes {
			return c, AutoPatchInputError(fmt.Sprintf("auto_patch_stagger_minutes must be between 1 and %d", MaxAutoPatchStaggerMinutes))
		}
		c.StaggerMinutes = *ch.StaggerMinutes
	}
	if c.Enabled && c.Days == "" {
		return c, AutoPatchInputError("auto_patch_days is required when auto_patch_enabled is true")
	}
	if c.Enabled && c.Time == "" {
		return c, AutoPatchInputError("auto_patch_time is required when auto_patch_enabled is true")
	}
	return c, nil
}

func normalizeAutoPatchDays(s string) (string, error) {
	if strings.TrimSpace(s) == "" {
		return "", nil
	}
	var days []string
	for part := range strings.SplitSeq(s, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || n < 0 || n > 6 {
			return "", AutoPatchInputError("auto_patch_days must be a comma-separated list of weekday numbers 0-6 (0=Sunday)")
		}
		days = append(days, strconv.Itoa(n))
	}
	slices.Sort(days)
	return strings.Join(slices.Compact(days), ","), nil
}

// DueSlot returns the latest scheduled instant within tolerance before now. Yesterday is
// considered too, so that a slot shortly before midnight survives the date change.
func (c AutoPatchConfig) DueSlot(now time.Time, loc *time.Location, tolerance time.Duration) (time.Time, bool) {
	t, err := time.Parse("15:04", c.Time)
	if !c.Enabled || c.Days == "" || err != nil {
		return time.Time{}, false
	}
	days := strings.Split(c.Days, ",")
	local := now.In(loc)
	for back := range 2 {
		slot := time.Date(local.Year(), local.Month(), local.Day()-back, t.Hour(), t.Minute(), 0, 0, loc)
		// The weekday comes from the calendar date: a slot in a skipped hour may be moved.
		day := time.Date(local.Year(), local.Month(), local.Day()-back, 12, 0, 0, 0, time.UTC).Weekday()
		if slices.Contains(days, strconv.Itoa(int(day))) && !now.Before(slot) && now.Sub(slot) <= tolerance {
			return slot.UTC(), true
		}
	}
	return time.Time{}, false
}

// ListAutoPatchEnabled returns the policies with automated patching on.
func (s *PatchPoliciesStore) ListAutoPatchEnabled(ctx context.Context) ([]db.PatchPolicy, error) {
	return s.db.DB(ctx).Queries.ListAutoPatchPolicies(ctx)
}

// ClaimAutoPatchSlot reports whether the caller is the one to start this slot. It is
// taken before any run exists: losing a slot to a crash beats patching twice.
func (s *PatchPoliciesStore) ClaimAutoPatchSlot(ctx context.Context, p *db.PatchPolicy, slot time.Time) (bool, error) {
	n, err := s.db.DB(ctx).Queries.ClaimAutoPatchSlot(ctx, db.ClaimAutoPatchSlotParams{
		ID: p.ID, Slot: pgtime.From(slot), Days: p.AutoPatchDays, TimeOfDay: p.AutoPatchTime,
	})
	return n == 1, err
}

// AutoPatchHostState says what automated patching does with a host of a policy.
type AutoPatchHostState string

const (
	AutoPatchHostIncluded    AutoPatchHostState = "included"
	AutoPatchHostNotAllowed  AutoPatchHostState = "not_allowed"
	AutoPatchHostUnsupported AutoPatchHostState = "unsupported"
	AutoPatchHostExcluded    AutoPatchHostState = "excluded"
	AutoPatchHostOtherPolicy AutoPatchHostState = "not_effective"
)

// AutoPatchTarget is a host a policy reaches through an assignment.
type AutoPatchTarget struct {
	db.ListAutoPatchTargetsRow
	State AutoPatchHostState
}

// AutoPatchTargets returns the hosts of a policy in the order they are patched.
func (s *PatchPoliciesStore) AutoPatchTargets(ctx context.Context, policyID string) ([]AutoPatchTarget, error) {
	rows, err := s.db.DB(ctx).Queries.ListAutoPatchTargets(ctx, policyID)
	if err != nil {
		return nil, err
	}
	out := make([]AutoPatchTarget, 0, len(rows))
	for _, row := range rows {
		state := AutoPatchHostIncluded
		effective, err := s.ResolveEffectivePolicy(ctx, row.ID)
		if err != nil {
			return nil, err
		}
		switch {
		// Manual runs let a direct assignment override an exclusion. Unattended ones do not.
		case row.Excluded:
			state = AutoPatchHostExcluded
		case effective == nil || effective.ID != policyID:
			state = AutoPatchHostOtherPolicy
		case IsWindowsOSType(row.OsType):
			state = AutoPatchHostUnsupported
		case !row.Allowed:
			state = AutoPatchHostNotAllowed
		}
		out = append(out, AutoPatchTarget{row, state})
	}
	return out, nil
}

// SetAutoPatchHostAllowed records whether a host may be patched automatically. It
// reports whether that changed anything.
func (s *PatchPoliciesStore) SetAutoPatchHostAllowed(ctx context.Context, hostID string, allowed bool, userID *string) (bool, error) {
	q := s.db.DB(ctx).Queries
	if !allowed {
		n, err := q.DisallowAutoPatchHost(ctx, hostID)
		return n > 0, err
	}
	n, err := q.AllowAutoPatchHost(ctx, db.AllowAutoPatchHostParams{HostID: hostID, EnabledByUserID: userID, CreatedAt: pgtime.Now()})
	return n > 0, err
}

// IsExcluded reports whether a host is excluded from a policy.
func (s *PatchPoliciesStore) IsExcluded(ctx context.Context, policyID, hostID string) (bool, error) {
	return s.db.DB(ctx).Queries.ExistsPatchPolicyExclusion(ctx, db.ExistsPatchPolicyExclusionParams{PatchPolicyID: policyID, HostID: hostID})
}

// IsAutoPatchHostAllowed reports whether a host may be patched automatically.
func (s *PatchPoliciesStore) IsAutoPatchHostAllowed(ctx context.Context, hostID string) (bool, error) {
	return s.db.DB(ctx).Queries.IsAutoPatchHostAllowed(ctx, hostID)
}

// HostsAwaitingAutoPatch returns the hosts with an automatic run that has not started.
func (s *PatchPoliciesStore) HostsAwaitingAutoPatch(ctx context.Context) (map[string]bool, error) {
	ids, err := s.db.DB(ctx).Queries.ListHostIDsWithPendingAutoPatchRuns(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out, nil
}
