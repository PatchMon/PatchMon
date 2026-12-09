package policy

import (
	"context"
	"log/slog"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

// WindowGap is a policy, or a host with an override, whose recurring window can never open as its layers combine.
type WindowGap struct {
	Host    bool
	ID      string
	Name    string
	Missing []FieldError
}

// TouchesWindow reports whether the settings set the trigger or any part of a recurring window.
func TouchesWindow(s *Settings) bool {
	sc := s.Schedule
	return sc != nil && (sc.Trigger != nil || sc.Recurrence != nil || sc.Weekdays != nil || sc.Monthday != nil || sc.WindowStart != nil)
}

// IncompleteWindows lists every window gap: policies first, then hosts by name. Run it on a policy
// write's transaction to compare the gaps before and after the change.
func IncompleteWindows(ctx context.Context, q *db.Queries) ([]WindowGap, error) {
	def, _, err := DefaultLayer(ctx, q)
	if err != nil {
		return nil, err
	}
	policies, err := q.ListPolicies(ctx)
	if err != nil {
		return nil, err
	}
	var out []WindowGap
	for _, row := range policies {
		if row.IsDefault {
			continue
		}
		p, err := Parse(row.Settings)
		if err != nil {
			slog.Warn("policies: stored settings do not parse", "policy_id", row.ID, "error", err)
			continue
		}
		if errs := CheckWindow(&p, def); len(errs) > 0 {
			out = append(out, WindowGap{ID: row.ID, Name: row.Name, Missing: errs})
		}
	}
	overrides, err := q.ListOverrideScheduleLayers(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range overrides {
		o, err := Parse(row.OverrideSettings)
		if err != nil {
			slog.Warn("policies: stored override does not parse", "host_id", row.HostID, "error", err)
			continue
		}
		if !TouchesWindow(&o) {
			continue
		}
		p, err := Parse(row.PolicySettings)
		if err != nil {
			slog.Warn("policies: stored settings do not parse", "host_id", row.HostID, "error", err)
			continue
		}
		if errs := CheckWindow(&o, &p, def); len(errs) > 0 {
			out = append(out, WindowGap{Host: true, ID: row.HostID, Name: row.FriendlyName, Missing: errs})
		}
	}
	return out, nil
}
