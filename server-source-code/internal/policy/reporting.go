package policy

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"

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
	if !sameReporting(h.rest, o.rest) {
		return false
	}
	for _, m := range []map[string]ReportingSettings{h.hosts, o.hosts} {
		for id := range m {
			if !sameReporting(h.For(id), o.For(id)) {
				return false
			}
		}
	}
	return true
}

// ReportingFor returns the effective reporting settings of the hosts (every host when hostIDs is nil) in two queries.
// A section that cannot be read counts as unset, so one bad document never stops the alerts of other hosts.
func ReportingFor(ctx context.Context, q *db.Queries, hostIDs []string) (HostReporting, error) {
	out := HostReporting{hosts: map[string]ReportingSettings{}}
	if hostIDs != nil && len(hostIDs) == 0 {
		return out, nil
	}
	def, err := q.GetDefaultPolicySettings(ctx)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	if len(def.Settings) > 0 {
		var doc struct {
			Reporting json.RawMessage `json:"reporting"`
		}
		if err := json.Unmarshal(def.Settings, &doc); err != nil {
			slog.Warn("policies: default policy cannot be read", "error", err)
		}
		out.rest = reportingSection(doc.Reporting, "policy_id", def.ID)
	}
	rows, err := q.ListPolicyReportingLayers(ctx, hostIDs)
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		s := reportingSection(r.OverrideReporting, "host_id", r.HostID)
		for _, below := range []ReportingSettings{reportingSection(r.PolicyReporting, "policy_id", r.PolicyID), out.rest} {
			if s.HostDownAlerts == nil {
				s.HostDownAlerts = below.HostDownAlerts
			}
			if s.HostDownThresholdSeconds == nil {
				s.HostDownThresholdSeconds = below.HostDownThresholdSeconds
			}
		}
		out.hosts[r.HostID] = s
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
