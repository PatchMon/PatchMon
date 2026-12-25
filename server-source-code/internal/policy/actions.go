package policy

import (
	"context"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/hypervisor"
)

// HostActions are one host's effective actions and the layer they come from.
type HostActions struct {
	Actions []ActionDoc
	Source  Source
	// PolicyID is the policy that applies to the host, whether or not it sets the actions.
	PolicyID string
}

// WantsSnapshot reports whether the host's policy asks for a snapshot before patching.
func (a HostActions) WantsSnapshot() bool { return hypervisor.SnapshotAction(a.Actions) != nil }

// Outcome is what happens to the host when it cannot have the snapshot.
func (a HostActions) Outcome() string {
	if s := hypervisor.SnapshotAction(a.Actions); s != nil && s.OnFailure == hypervisor.OnFailureContinue {
		return hypervisor.OutcomeWithoutSnapshot
	}
	return hypervisor.OutcomeNotPatched
}

// ActionsPreview replaces the actions of one policy that is being edited.
type ActionsPreview struct {
	PolicyID string
	Actions  []ActionDoc
}

// ActionsFor returns the effective actions of the hosts (every host when hostIDs is nil), read through q so a caller
// inside a transaction sees its own uncommitted changes.
func ActionsFor(ctx context.Context, q *db.Queries, hostIDs []string, preview *ActionsPreview) (map[string]HostActions, error) {
	if hostIDs != nil && len(hostIDs) == 0 {
		return map[string]HostActions{}, nil
	}
	rows, err := q.ListPolicyScheduleLayers(ctx, hostIDs)
	if err != nil {
		return nil, err
	}
	def, defSrc, err := DefaultLayer(ctx, q)
	if err != nil {
		return nil, err
	}
	if preview != nil && def != nil && preview.PolicyID == defSrc.PolicyID {
		edited := *def
		edited.Actions = &preview.Actions
		def = &edited
	}
	out := make(map[string]HostActions, len(rows))
	for _, row := range rows {
		if preview != nil && row.PolicyID != "" && row.PolicyID == preview.PolicyID {
			s, err := Parse(row.PolicySettings)
			if err != nil {
				return nil, err
			}
			s.Actions = &preview.Actions
			if row.PolicySettings, err = s.Marshal(); err != nil {
				return nil, err
			}
		}
		e, policyID, _, err := FromScheduleLayers(row, def, defSrc)
		if err != nil {
			return nil, err
		}
		out[row.HostID] = HostActions{Actions: e.Actions, Source: e.Sources["actions"], PolicyID: policyID}
	}
	return out, nil
}
