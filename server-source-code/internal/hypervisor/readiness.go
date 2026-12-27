package hypervisor

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

// Agent capabilities for guests.
const (
	CapabilityGuestJobs  = "guest-jobs"
	CapabilityGuestProof = "guest-proof"
)

// Reasons a host is not ready for a snapshot before patching.
const (
	NotLinked             = "not_linked"
	LinkAmbiguous         = "link_ambiguous"
	LinkNotVerified       = "link_not_verified"
	LinkChanged           = "link_changed"
	LinkMismatch          = "link_mismatch"
	GuestGone             = "guest_gone"
	NodeOffline           = "node_offline"
	InventoryStale        = "inventory_stale"
	NodeAgentTooOld       = "node_agent_too_old"
	HostAgentTooOld       = "host_agent_too_old"
	InventoryNotAllowed   = "inventory_not_allowed"
	SnapshotsNotAllowed   = "snapshots_not_allowed"
	SnapshotsNotSupported = "snapshots_not_supported"
	HypervisorTooOld      = "hypervisor_too_old"
	StorageUnsupported    = "storage_unsupported"
	StorageTooFull        = "storage_too_full"
	GuestProtected        = "guest_protected"
	GuestLocked           = "guest_locked"
)

// Codes found only while a run or a check is under way.
const (
	IdentityChanged = "identity_changed"
	GuestNotHere    = "guest_not_here"
	GuestPaused     = "guest_paused"
	GuestLeftLocked = "guest_left_locked"
	GuestLeftPaused = "guest_left_paused"
	GuestFrozen     = "guest_frozen"
	TaskHanging     = "task_hanging"
	ProofFailed     = "proof_failed"
	ProviderBusy    = "provider_busy"
	NodeBusy        = "node_busy"
	SnapshotExists  = "snapshot_exists"
	SnapshotFailed  = "snapshot_failed"
	SnapshotTimeout = "snapshot_timeout"
	NotOurSnapshot  = "not_our_snapshot"
	WindowClosed    = "window_closed"
	GuestOffline    = "guest_offline"
	RefusedByPolicy = "refused_by_policy"
	JobNotActive    = "job_not_active"
	GuestElsewhere  = "guest_on_another_node"
	ClusterSilent   = "cluster_not_reporting"
	HostsNotReady   = "hosts_not_ready"
	// CheckFailed and NodeNoAnswer end a question the node was asked before anything was started on it, and OldSnapshotKept an older
	// snapshot that is in the way of a new one.
	CheckFailed      = "check_failed"
	NodeNoAnswer     = "node_no_answer"
	OldSnapshotKept  = "old_snapshot_not_removed"
	SnapshotNotReady = "snapshot_not_ready"
)

const defaultMaxUsedPercent = 85

// Agents says which agents are connected to the context the rows come from.
type Agents interface {
	Online(apiID string) bool
	HasCapability(apiID, capability string) bool
}

// Reason is why one host is not ready. The zero value means ready.
type Reason struct {
	Code        string
	HostID      string
	HostName    string
	NodeID      string
	NodeName    string
	IDLabel     string
	ExternalID  string
	UsedPercent int
	MaxPercent  int
	// Since is when the task began that a TaskHanging is about.
	Since *time.Time
	// Outcome says what happens to the host while the reason lasts.
	Outcome string
}

// Outcomes of a run on a host that is not ready.
const (
	OutcomeNotPatched      = "not_patched"
	OutcomeWithoutSnapshot = "patched_without_snapshot"
)

// Params are the values a page fills a reason's text with. Unused ones are null.
type Params struct {
	Node  *string `json:"node"`
	ID    *string `json:"id"`
	Label *string `json:"label"`
	N     *int    `json:"n"`
	M     *int    `json:"m"`

	Since *time.Time `json:"since,omitempty"`
}

// Params returns the reason's values. With names off the node is left out.
func (r Reason) Params(names bool) Params {
	var p Params
	if names && r.NodeName != "" {
		p.Node = &r.NodeName
	}
	if r.ExternalID != "" {
		p.ID, p.Label = &r.ExternalID, &r.IDLabel
	}
	if r.UsedPercent > 0 {
		p.N, p.M = &r.UsedPercent, &r.MaxPercent
	}
	p.Since = r.Since
	return p
}

// Waits reports whether the reason can clear by itself.
func (r Reason) Waits() bool {
	switch r.Code {
	case NodeOffline, InventoryStale, StorageTooFull, GuestLocked, GuestPaused:
		return true
	}
	return false
}

// Fix names the page where the reason can be fixed, or an empty kind.
func (r Reason) Fix() (kind, hostID string) {
	switch r.Code {
	case NotLinked, LinkAmbiguous, LinkNotVerified, LinkChanged, LinkMismatch, GuestGone:
		return "link", r.HostID
	case HostAgentTooOld:
		return "host", r.HostID
	case NodeOffline, InventoryStale, NodeAgentTooOld, HypervisorTooOld, StorageTooFull:
		return "node", r.NodeID
	case InventoryNotAllowed, SnapshotsNotAllowed:
		return "node_policy", r.NodeID
	}
	return "", ""
}

// Message is the reason in one sentence. With names off it leaves out host and node names.
func (r Reason) Message(names bool) string {
	s := r.message(names)
	if rest, ok := strings.CutPrefix(s, "the hypervisor"); ok {
		return "The hypervisor" + rest
	}
	return s
}

func (r Reason) message(names bool) string {
	host, node := r.HostName, r.NodeName
	if !names || host == "" {
		host = "This host"
	}
	if !names || node == "" {
		node = "the hypervisor"
	}
	switch r.Code {
	case NotLinked:
		return host + " is not linked to a hypervisor."
	case LinkAmbiguous:
		return host + " matches more than one guest."
	case LinkNotVerified:
		return host + " is linked, but the link is not verified."
	case LinkChanged, IdentityChanged:
		return "The guest linked to " + host + " has changed."
	case LinkMismatch:
		return host + " matches another guest, not the one it is linked to."
	case GuestGone, GuestNotHere:
		return r.IDLabel + " " + r.ExternalID + " is no longer on " + node + "."
	case NodeOffline:
		return "The agent on " + node + " is offline."
	case InventoryStale:
		return node + " has not sent its guest list for over an hour."
	case NodeAgentTooOld:
		return "The agent on " + node + " is too old to take snapshots."
	case HostAgentTooOld:
		return "The agent on " + host + " is too old to prove the link."
	case InventoryNotAllowed:
		return node + " does not share its guest list."
	case SnapshotsNotAllowed, RefusedByPolicy:
		return "Snapshots are not allowed on " + node + "."
	case SnapshotsNotSupported:
		return "PatchMon cannot take snapshots on " + node + "."
	case HypervisorTooOld:
		return "The hypervisor version on " + node + " is too old for snapshots."
	case StorageUnsupported:
		return "A disk or mount of " + host + " is on storage PatchMon cannot snapshot."
	case StorageTooFull:
		if r.UsedPercent == 0 {
			return "The storage for " + host + " is too full."
		}
		return fmt.Sprintf("The storage for %s is %d%% full. The limit on %s is %d%%.", host, r.UsedPercent, node, r.MaxPercent)
	case GuestProtected:
		return host + " uses high availability or replication. PatchMon does not take snapshots of these yet."
	case GuestLocked:
		return node + " is busy with another task on " + host + "."
	case GuestPaused:
		return host + " is paused on " + node + "."
	case GuestLeftLocked:
		return "An interrupted snapshot left " + host + " locked on " + node + "."
	case GuestLeftPaused:
		return "An interrupted snapshot left " + host + " paused on " + node + "."
	case GuestFrozen:
		return "After a snapshot on " + node + ", the file systems of " + host + " may still be frozen."
	case TaskHanging:
		return "A snapshot task for " + host + " on " + node + " does not end."
	case ProofFailed:
		return node + " could not confirm that guest " + r.ExternalID + " is " + host + "."
	case ProviderBusy:
		return node + " is busy with another snapshot."
	case NodeBusy:
		return node + " is still being patched or restarted. PatchMon takes no snapshot there until that has ended."
	case SnapshotExists:
		return host + " already has a PatchMon snapshot."
	case SnapshotFailed:
		return "The snapshot of " + host + " failed."
	case SnapshotTimeout:
		return "The snapshot of " + host + " did not finish in time."
	case NotOurSnapshot:
		return "The snapshot on " + node + " is not one PatchMon made."
	case CheckFailed:
		return node + " could not check " + host + ", so PatchMon did not start a snapshot."
	case NodeNoAnswer:
		return node + " did not answer in time, so PatchMon did not start a snapshot."
	case OldSnapshotKept:
		return "The older snapshot of " + host + " could not be deleted, so PatchMon did not take a new one."
	case WindowClosed:
		return "The maintenance window closed before the run could start."
	case GuestOffline:
		return "The agent on " + host + " is offline."
	}
	return "The snapshot check for " + host + " failed."
}

// LeavesStuck reports whether a node says with this code that a snapshot may have left its guest unable to work.
func LeavesStuck(code string) bool {
	switch code {
	case GuestLocked, GuestPaused, GuestFrozen, TaskHanging:
		return true
	}
	return false
}

// KnownCode returns code when it is one this server knows, else fallback. Codes come from agents.
func KnownCode(code, fallback string) string {
	switch code {
	case NotLinked, LinkAmbiguous, LinkNotVerified, LinkChanged, LinkMismatch, GuestGone, NodeOffline, InventoryStale, NodeAgentTooOld, HostAgentTooOld,
		InventoryNotAllowed, SnapshotsNotAllowed, SnapshotsNotSupported, HypervisorTooOld, StorageUnsupported, StorageTooFull, GuestProtected, GuestLocked,
		IdentityChanged, GuestNotHere, GuestPaused, GuestFrozen, TaskHanging, ProofFailed, ProviderBusy, SnapshotExists, SnapshotFailed, SnapshotTimeout, NotOurSnapshot, WindowClosed, GuestOffline, RefusedByPolicy:
		return code
	}
	return fallback
}

// Readiness returns why each host is not ready for a snapshot before patching; hosts that are ready, or do not
// exist, are left out. It reads the database and the live connections only and never asks the node.
func Readiness(ctx context.Context, q *db.Queries, agents Agents, now time.Time, hostIDs []string) (map[string]Reason, error) {
	out := map[string]Reason{}
	if len(hostIDs) == 0 {
		return out, nil
	}
	rows, err := q.ListReadinessRows(ctx, hostIDs)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if why := notReady(r, agents, now); why.Code != "" {
			out[r.HostID] = why
		}
	}
	return out, nil
}

// CannotProve returns why the link of a host cannot be verified by proof right now, for every such host. A host that is
// not linked to a guest is left out.
func CannotProve(ctx context.Context, q *db.Queries, agents Agents, hostIDs []string) (map[string]Reason, error) {
	out := map[string]Reason{}
	if len(hostIDs) == 0 {
		return out, nil
	}
	rows, err := q.ListReadinessRows(ctx, hostIDs)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		code := ""
		switch {
		case r.GuestID == nil:
			continue
		case !agents.Online(r.NodeApiID):
			code = NodeOffline
		case !agents.HasCapability(r.NodeApiID, CapabilityGuestJobs):
			code = NodeAgentTooOld
		case !agents.Online(r.HostApiID):
			code = GuestOffline
		case !agents.HasCapability(r.HostApiID, CapabilityGuestProof):
			code = HostAgentTooOld
		default:
			continue
		}
		out[r.HostID] = reasonFor(r, code)
	}
	return out, nil
}

func reasonFor(r db.ListReadinessRowsRow, code string) Reason {
	return Reason{Code: code, HostID: r.HostID, HostName: r.HostName, NodeID: r.NodeHostID, NodeName: r.NodeName, IDLabel: r.IDLabel, ExternalID: r.ExternalID}
}

// Describe returns code as a reason about a host, with the names of the guest and node it is linked to now.
func Describe(ctx context.Context, q *db.Queries, hostID, code string) (Reason, error) {
	rows, err := q.ListReadinessRows(ctx, []string{hostID})
	if err != nil || len(rows) == 0 {
		return Reason{Code: code, HostID: hostID}, err
	}
	return reasonFor(rows[0], code), nil
}

func notReady(r db.ListReadinessRowsRow, agents Agents, now time.Time) Reason {
	why := reasonFor(r, "")
	no := func(code string) Reason {
		why.Code = code
		return why
	}
	problem := ""
	if r.Problem != nil {
		problem = *r.Problem
	}
	unlinked := r.Unlinked != nil && *r.Unlinked
	switch {
	case unlinked:
		return no(NotLinked)
	case r.GuestID == nil && problem == ProblemAmbiguous:
		return no(LinkAmbiguous)
	case r.GuestID == nil && r.NodeHostID != "":
		return no(InventoryNotAllowed)
	case r.GuestID == nil:
		return no(NotLinked)
	case problem == ProblemGone || r.GoneAt.Valid:
		return no(GuestGone)
	case problem == ProblemAmbiguous && !proven(r):
		return no(LinkAmbiguous)
	case problem == ProblemMismatch:
		return no(LinkMismatch)
	case (problem != "" && problem != ProblemAmbiguous) || !pinsMatch(r):
		return no(LinkChanged)
	case !r.InventoryAllowed:
		return no(InventoryNotAllowed)
	case !agents.Online(r.NodeApiID):
		return no(NodeOffline)
	case now.Sub(r.ReportedAt.Time) > StaleAfter:
		return no(InventoryStale)
	case !agents.HasCapability(r.NodeApiID, CapabilityGuestJobs):
		return no(NodeAgentTooOld)
	case !r.SnapshotsAllowed:
		return no(SnapshotsNotAllowed)
	}
	var caps Capabilities
	if json.Unmarshal(r.Capabilities, &caps) != nil || !caps.Snapshot || !caps.Delete {
		return no(SnapshotsNotSupported)
	}
	if r.Trust == nil || *r.Trust != TrustVerified {
		return no(LinkNotVerified)
	}
	if r.VerifiedBy != nil && *r.VerifiedBy == VerifiedByProof && agents.Online(r.HostApiID) && !agents.HasCapability(r.HostApiID, CapabilityGuestProof) {
		return no(HostAgentTooOld)
	}
	var snap GuestSnapshot
	if len(r.Snapshot) == 0 || json.Unmarshal(r.Snapshot, &snap) != nil {
		return no(SnapshotsNotSupported)
	}
	if !snap.Supported {
		code := SnapshotsNotSupported
		if snap.Reason != nil {
			code = KnownCode(*snap.Reason, SnapshotsNotSupported)
		}
		return no(code)
	}
	why.MaxPercent = defaultMaxUsedPercent
	if r.MaxUsedPercent != nil {
		why.MaxPercent = int(*r.MaxUsedPercent)
	}
	if used := snap.UsedPercent(); used >= float64(why.MaxPercent) {
		why.UsedPercent = int(math.Floor(used))
		return no(StorageTooFull)
	}
	return Reason{}
}

// UsedPercent is the fullest of the guest's storages, data or metadata.
func (s *GuestSnapshot) UsedPercent() float64 {
	used := 0.0
	for _, st := range s.Storage {
		for _, p := range []*float64{st.UsedPercent, st.MetadataPercent} {
			if p != nil {
				used = max(used, *p)
			}
		}
	}
	return used
}

func pinsMatch(r db.ListReadinessRowsRow) bool {
	return equal(r.PinnedExternalID, &r.ExternalID) && equal(r.PinnedUuid, r.HardwareUuid) && SameUID(r.PinnedUid, r.PlatformUid)
}

// SameUID reports whether two platform IDs can be of one guest. A missing one is unknown, not different.
func SameUID(a, b *string) bool {
	return a == nil || b == nil || *a == *b
}

func proven(r db.ListReadinessRowsRow) bool {
	return r.Trust != nil && *r.Trust == TrustVerified && r.VerifiedBy != nil && *r.VerifiedBy == VerifiedByProof
}
