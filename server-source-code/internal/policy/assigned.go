package policy

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

// GuardedSettings are the sections a policy change needs can_manage_hosts for.
type GuardedSettings struct {
	Integrations IntegrationSettings
	Reporting    ReportingSettings
}

// AssignedSections is what the policy assignments say about the guarded sections, whether or not their groups have hosts.
type AssignedSections struct {
	// own holds each assignment's sections, members what a host in only that group gets.
	own     map[assignmentKey]GuardedSettings
	members map[string]GuardedSettings
	rest    GuardedSettings
}

type assignmentKey struct{ targetType, targetID, policyID string }

// SameIntegrations reports whether no assignment gives, changes or removes integrations, and no group's result differs. If
// not, it names a group that differs, or "" when the difference is not in a group.
func (a AssignedSections) SameIntegrations(o AssignedSections) (bool, string) {
	return a.same(o, func(x, y GuardedSettings) bool { return sameIntegrations(x.Integrations, y.Integrations) })
}

// SameReporting is SameIntegrations for the reporting section.
func (a AssignedSections) SameReporting(o AssignedSections) (bool, string) {
	return a.same(o, func(x, y GuardedSettings) bool { return sameReporting(x.Reporting, y.Reporting) })
}

func (a AssignedSections) same(o AssignedSections, eq func(x, y GuardedSettings) bool) (bool, string) {
	if !eq(a.rest, o.rest) {
		return false, ""
	}
	for _, m := range []map[assignmentKey]GuardedSettings{a.own, o.own} {
		for k := range m {
			if !eq(a.own[k], o.own[k]) {
				if k.targetType == "group" {
					return false, k.targetID
				}
				return false, ""
			}
		}
	}
	for _, m := range []map[string]GuardedSettings{a.members, o.members} {
		for g := range m {
			if !eq(a.Member(g), o.Member(g)) {
				return false, g
			}
		}
	}
	return true, ""
}

// Member returns what a host that joins only groupID gets.
func (a AssignedSections) Member(groupID string) GuardedSettings {
	if s, ok := a.members[groupID]; ok {
		return s
	}
	return a.rest
}

// IntegrationsDiffer reports whether a host that joins only the one group gets other integrations than one that joins
// only the other. An empty group is none, which gives the default policy's.
func (a AssignedSections) IntegrationsDiffer(group, other string) bool {
	return !sameIntegrations(a.Member(group).Integrations, a.Member(other).Integrations)
}

// ReportingDiffers is IntegrationsDiffer for the reporting section.
func (a AssignedSections) ReportingDiffers(group, other string) bool {
	return !sameReporting(a.Member(group).Reporting, a.Member(other).Reporting)
}

// AssignedSectionsNow reads the assignments through q, so a caller inside a transaction sees its own changes.
func AssignedSectionsNow(ctx context.Context, q *db.Queries) (AssignedSections, error) {
	a := AssignedSections{own: map[assignmentKey]GuardedSettings{}, members: map[string]GuardedSettings{}}
	def, _, err := DefaultLayer(ctx, q)
	if err != nil {
		return a, err
	}
	a.rest = guarded(def, nil)
	rows, err := q.ListAssignedSections(ctx)
	if err != nil {
		return a, err
	}
	for _, r := range rows {
		var s Settings
		if err := json.Unmarshal(r.Sections, &s); err != nil {
			slog.Warn("policies: a policy's settings cannot be read", "policy_id", r.PolicyID, "error", err)
		}
		a.own[assignmentKey{r.TargetType, r.TargetID, r.PolicyID}] = guarded(&s, nil)
		if _, decided := a.members[r.TargetID]; r.TargetType == "group" && !decided {
			a.members[r.TargetID] = guarded(&s, def)
		}
	}
	return a, nil
}

func guarded(top, below *Settings) GuardedSettings {
	e := Combine(HostLayers{Assigned: top, Default: below})
	return GuardedSettings{Integrations: e.Integrations, Reporting: e.Reporting}
}
