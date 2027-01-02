package policy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/jackc/pgx/v5"
)

// Automation is the part of a host's effective policy that decides unattended patch runs and reboots.
type Automation struct {
	Schedule ScheduleSettings `json:"schedule"`
	Reboot   RebootSettings   `json:"reboot"`
}

// Automatic reports whether runs start without anyone asking.
func (a Automation) Automatic() bool {
	return a.Schedule.Trigger != "" && a.Schedule.Trigger != "manual"
}

// Reboots reports whether a run may restart the host.
func (a Automation) Reboots() bool {
	return a.Reboot.RebootPolicy != "" && a.Reboot.RebootPolicy != store.RebootPolicyNever
}

// Same reports whether the schedule and reboot settings are identical.
func (a Automation) Same(b Automation) bool {
	x, errX := json.Marshal(a)
	y, errY := json.Marshal(b)
	return errX == nil && errY == nil && string(x) == string(y)
}

// DefaultLayer reads the default policy's settings and source; with no default policy both are empty.
func DefaultLayer(ctx context.Context, q *db.Queries) (*Settings, Source, error) {
	row, err := q.GetDefaultPolicySettings(ctx)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, Source{Kind: SourceDefault}, nil
		}
		return nil, Source{}, err
	}
	s, err := Parse(row.Settings)
	if err != nil {
		return nil, Source{}, fmt.Errorf("default policy: %w", err)
	}
	return &s, Source{Kind: SourceDefault, PolicyID: row.ID, PolicyName: row.Name}, nil
}

// FromScheduleLayers combines one ListPolicyScheduleLayers row with the default layer, returning the
// effective policy and the ID and name of the policy that applies.
func FromScheduleLayers(row db.ListPolicyScheduleLayersRow, def *Settings, defSrc Source) (*Effective, string, string, error) {
	ov, err := Parse(row.OverrideSettings)
	if err != nil {
		return nil, "", "", fmt.Errorf("host override: %w", err)
	}
	l := HostLayers{Perms: row.AgentPermissions, Override: &ov, Default: def, DefaultSrc: defSrc}
	policyID, policyName := defSrc.PolicyID, defSrc.PolicyName
	if row.PolicyID != "" {
		s, err := Parse(row.PolicySettings)
		if err != nil {
			return nil, "", "", fmt.Errorf("policy %s: %w", row.PolicyID, err)
		}
		kind := SourceGroup
		if row.TargetType == "host" {
			kind = SourceHost
		}
		l.Assigned, l.AssignedSrc = &s, Source{Kind: kind, PolicyID: row.PolicyID, PolicyName: row.PolicyName}
		policyID, policyName = row.PolicyID, row.PolicyName
	}
	return Combine(l), policyID, policyName, nil
}

// TriggerFor returns the host's effective trigger, or "" when the host does not exist.
func TriggerFor(ctx context.Context, q *db.Queries, hostID string) (string, error) {
	rows, err := q.ListPolicyScheduleLayers(ctx, []string{hostID})
	if err != nil || len(rows) == 0 {
		return "", err
	}
	def, defSrc, err := DefaultLayer(ctx, q)
	if err != nil {
		return "", err
	}
	e, _, _, err := FromScheduleLayers(rows[0], def, defSrc)
	if err != nil {
		return "", err
	}
	return e.Schedule.Trigger, nil
}

// AutomationFor returns the effective automation of the hosts (every host when hostIDs is nil), read
// through q so a caller inside a transaction sees its own uncommitted changes.
func AutomationFor(ctx context.Context, q *db.Queries, hostIDs []string) (map[string]Automation, error) {
	a, _, err := AutomationAndApprovalFor(ctx, q, hostIDs)
	return a, err
}

// AutomationAndApprovalFor is AutomationFor plus each host's effective approval.approver_must_differ.
func AutomationAndApprovalFor(ctx context.Context, q *db.Queries, hostIDs []string) (map[string]Automation, map[string]bool, error) {
	if hostIDs != nil && len(hostIDs) == 0 {
		return map[string]Automation{}, map[string]bool{}, nil
	}
	rows, err := q.ListPolicyScheduleLayers(ctx, hostIDs)
	if err != nil {
		return nil, nil, err
	}
	def, defSrc, err := DefaultLayer(ctx, q)
	if err != nil {
		return nil, nil, err
	}
	ringed, err := q.ListPolicyIDsWithRings(ctx)
	if err != nil {
		return nil, nil, err
	}
	inRing := map[string]map[string]bool{}
	if len(ringed) > 0 {
		members, err := q.ListRingTargetHosts(ctx, ringed)
		if err != nil {
			return nil, nil, err
		}
		for _, p := range ringed {
			inRing[p] = map[string]bool{}
		}
		for _, m := range members {
			inRing[m.PolicyID][m.HostID] = true
		}
	}
	out := make(map[string]Automation, len(rows))
	approval := make(map[string]bool, len(rows))
	for _, row := range rows {
		e, policyID, _, err := FromScheduleLayers(row, def, defSrc)
		if err != nil {
			return nil, nil, err
		}
		a := Automation{Schedule: e.Schedule, Reboot: e.Reboot}
		if hosts, ok := inRing[policyID]; ok && !hosts[row.HostID] {
			a.Schedule.Trigger = "manual"
		}
		out[row.HostID] = a
		approval[row.HostID] = e.Approval.ApproverMustDiffer
	}
	return out, approval, nil
}

// GroupMember is the automation a new host gets when it joins only groupID, as with an enrolment token's default group,
// and whether its runs need a second approver. An empty groupID is no group, which gives the default policy's.
func GroupMember(ctx context.Context, q *db.Queries, groupID string) (a Automation, secondApprover bool, err error) {
	return groupMember(ctx, q, groupID)
}

// MemberAutomation is what a host gets from its group: its automation, and whether its runs need a second approver.
type MemberAutomation struct {
	Automation
	SecondApprover bool
}

// GroupAutomations is what a host in only one group gets, for every group, with or without hosts.
type GroupAutomations struct {
	groups map[string]MemberAutomation
	rest   MemberAutomation
}

// Member returns what a host that joins only groupID gets. An empty groupID is no group.
func (g GroupAutomations) Member(groupID string) MemberAutomation {
	if m, ok := g.groups[groupID]; ok {
		return m
	}
	return g.rest
}

// Changes calls f for no group and for every group that either knows, until f returns an error.
func (g GroupAutomations) Changes(before GroupAutomations, f func(groupID string, was, now MemberAutomation) error) error {
	ids := map[string]bool{"": true}
	for _, m := range []map[string]MemberAutomation{g.groups, before.groups} {
		for id := range m {
			ids[id] = true
		}
	}
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		if err := f(id, before.Member(id), g.Member(id)); err != nil {
			return err
		}
	}
	return nil
}

// GroupAutomationsNow reads the assignments and rings through q, so a caller inside a transaction sees its own changes. In
// a policy with rings, a group that is in none of them patches nothing on its own.
func GroupAutomationsNow(ctx context.Context, q *db.Queries) (GroupAutomations, error) {
	g := GroupAutomations{groups: map[string]MemberAutomation{}}
	def, defSrc, err := DefaultLayer(ctx, q)
	if err != nil {
		return g, err
	}
	rows, err := q.ListGroupsWinningPolicies(ctx)
	if err != nil {
		return g, err
	}
	ringed, err := q.ListPolicyIDsWithRings(ctx)
	if err != nil {
		return g, err
	}
	targets, err := q.ListRingTargetGroups(ctx)
	if err != nil {
		return g, err
	}
	inRing := make(map[db.ListRingTargetGroupsRow]bool, len(targets))
	for _, t := range targets {
		inRing[t] = true
	}
	member := func(assigned *Settings, policyID, groupID string) MemberAutomation {
		e := Combine(HostLayers{Assigned: assigned, Default: def})
		m := MemberAutomation{Automation{Schedule: e.Schedule, Reboot: e.Reboot}, e.Approval.ApproverMustDiffer}
		if slices.Contains(ringed, policyID) && !inRing[db.ListRingTargetGroupsRow{PolicyID: policyID, GroupID: groupID}] {
			m.Schedule.Trigger = "manual"
		}
		return m
	}
	g.rest = member(nil, defSrc.PolicyID, "")
	for _, t := range targets {
		if t.PolicyID == defSrc.PolicyID {
			g.groups[t.GroupID] = member(nil, t.PolicyID, t.GroupID)
		}
	}
	for _, r := range rows {
		var s Settings
		if err := json.Unmarshal(r.Settings, &s); err != nil {
			slog.Warn("policies: a policy's settings cannot be read", "policy_id", r.PolicyID, "error", err)
		}
		g.groups[r.GroupID] = member(&s, r.PolicyID, r.GroupID)
	}
	return g, nil
}

// GroupMemberLoosensApproval reports whether a new host that joins only groupID loses the default policy's
// approval.approver_must_differ.
func GroupMemberLoosensApproval(ctx context.Context, q *db.Queries, groupID string) (bool, error) {
	_, withGroup, err := groupMember(ctx, q, groupID)
	if err != nil || withGroup {
		return false, err
	}
	def, _, err := DefaultLayer(ctx, q)
	if err != nil {
		return false, err
	}
	return Combine(HostLayers{Default: def}).Approval.ApproverMustDiffer, nil
}

func groupMember(ctx context.Context, q *db.Queries, groupID string) (Automation, bool, error) {
	def, defSrc, err := DefaultLayer(ctx, q)
	if err != nil {
		return Automation{}, false, err
	}
	l := HostLayers{Default: def, DefaultSrc: defSrc}
	row, err := q.GetGroupWinningPolicySettings(ctx, groupID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return Automation{}, false, err
	default:
		s, err := Parse(row.Settings)
		if err != nil {
			return Automation{}, false, fmt.Errorf("policy %s: %w", row.ID, err)
		}
		l.Assigned, l.AssignedSrc = &s, Source{Kind: SourceGroup, PolicyID: row.ID, PolicyName: row.Name}
	}
	e := Combine(l)
	return Automation{Schedule: e.Schedule, Reboot: e.Reboot}, e.Approval.ApproverMustDiffer, nil
}

// Document is the run_options sent to the agent with a run, or nil when every option is at its default.
func (o RunOptions) Document() []byte {
	if !o.Autoremove && !o.Purge && !o.CleanCache && (o.AptLockWaitSeconds == nil || *o.AptLockWaitSeconds == 0) {
		return nil
	}
	b, err := json.Marshal(o)
	if err != nil {
		return nil
	}
	return b
}
