package store

import (
	"context"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

// Why Patch all leaves a pending Windows update out. Only not_patchable ones cannot be chosen with Patch selected.
const (
	LeftOutDriver         = "driver"
	LeftOutOptional       = "optional"
	LeftOutFeatureUpgrade = "feature_upgrade"
	LeftOutStoreApp       = "store_app"
	LeftOutNotPatchable   = "not_patchable"
)

// PatchAllPlan counts what Patch all takes on a Windows host and what it leaves out, by reason.
type PatchAllPlan struct {
	Updates int            `json:"updates"`
	Apps    int            `json:"apps"`
	LeftOut map[string]int `json:"left_out"`
}

// patchAllLeftOut must follow the agent's patchAllEligible; a file both test suites read keeps them together.
func patchAllLeftOut(p Patchability, storeApp bool) string {
	switch {
	case p.NotPatchableReason == "not_pending":
		return ""
	case !p.Patchable:
		return LeftOutNotPatchable
	case storeApp:
		return LeftOutStoreApp
	case p.PatchSource != "wua":
		return ""
	case p.IsFeatureUpgrade:
		return LeftOutFeatureUpgrade
	case p.WUAUpdateType == "Driver":
		return LeftOutDriver
	case p.WUABrowseOnly:
		return LeftOutOptional
	}
	return ""
}

// PatchAllPlan returns nil for a host that is not Windows.
func (s *HostsStore) PatchAllPlan(ctx context.Context, hostID, osType string) (*PatchAllPlan, error) {
	return patchAllPlan(ctx, s.db.DB(ctx).Queries, hostID, osType)
}

func patchAllPlan(ctx context.Context, q *db.Queries, hostID, osType string) (*PatchAllPlan, error) {
	if !IsWindowsOSType(osType) {
		return nil, nil
	}
	rows, err := q.ListPendingWindowsPatchability(ctx, hostID)
	if err != nil {
		return nil, err
	}
	plan := &PatchAllPlan{LeftOut: map[string]int{}}
	for _, r := range rows {
		p := Patchability{
			Patchable:          r.Patchable,
			NotPatchableReason: r.NotPatchableReason,
			PatchSource:        r.PatchSource,
			WUABrowseOnly:      r.WuaBrowseOnly,
			WUAUpdateType:      r.WuaUpdateType,
			IsFeatureUpgrade:   r.IsFeatureUpgrade,
		}
		p.applyStoreAppGate(r.AgentVersion)
		switch {
		case p.PatchAllLeftOut != "":
			plan.LeftOut[p.PatchAllLeftOut]++
		case p.PatchSource == "wua":
			plan.Updates++
		default:
			plan.Apps++
		}
	}
	return plan, nil
}
