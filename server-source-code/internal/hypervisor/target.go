package hypervisor

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

// ErrNotVerified is returned when a host has no guest that may be acted on.
var ErrNotVerified = errors.New("the host has no verified guest")

// Identity is what a node compares with its own configuration before it touches a guest.
type Identity struct {
	ExternalID   string   `json:"external_id"`
	Kind         string   `json:"kind"`
	HardwareUUID *string  `json:"hardware_uuid"`
	PlatformUID  *string  `json:"platform_uid"`
	MACs         []string `json:"macs"`
}

type guestTarget struct {
	hostID, hostName, nodeID, nodeName, guestID, idLabel, platform, clusterKey string
	verifiedBy                                                                 string
	identity                                                                   Identity
}

// ActionGuest is a guest that may be checked, snapshotted or have a snapshot removed. Its fields are private so that
// only VerifiedGuest and SnapshotGuest can make one: a link kept for display never reaches code that acts.
type ActionGuest struct{ t guestTarget }

// ProofGuest is a guest whose link is being proved. It can only be asked to show its proof file.
type ProofGuest struct{ t guestTarget }

// HostID is the PatchMon host inside the guest.
func (g ActionGuest) HostID() string { return g.t.hostID }

// HostName is the name of that host.
func (g ActionGuest) HostName() string { return g.t.hostName }

// NodeID is the host that runs the guest.
func (g ActionGuest) NodeID() string { return g.t.nodeID }

// GuestID is the stored guest. It is another one after the guest moved to another node.
func (g ActionGuest) GuestID() string { return g.t.guestID }

// NodeName is the name of the node.
func (g ActionGuest) NodeName() string { return g.t.nodeName }

// Platform and IDLabel say how to show the guest.
func (g ActionGuest) Platform() string { return g.t.platform }

// IDLabel is what the platform calls the guest's ID.
func (g ActionGuest) IDLabel() string { return g.t.idLabel }

// Identity is what the node compares.
func (g ActionGuest) Identity() Identity { return g.t.identity }

// ByProof reports whether the link was verified by proof, which is then repeated before every action.
func (g ActionGuest) ByProof() bool { return g.t.verifiedBy == VerifiedByProof }

// ForProof is the same guest for a new proof.
func (g ActionGuest) ForProof() ProofGuest { return ProofGuest(g) }

// HostID is the PatchMon host inside the guest.
func (g ProofGuest) HostID() string { return g.t.hostID }

// NodeID is the host that runs the guest.
func (g ProofGuest) NodeID() string { return g.t.nodeID }

// GuestID is the stored guest.
func (g ProofGuest) GuestID() string { return g.t.guestID }

// ClusterKey is the cluster of the guest.
func (g ProofGuest) ClusterKey() string { return g.t.clusterKey }

// Identity is what the node compares.
func (g ProofGuest) Identity() Identity { return g.t.identity }

func loadTarget(ctx context.Context, q *db.Queries, hostID string) (*db.ListReadinessRowsRow, *guestTarget, error) {
	rows, err := q.ListReadinessRows(ctx, []string{hostID})
	if err != nil {
		return nil, nil, err
	}
	if len(rows) != 1 {
		return nil, nil, ErrNotVerified
	}
	r := rows[0]
	if r.GuestID == nil || r.GoneAt.Valid || (r.Unlinked != nil && *r.Unlinked) || !r.InventoryAllowed || !r.SnapshotsAllowed || r.NodeHostID == "" || r.NodeHostID == hostID {
		return nil, nil, ErrNotVerified
	}
	node, err := q.GetHypervisor(ctx, r.NodeHostID)
	if err != nil {
		return nil, nil, err
	}
	macs := r.Macs
	if macs == nil {
		macs = []string{}
	}
	t := &guestTarget{hostID: r.HostID, hostName: r.HostName, nodeID: r.NodeHostID, nodeName: r.NodeName, guestID: *r.GuestID, idLabel: r.IDLabel, platform: node.Platform, clusterKey: node.ClusterKey,
		identity: Identity{ExternalID: r.ExternalID, Kind: r.Kind, HardwareUUID: r.HardwareUuid, PlatformUID: r.PlatformUid, MACs: macs}}
	if r.VerifiedBy != nil {
		t.verifiedBy = *r.VerifiedBy
	}
	return &r, t, nil
}

// VerifiedGuest returns the guest to act on for a host. It refuses anything but a verified link without a problem
// whose guest is still the one that was verified, on a node that allows snapshots. Another guest that matches the host too
// is no problem for a link that was proved: the next action asks for a new proof.
func VerifiedGuest(ctx context.Context, q *db.Queries, hostID string) (ActionGuest, error) {
	r, t, err := loadTarget(ctx, q, hostID)
	if err != nil {
		return ActionGuest{}, err
	}
	onlyClaimed := r.Problem != nil && *r.Problem == ProblemAmbiguous && proven(*r)
	if r.Trust == nil || *r.Trust != TrustVerified || t.verifiedBy == "" || (r.Problem != nil && !onlyClaimed) || !pinsMatch(*r) {
		return ActionGuest{}, ErrNotVerified
	}
	return ActionGuest{*t}, nil
}

// GuestToProve returns the guest a host is linked to, for reading its proof file and nothing else.
func GuestToProve(ctx context.Context, q *db.Queries, hostID string) (ProofGuest, error) {
	_, t, err := loadTarget(ctx, q, hostID)
	if err != nil {
		return ProofGuest{}, err
	}
	return ProofGuest{*t}, nil
}

// SnapshotGuest returns the guest of a snapshot PatchMon took, as it was verified then, to ask about or remove that snapshot.
func SnapshotGuest(s db.GuestSnapshot) (ActionGuest, error) {
	if s.NodeHostID == nil {
		return ActionGuest{}, ErrNotVerified
	}
	// A job needs a host. When the guest's host was removed from PatchMon, its snapshot must still go.
	hostID := *s.NodeHostID
	if s.HostID != nil {
		hostID = *s.HostID
	}
	t := guestTarget{hostID: hostID, hostName: s.HostName, nodeID: *s.NodeHostID, nodeName: s.NodeName}
	if err := json.Unmarshal(s.Identity, &t.identity); err != nil || t.identity.ExternalID != s.ExternalID {
		return ActionGuest{}, ErrNotVerified
	}
	return ActionGuest{t}, nil
}
