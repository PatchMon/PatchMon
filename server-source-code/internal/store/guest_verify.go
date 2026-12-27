package store

import (
	"context"

	"github.com/PatchMon/PatchMon/server-source-code/internal/hypervisor"
)

// CannotProve returns why the links of these hosts cannot be verified by proof right now, for every such host.
func (s *GuestSnapshotsStore) CannotProve(ctx context.Context, agents hypervisor.Agents, hostIDs []string) (map[string]hypervisor.Reason, error) {
	return hypervisor.CannotProve(ctx, s.db.DB(ctx).Queries, agents, hostIDs)
}
