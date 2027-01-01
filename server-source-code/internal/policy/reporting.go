package policy

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/jackc/pgx/v5"
)

// HostReporting holds the effective reporting settings of many hosts.
type HostReporting struct {
	rest  ReportingSettings
	hosts map[string]ReportingSettings
}

// For returns the settings of one of the hosts that were asked for.
func (h HostReporting) For(hostID string) ReportingSettings {
	if s, ok := h.hosts[hostID]; ok {
		return s
	}
	return h.rest
}

// Same reports whether every host has the same settings in both.
func (h HostReporting) Same(o HostReporting) bool {
	return sameReporting(h.rest, o.rest) && len(h.Changed(o)) == 0
}

// Changed lists, in order, the hosts named in either whose settings differ.
func (h HostReporting) Changed(o HostReporting) []string {
	var out []string
	for _, m := range []map[string]ReportingSettings{h.hosts, o.hosts} {
		for id := range m {
			if !sameReporting(h.For(id), o.For(id)) {
				out = append(out, id)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// AssignedReporting is what the policy assignments say about reporting, whether or not their groups have hosts.
type AssignedReporting struct {
	// sections holds each assignment's own section, members what a host in only that group gets.
	sections, members HostReporting
}

// Same reports whether no assignment gives, changes or removes a reporting section, and no group's result differs.
func (a AssignedReporting) Same(o AssignedReporting) bool {
	return a.sections.Same(o.sections) && a.members.Same(o.members)
}

// GroupDiffers reports whether a host that joins only groupID gets other settings than the default policy's.
func (a AssignedReporting) GroupDiffers(groupID string) bool {
	return !sameReporting(a.members.For(groupID), a.members.rest)
}

// AssignedReportingNow reads the assignments through q, so a caller inside a transaction sees its own changes.
func AssignedReportingNow(ctx context.Context, q *db.Queries) (AssignedReporting, error) {
	a := AssignedReporting{sections: HostReporting{hosts: map[string]ReportingSettings{}}, members: HostReporting{hosts: map[string]ReportingSettings{}}}
	var err error
	if a.members.rest, err = defaultReporting(ctx, q); err != nil {
		return a, err
	}
	rows, err := q.ListAssignedReporting(ctx)
	if err != nil {
		return a, err
	}
	for _, r := range rows {
		own := reportingSection(r.Reporting, "policy_id", r.PolicyID)
		a.sections.hosts[r.TargetType+" "+r.TargetID+" "+r.PolicyID] = own
		if _, decided := a.members.hosts[r.TargetID]; r.TargetType == "group" && !decided {
			a.members.hosts[r.TargetID] = own.over(a.members.rest)
		}
	}
	return a, nil
}

func (s ReportingSettings) over(below ReportingSettings) ReportingSettings {
	if s.HostDownAlerts == nil {
		s.HostDownAlerts = below.HostDownAlerts
	}
	if s.HostDownThresholdSeconds == nil {
		s.HostDownThresholdSeconds = below.HostDownThresholdSeconds
	}
	return s
}

func defaultReporting(ctx context.Context, q *db.Queries) (ReportingSettings, error) {
	def, err := q.GetDefaultPolicySettings(ctx)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return ReportingSettings{}, err
	}
	if len(def.Settings) == 0 {
		return ReportingSettings{}, nil
	}
	var doc struct {
		Reporting json.RawMessage `json:"reporting"`
	}
	if err := json.Unmarshal(def.Settings, &doc); err != nil {
		slog.Warn("policies: default policy cannot be read", "error", err)
	}
	return reportingSection(doc.Reporting, "policy_id", def.ID), nil
}

// ReportingFor returns the effective reporting settings of the hosts (every host when hostIDs is nil) in two queries.
// A section that cannot be read counts as unset, so one bad document never stops the alerts of other hosts.
func ReportingFor(ctx context.Context, q *db.Queries, hostIDs []string) (HostReporting, error) {
	out := HostReporting{hosts: map[string]ReportingSettings{}}
	if hostIDs != nil && len(hostIDs) == 0 {
		return out, nil
	}
	var err error
	if out.rest, err = defaultReporting(ctx, q); err != nil {
		return out, err
	}
	rows, err := q.ListPolicyReportingLayers(ctx, hostIDs)
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		out.hosts[r.HostID] = reportingSection(r.OverrideReporting, "host_id", r.HostID).
			over(reportingSection(r.PolicyReporting, "policy_id", r.PolicyID)).over(out.rest)
	}
	return out, nil
}

func reportingSection(raw []byte, key, id string) ReportingSettings {
	if len(raw) == 0 {
		return ReportingSettings{}
	}
	var doc ReportingDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		slog.Warn("policies: reporting settings cannot be read", key, id, "error", err)
		return ReportingSettings{}
	}
	return ReportingSettings(doc)
}

func sameReporting(a, b ReportingSettings) bool {
	return sameBool(a.HostDownAlerts, b.HostDownAlerts) &&
		(a.HostDownThresholdSeconds == nil) == (b.HostDownThresholdSeconds == nil) &&
		(a.HostDownThresholdSeconds == nil || *a.HostDownThresholdSeconds == *b.HostDownThresholdSeconds)
}
