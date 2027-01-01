package store

import (
	"context"
	"errors"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/jackc/pgx/v5"
)

// PoliciesStore reads policies, their assignments and host overrides.
type PoliciesStore struct {
	db database.DBProvider
}

// NewPoliciesStore creates a policies store.
func NewPoliciesStore(db database.DBProvider) *PoliciesStore {
	return &PoliciesStore{db: db}
}

type fixedDB struct{ d *database.DB }

func (f fixedDB) DB(context.Context) *database.DB { return f.d }

// PoliciesStoreOn reads through q, so a resolver built on it sees another write's transaction.
func PoliciesStoreOn(q *db.Queries) *PoliciesStore {
	return &PoliciesStore{db: fixedDB{&database.DB{Queries: q}}}
}

// DefaultPolicy returns the default policy, or nil when there is none.
func (s *PoliciesStore) DefaultPolicy(ctx context.Context) (*db.GetDefaultPolicyRow, error) {
	row, err := s.db.DB(ctx).Queries.GetDefaultPolicy(ctx)
	return nilIfNoRows(&row, err)
}

// AssignedPolicyForHost returns the winning non-default policy assigned to the host or one of its groups, or nil.
func (s *PoliciesStore) AssignedPolicyForHost(ctx context.Context, hostID string) (*db.GetAssignedPolicyForHostRow, error) {
	row, err := s.db.DB(ctx).Queries.GetAssignedPolicyForHost(ctx, hostID)
	return nilIfNoRows(&row, err)
}

// PolicySettings returns a policy with all of its sections, or nil when it does not exist.
func (s *PoliciesStore) PolicySettings(ctx context.Context, policyID string) (*db.GetPolicySettingsRow, error) {
	row, err := s.db.DB(ctx).Queries.GetPolicySettings(ctx, policyID)
	return nilIfNoRows(&row, err)
}

// HostOverride returns the host's policy override, or nil when it has none.
func (s *PoliciesStore) HostOverride(ctx context.Context, hostID string) (*db.HostPolicyOverride, error) {
	row, err := s.db.DB(ctx).Queries.GetHostPolicyOverride(ctx, hostID)
	return nilIfNoRows(&row, err)
}

// HostAgentPermissions returns the host's reported policy.yaml permissions and whether the host exists.
func (s *PoliciesStore) HostAgentPermissions(ctx context.Context, hostID string) ([]byte, bool, error) {
	perms, err := s.db.DB(ctx).Queries.GetHostAgentPermissions(ctx, hostID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return perms, true, nil
}

// ApprovalLayers returns the documents that decide approval.approver_must_differ for each existing host in hostIDs.
func (s *PoliciesStore) ApprovalLayers(ctx context.Context, hostIDs []string) ([]db.ListPolicyApprovalLayersRow, error) {
	if len(hostIDs) == 0 {
		return nil, nil
	}
	return s.db.DB(ctx).Queries.ListPolicyApprovalLayers(ctx, hostIDs)
}

// VulnScanningEnabledFor resolves CVE scanning for many hosts in one query; unknown hosts map to false.
func (s *PoliciesStore) VulnScanningEnabledFor(ctx context.Context, hostIDs []string) (map[string]bool, error) {
	out := make(map[string]bool, len(hostIDs))
	for _, id := range hostIDs {
		out[id] = false
	}
	if len(hostIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.DB(ctx).Queries.VulnScanningEnabledForHosts(ctx, hostIDs)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.HostID] = r.Enabled
	}
	return out, nil
}

// HostAwaitsVulnScan reports, for the host with apiID, its ID and OS and whether its CVE scanning was turned
// on after its last accepted inventory (or it has none).
func (s *PoliciesStore) HostAwaitsVulnScan(ctx context.Context, apiID string) (string, string, bool, error) {
	row, err := s.db.DB(ctx).Queries.HostAwaitsVulnScan(ctx, apiID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, nil
	}
	return row.ID, row.OsType, row.Awaiting, err
}

func nilIfNoRows[T any](row *T, err error) (*T, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return row, nil
}

// UnacknowledgedUpgradeNotes lists up to perKind open upgrade notes of each kind, oldest first.
func (s *PoliciesStore) UnacknowledgedUpgradeNotes(ctx context.Context, perKind int32) ([]db.ListUnacknowledgedPolicyUpgradeNotesRow, error) {
	return s.db.DB(ctx).Queries.ListUnacknowledgedPolicyUpgradeNotes(ctx, perKind)
}

// UnacknowledgedUpgradeNoteCounts returns how many upgrade notes of each kind are open.
func (s *PoliciesStore) UnacknowledgedUpgradeNoteCounts(ctx context.Context) (map[string]int32, error) {
	rows, err := s.db.DB(ctx).Queries.CountUnacknowledgedPolicyUpgradeNotesByKind(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int32, len(rows))
	for _, r := range rows {
		out[r.Kind] = r.Total
	}
	return out, nil
}

// GovernedHosts is one page of the hosts a policy governs after resolution, with the totals the Apply bar shows.
type GovernedHosts struct {
	Hosts                     []db.ListPolicyGovernedHostsRow
	Total, Pending, Requested int32
}

// PolicyGovernedHosts returns a page of the hosts p governs (for the default policy, every host no other
// policy wins) and how many of them have pending config, and how many of those an Apply already covers.
func (s *PoliciesStore) PolicyGovernedHosts(ctx context.Context, p *db.Policy, limit, offset int32) (*GovernedHosts, error) {
	q := s.db.DB(ctx).Queries
	out := &GovernedHosts{}
	if p.IsDefault {
		counts, err := q.CountDefaultPolicyGovernedHosts(ctx)
		if err != nil {
			return nil, err
		}
		out.Total, out.Pending, out.Requested = counts.Hosts, counts.Pending, counts.Requested
		if limit > 0 {
			rows, err := q.ListDefaultPolicyGovernedHosts(ctx, db.ListDefaultPolicyGovernedHostsParams{Lim: limit, Off: offset})
			if err != nil {
				return nil, err
			}
			out.Hosts = make([]db.ListPolicyGovernedHostsRow, len(rows))
			for i, r := range rows {
				out.Hosts[i] = db.ListPolicyGovernedHostsRow{ID: r.ID, FriendlyName: r.FriendlyName}
			}
		}
		return out, nil
	}
	counts, err := q.CountPolicyGovernedHosts(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	out.Total, out.Pending, out.Requested = counts.Hosts, counts.Pending, counts.Requested
	if limit > 0 {
		if out.Hosts, err = q.ListPolicyGovernedHosts(ctx, db.ListPolicyGovernedHostsParams{PolicyID: p.ID, Lim: limit, Off: offset}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// HostOverrides returns a page of the hosts that have an override, and how many there are.
func (s *PoliciesStore) HostOverrides(ctx context.Context, limit, offset int32) ([]db.ListHostPolicyOverridesRow, int32, error) {
	q := s.db.DB(ctx).Queries
	n, err := q.CountHostPolicyOverrides(ctx)
	if err != nil {
		return nil, 0, err
	}
	rows, err := q.ListHostPolicyOverrides(ctx, db.ListHostPolicyOverridesParams{Lim: limit, Off: offset})
	return rows, n, err
}

// UpgradeNoteGroups returns a page of the open notes of one kind, one row per change with how many hosts it has.
func (s *PoliciesStore) UpgradeNoteGroups(ctx context.Context, kind string, limit, offset int) ([]db.ListPolicyUpgradeNoteGroupsRow, error) {
	return s.db.DB(ctx).Queries.ListPolicyUpgradeNoteGroups(ctx, db.ListPolicyUpgradeNoteGroupsParams{Kind: kind, Lim: int32(limit), Off: int32(offset)})
}

// UpgradeNoteHosts returns a page of the hosts of one group of open notes; search is an escaped LIKE pattern.
func (s *PoliciesStore) UpgradeNoteHosts(ctx context.Context, kind, group, search string, limit, offset int) ([]db.ListPolicyUpgradeNoteHostsRow, error) {
	return s.db.DB(ctx).Queries.ListPolicyUpgradeNoteHosts(ctx, db.ListPolicyUpgradeNoteHostsParams{Kind: kind, GroupKey: group, Search: search, Lim: int32(limit), Off: int32(offset)})
}

// ExportUpgradeNotes returns up to limit open notes of one kind for hosts after the given host ID.
func (s *PoliciesStore) ExportUpgradeNotes(ctx context.Context, kind, after string, limit int) ([]db.ExportPolicyUpgradeNotesRow, error) {
	return s.db.DB(ctx).Queries.ExportPolicyUpgradeNotes(ctx, db.ExportPolicyUpgradeNotesParams{Kind: kind, After: after, Lim: int32(limit)})
}

// AcknowledgeUpgradeNotesOfKind marks every open note of one kind as seen and returns how many changed.
func (s *PoliciesStore) AcknowledgeUpgradeNotesOfKind(ctx context.Context, kind string) (int64, error) {
	return s.db.DB(ctx).Queries.AcknowledgePolicyUpgradeNotesOfKind(ctx, kind)
}

// AcknowledgeUpgradeNotes marks the given notes as seen and returns how many changed.
func (s *PoliciesStore) AcknowledgeUpgradeNotes(ctx context.Context, ids []string) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	return s.db.DB(ctx).Queries.AcknowledgePolicyUpgradeNotes(ctx, ids)
}

// HostScanInterval returns what the host's agent was last told about its compliance scan interval.
func (s *PoliciesStore) HostScanInterval(ctx context.Context, hostID string) (db.GetHostScanIntervalRow, error) {
	return s.db.DB(ctx).Queries.GetHostScanInterval(ctx, hostID)
}

// Queries returns the queries of the request's context, for the policy package's readers.
func (s *PoliciesStore) Queries(ctx context.Context) *db.Queries { return s.db.DB(ctx).Queries }
