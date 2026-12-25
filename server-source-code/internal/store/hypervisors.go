package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/hypervisor"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/safeconv"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

// Audit events for hypervisor links.
const (
	AuditHypervisorLinkSet     = "hypervisor_link_set"
	AuditHypervisorLinkRemoved = "hypervisor_link_removed"
	AuditHypervisorLinkProblem = "hypervisor_link_problem"
)

const maxLinkCandidates = 10

// Hypervisor link errors the API maps to status codes.
var (
	ErrGuestNotFound  = errors.New("guest not found")
	ErrGuestOnOwnHost = errors.New("a host cannot be linked to a guest it runs itself")
)

// GuestLinkedError is returned when another host already holds the guest.
type GuestLinkedError struct {
	HostID, HostName, IDLabel, ExternalID string
}

func (e *GuestLinkedError) Error() string { return "guest is already linked to another host" }

// HypervisorsStore keeps guest lists and the links between hosts and guests.
type HypervisorsStore struct {
	db database.DBProvider
}

// NewHypervisorsStore creates a hypervisors store.
func NewHypervisorsStore(db database.DBProvider) *HypervisorsStore {
	return &HypervisorsStore{db: db}
}

func timestamptz(t time.Time) pgtype.Timestamptz { return pgtime.FromPtrTz(&t) }

// matchingTx runs fn, then brings every link up to date, all under one lock per database.
func (s *HypervisorsStore) matchingTx(ctx context.Context, now time.Time, audit AuditEntry, fn func(q *db.Queries) error) error {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := d.Queries.WithTx(tx)
	if err := q.LockHypervisorMatching(ctx); err != nil {
		return err
	}
	if err := fn(q); err != nil {
		return err
	}
	if err := matchLinks(ctx, q, now, audit); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// SaveInventory replaces the guests of one node. Only that node's rows are written.
func (s *HypervisorsStore) SaveInventory(ctx context.Context, nodeHostID string, inv *hypervisor.Inventory, now time.Time) error {
	caps, err := json.Marshal(inv.Capabilities)
	if err != nil {
		return err
	}
	type row struct {
		ID           string                    `json:"id"`
		ExternalID   string                    `json:"external_id"`
		Name         string                    `json:"name"`
		Kind         string                    `json:"kind"`
		State        string                    `json:"state"`
		HardwareUUID *string                   `json:"hardware_uuid"`
		PlatformUID  *string                   `json:"platform_uid"`
		MACs         []string                  `json:"macs"`
		Snapshot     *hypervisor.GuestSnapshot `json:"snapshot"`
	}
	rows, reported := make([]row, len(inv.Guests)), make([]string, len(inv.Guests))
	for i, g := range inv.Guests {
		reported[i] = g.ExternalID
		rows[i] = row{uuid.NewString(), g.ExternalID, g.Name, g.Kind, g.State, g.HardwareUUID, g.PlatformUID, g.MACs, g.Snapshot}
	}
	payload, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	return s.matchingTx(ctx, now, AuditEntry{}, func(q *db.Queries) error {
		if err := q.UpsertHypervisor(ctx, db.UpsertHypervisorParams{
			HostID: nodeHostID, Platform: inv.Platform, PlatformName: inv.PlatformName, Version: inv.Version, IDLabel: inv.IDLabel,
			NodeName: inv.NodeName, ClusterKey: inv.ClusterKey, ClusterName: inv.ClusterName, Clustered: inv.Clustered,
			InventoryAllowed: inv.InventoryAllowed, SnapshotsAllowed: inv.Snapshots.Allowed, MaxUsedPercent: inv.Snapshots.MaxUsedPercent,
			Capabilities: caps, ReportedAt: timestamptz(now),
		}); err != nil {
			return err
		}
		if !inv.InventoryAllowed {
			return q.DeleteHypervisorGuests(ctx, nodeHostID)
		}
		if err := q.UpsertHypervisorGuests(ctx, db.UpsertHypervisorGuestsParams{NodeHostID: nodeHostID, SeenAt: timestamptz(now), Payload: payload}); err != nil {
			return err
		}
		if err := q.MarkHypervisorGuestsGone(ctx, db.MarkHypervisorGuestsGoneParams{SeenAt: timestamptz(now), NodeHostID: nodeHostID, Reported: reported}); err != nil {
			return err
		}
		return q.DeleteHypervisorGuestsGoneBefore(ctx, db.DeleteHypervisorGuestsGoneBeforeParams{NodeHostID: nodeHostID, Before: timestamptz(now.Add(-hypervisor.KeepGoneFor))})
	})
}

// MatchAfterReport runs matching when a host report changed an identifier that a known guest has.
func (s *HypervisorsStore) MatchAfterReport(ctx context.Context, before *models.Host, machineID string, interfaces []byte, now time.Time) error {
	ids := map[string]int{}
	add := func(side int, machine string, raw []byte) {
		if machine != "" {
			ids["u"+strings.ToLower(machine)] |= side
		}
		for _, m := range interfaceMACs(raw) {
			ids["m"+m] |= side
		}
	}
	oldMachine := ""
	if before.MachineID != nil {
		oldMachine = *before.MachineID
	}
	if machineID == "" {
		machineID = oldMachine
	}
	if len(interfaces) == 0 {
		interfaces = before.NetworkInterfaces
	}
	add(1, oldMachine, before.NetworkInterfaces)
	add(2, machineID, interfaces)
	uuids, macs := []string{}, []string{}
	for id, sides := range ids {
		if sides == 3 {
			continue
		}
		if id[0] == 'u' {
			uuids = append(uuids, id[1:])
		} else {
			macs = append(macs, id[1:])
		}
	}
	if len(uuids)+len(macs) == 0 {
		return nil
	}
	known, err := s.db.DB(ctx).Queries.HypervisorGuestsHaveIdentity(ctx, db.HypervisorGuestsHaveIdentityParams{Uuids: uuids, Macs: macs})
	if err != nil || !known {
		return err
	}
	return s.matchingTx(ctx, now, AuditEntry{}, func(*db.Queries) error { return nil })
}

func interfaceMACs(raw []byte) []string {
	var ifaces []struct {
		MACAddress string `json:"macAddress"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &ifaces) != nil {
		return nil
	}
	out := make([]string, 0, len(ifaces))
	for _, i := range ifaces {
		if i.MACAddress != "" {
			out = append(out, strings.ToLower(i.MACAddress))
		}
	}
	return out
}

func matchLinks(ctx context.Context, q *db.Queries, now time.Time, audit AuditEntry) error {
	guestRows, err := q.ListGuestsForMatching(ctx)
	if err != nil {
		return err
	}
	edgeRows, err := q.ListHostsMatchingGuests(ctx)
	if err != nil {
		return err
	}
	linkRows, err := q.ListHypervisorLinks(ctx)
	if err != nil {
		return err
	}
	guests := make([]hypervisor.Guest, len(guestRows))
	info := make(map[string]db.ListGuestsForMatchingRow, len(guestRows))
	for i, g := range guestRows {
		info[g.ID] = g
		guests[i] = matchGuest(g)
	}
	edges := make([]hypervisor.Edge, len(edgeRows))
	for i, e := range edgeRows {
		edges[i] = hypervisor.Edge{HostID: e.HostID, GuestID: e.GuestID, ByUUID: e.ByUuid, ByMAC: e.ByMac}
	}
	links := make([]hypervisor.Link, len(linkRows))
	for i, l := range linkRows {
		links[i] = linkFromRow(l)
	}
	return applyLinkChanges(ctx, q, now, audit, hypervisor.Match(now, guests, edges, links), info)
}

func applyLinkChanges(ctx context.Context, q *db.Queries, now time.Time, audit AuditEntry, changes []hypervisor.Change, info map[string]db.ListGuestsForMatchingRow) error {
	if len(changes) == 0 {
		return nil
	}
	hostIDs := make([]string, len(changes))
	for i, c := range changes {
		hostIDs[i] = c.HostID
	}
	if err := q.ReleaseHypervisorLinkGuests(ctx, hostIDs); err != nil {
		return err
	}
	nameRows, err := q.ListHostNames(ctx, hostIDs)
	if err != nil {
		return err
	}
	names := make(map[string]string, len(nameRows))
	for _, n := range nameRows {
		names[n.ID] = n.FriendlyName
	}
	for _, c := range changes {
		if c.After == nil {
			err = q.DeleteHypervisorLink(ctx, c.HostID)
		} else {
			err = saveLink(ctx, q, *c.After, now)
		}
		if err != nil {
			return err
		}
		event, guestID, method, problem := linkEvent(c)
		if event == "" {
			continue
		}
		e := audit
		e.Event, e.Success = event, true
		e.Metadata = map[string]any{"host_id": c.HostID, "host_name": names[c.HostID], "automatic": audit.ActorUserID == ""}
		if g, ok := info[guestID]; ok {
			e.Metadata["node_host_id"], e.Metadata["node_name"], e.Metadata["external_id"] = g.NodeHostID, g.NodeName, g.ExternalID
		}
		if method != nil {
			e.Metadata["method"] = *method
		}
		if problem != nil {
			e.Metadata["problem"] = *problem
		}
		if err := insertAuditLog(ctx, q, e); err != nil {
			return err
		}
	}
	return nil
}

func linkEvent(c hypervisor.Change) (event, guestID string, method, problem *string) {
	var before, after hypervisor.Link
	if c.Before != nil {
		before = *c.Before
	}
	if c.After != nil {
		after = *c.After
	}
	deref := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	switch old, cur := deref(before.GuestID), deref(after.GuestID); {
	case after.Problem != nil && deref(after.Problem) != deref(before.Problem):
		if cur == "" {
			cur = old
		}
		return AuditHypervisorLinkProblem, cur, after.Method, after.Problem
	case cur != "" && cur != old:
		return AuditHypervisorLinkSet, cur, after.Method, nil
	case old != "" && cur == "", after.Unlinked && !before.Unlinked:
		return AuditHypervisorLinkRemoved, old, before.Method, nil
	}
	return "", "", nil, nil
}

func matchGuest(g db.ListGuestsForMatchingRow) hypervisor.Guest {
	return hypervisor.Guest{ID: g.ID, ExternalID: g.ExternalID, HardwareUUID: g.HardwareUuid, PlatformUID: g.PlatformUid, MACs: g.Macs,
		Gone: g.Gone, ClusterKey: g.ClusterKey, NodeReportedAt: g.ReportedAt.Time}
}

func linkFromRow(l db.HostHypervisorLink) hypervisor.Link {
	return hypervisor.Link{HostID: l.HostID, GuestID: l.GuestID, Method: l.Method, Trust: l.Trust, VerifiedBy: l.VerifiedBy,
		VerifiedByUserID: l.VerifiedByUserID, VerifiedAt: pgtime.PtrTz(l.VerifiedAt), PinnedClusterKey: l.PinnedClusterKey,
		PinnedExternalID: l.PinnedExternalID, PinnedUUID: l.PinnedUuid, PinnedUID: l.PinnedUid, Unlinked: l.Unlinked, Problem: l.Problem}
}

func saveLink(ctx context.Context, q *db.Queries, l hypervisor.Link, now time.Time) error {
	return q.SaveHypervisorLink(ctx, db.SaveHypervisorLinkParams{HostID: l.HostID, GuestID: l.GuestID, Method: l.Method, Trust: l.Trust,
		VerifiedBy: l.VerifiedBy, VerifiedByUserID: l.VerifiedByUserID, VerifiedAt: pgtime.FromPtrTz(l.VerifiedAt), PinnedClusterKey: l.PinnedClusterKey,
		PinnedExternalID: l.PinnedExternalID, PinnedUuid: l.PinnedUUID, PinnedUid: l.PinnedUID, Unlinked: l.Unlinked, Problem: l.Problem,
		CreatedAt: timestamptz(now), UpdatedAt: timestamptz(now)})
}

func currentLink(ctx context.Context, q *db.Queries, hostID string) (*hypervisor.Link, error) {
	row, err := q.GetHypervisorLink(ctx, hostID)
	found, err := nilIfNoRows(&row, err)
	if err != nil || found == nil {
		return nil, err
	}
	l := linkFromRow(*found)
	return &l, nil
}

// SetLink links a host to the guest a person picked.
func (s *HypervisorsStore) SetLink(ctx context.Context, hostID, guestID string, audit AuditEntry, now time.Time) error {
	return s.matchingTx(ctx, now, audit, func(q *db.Queries) error {
		guests, err := q.ListGuestsForMatching(ctx)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(guests, func(g db.ListGuestsForMatchingRow) bool { return g.ID == guestID })
		if i < 0 || guests[i].Gone {
			return ErrGuestNotFound
		}
		g := guests[i]
		if g.NodeHostID == hostID {
			return ErrGuestOnOwnHost
		}
		holder, err := q.GetHypervisorLinkByGuest(ctx, &guestID)
		if found, err := nilIfNoRows(&holder, err); err != nil {
			return err
		} else if found != nil && found.HostID != hostID {
			return guestLinkedError(ctx, q, found.HostID, g)
		}
		before, err := currentLink(ctx, q, hostID)
		if err != nil {
			return err
		}
		method := hypervisor.MethodManual
		after := hypervisor.Link{HostID: hostID, Trust: hypervisor.TrustLinked}
		if before != nil && before.GuestID != nil && *before.GuestID == guestID && before.Problem == nil {
			after = *before
		} else {
			after.Pin(matchGuest(g))
		}
		after.Method = &method
		return applyLinkChanges(ctx, q, now, audit, []hypervisor.Change{{HostID: hostID, Before: before, After: &after}},
			map[string]db.ListGuestsForMatchingRow{g.ID: g})
	})
}

func guestLinkedError(ctx context.Context, q *db.Queries, holderID string, g db.ListGuestsForMatchingRow) error {
	e := &GuestLinkedError{HostID: holderID, ExternalID: g.ExternalID}
	names, err := q.ListHostNames(ctx, []string{holderID})
	if err != nil {
		return err
	}
	if len(names) > 0 {
		e.HostName = names[0].FriendlyName
	}
	h, err := q.GetHypervisor(ctx, g.NodeHostID)
	if err != nil {
		return err
	}
	e.IDLabel = h.IDLabel
	return e
}

// RemoveLink unlinks a host and stops automatic linking for it.
func (s *HypervisorsStore) RemoveLink(ctx context.Context, hostID string, audit AuditEntry, now time.Time) error {
	return s.matchingTx(ctx, now, audit, func(q *db.Queries) error {
		before, err := currentLink(ctx, q, hostID)
		if err != nil || (before != nil && before.Unlinked) {
			return err
		}
		info, err := linkedGuestInfo(ctx, q, before)
		if err != nil {
			return err
		}
		after := hypervisor.Link{HostID: hostID, Trust: hypervisor.TrustLinked, Unlinked: true}
		return applyLinkChanges(ctx, q, now, audit, []hypervisor.Change{{HostID: hostID, Before: before, After: &after}}, info)
	})
}

func linkedGuestInfo(ctx context.Context, q *db.Queries, l *hypervisor.Link) (map[string]db.ListGuestsForMatchingRow, error) {
	if l == nil || l.GuestID == nil {
		return nil, nil
	}
	guests, err := q.ListGuestsForMatching(ctx)
	if err != nil {
		return nil, err
	}
	for _, g := range guests {
		if g.ID == *l.GuestID {
			return map[string]db.ListGuestsForMatchingRow{g.ID: g}, nil
		}
	}
	return nil, nil
}

// DetectLink allows automatic linking again and runs it. A link a person picked is kept.
func (s *HypervisorsStore) DetectLink(ctx context.Context, hostID string, audit AuditEntry, now time.Time) error {
	return s.matchingTx(ctx, now, audit, func(q *db.Queries) error {
		l, err := currentLink(ctx, q, hostID)
		if err != nil || l == nil {
			return err
		}
		manual := l.Method != nil && *l.Method == hypervisor.MethodManual
		if l.Unlinked || (!manual && l.Problem != nil) {
			return q.DeleteHypervisorLink(ctx, hostID)
		}
		return nil
	})
}

// GuestNode is the node a guest runs on, as the UI shows it.
type GuestNode struct {
	HostID       string  `json:"host_id"`
	Name         string  `json:"name"`
	Platform     string  `json:"platform"`
	PlatformName string  `json:"platform_name"`
	ClusterName  *string `json:"cluster_name"`
}

// GuestRef is a guest as the UI shows it.
type GuestRef struct {
	ID         string `json:"id"`
	ExternalID string `json:"external_id"`
	IDLabel    string `json:"id_label"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	State      string `json:"state"`
}

// LinkedGuest is a guest with its node.
type LinkedGuest struct {
	GuestRef
	Node       GuestNode `json:"node"`
	NodeAPIID  string    `json:"-"`
	ReportedAt time.Time `json:"-"`
}

// HypervisorLinkView is the link of one host with everything the link card shows.
type HypervisorLinkView struct {
	Link       *hypervisor.Link
	Guest      *LinkedGuest
	Candidates []LinkedGuest
}

// GetLink returns the link of a host. An existing host without a link gives an empty view.
func (s *HypervisorsStore) GetLink(ctx context.Context, hostID string) (*HypervisorLinkView, error) {
	q := s.db.DB(ctx).Queries
	l, err := currentLink(ctx, q, hostID)
	if err != nil {
		return nil, err
	}
	v := &HypervisorLinkView{Link: l, Candidates: []LinkedGuest{}}
	if l == nil {
		return v, nil
	}
	if l.GuestID != nil {
		guests, err := linkedGuests(ctx, q, []string{*l.GuestID})
		if err != nil {
			return nil, err
		}
		if len(guests) > 0 {
			v.Guest = &guests[0]
		}
		return v, nil
	}
	if l.Problem != nil && *l.Problem == hypervisor.ProblemAmbiguous {
		ids, err := q.ListCandidateGuestIDs(ctx, db.ListCandidateGuestIDsParams{HostID: hostID, RowLimit: maxLinkCandidates})
		if err != nil {
			return nil, err
		}
		if v.Candidates, err = linkedGuests(ctx, q, ids); err != nil {
			return nil, err
		}
	}
	return v, nil
}

func linkedGuests(ctx context.Context, q *db.Queries, ids []string) ([]LinkedGuest, error) {
	rows, err := q.GetHypervisorGuests(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]LinkedGuest, len(rows))
	for i, r := range rows {
		out[i] = LinkedGuest{
			GuestRef:  GuestRef{ID: r.ID, ExternalID: r.ExternalID, IDLabel: r.IDLabel, Kind: r.Kind, Name: r.Name, State: r.State},
			Node:      GuestNode{HostID: r.NodeHostID, Name: r.NodeLabel, Platform: r.Platform, PlatformName: r.PlatformName, ClusterName: r.ClusterName},
			NodeAPIID: r.NodeApiID, ReportedAt: r.ReportedAt.Time,
		}
	}
	return out, nil
}

// LinkedHost names the host linked to a guest.
type LinkedHost struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// NodeGuest is one guest in a node's list.
type NodeGuest struct {
	GuestRef
	Host   *LinkedHost `json:"host"`
	Method *string     `json:"method"`
	Trust  *string     `json:"trust"`
}

// NodeGuests is a page of a node's guests.
type NodeGuests struct {
	Total            int         `json:"total"`
	WithHost         int         `json:"with_host"`
	Matching         int         `json:"matching"`
	ReportedAt       *time.Time  `json:"reported_at"`
	InventoryAllowed bool        `json:"inventory_allowed"`
	SnapshotsAllowed bool        `json:"snapshots_allowed"`
	Guests           []NodeGuest `json:"guests"`
}

// ListNodeGuests returns a node's guests. filter is all, with or without; search arrives LIKE-escaped.
func (s *HypervisorsStore) ListNodeGuests(ctx context.Context, nodeHostID, filter, search string, limit, offset int) (*NodeGuests, error) {
	q := s.db.DB(ctx).Queries
	out := &NodeGuests{Guests: []NodeGuest{}}
	row, err := q.GetHypervisor(ctx, nodeHostID)
	node, err := nilIfNoRows(&row, err)
	if err != nil || node == nil {
		return out, err
	}
	out.ReportedAt, out.InventoryAllowed, out.SnapshotsAllowed = pgtime.PtrTz(node.ReportedAt), node.InventoryAllowed, node.SnapshotsAllowed
	counts, err := q.CountNodeGuests(ctx, db.CountNodeGuestsParams{LinkFilter: filter, Search: nilIfEmpty(search), NodeHostID: nodeHostID})
	if err != nil {
		return nil, err
	}
	out.Total, out.WithHost, out.Matching = int(counts.Total), int(counts.WithHost), int(counts.Matching)
	rows, err := q.ListNodeGuests(ctx, db.ListNodeGuestsParams{NodeHostID: nodeHostID, LinkFilter: filter, Search: nilIfEmpty(search),
		RowLimit: safeconv.ClampToInt32(limit), RowOffset: safeconv.ClampToInt32(offset)})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out.Guests = append(out.Guests, NodeGuest{
			GuestRef: GuestRef{ID: r.ID, ExternalID: r.ExternalID, IDLabel: node.IDLabel, Kind: r.Kind, Name: r.Name, State: r.State},
			Host:     linkedHost(r.LinkedHostID, r.LinkedHostName), Method: r.Method, Trust: r.Trust,
		})
	}
	return out, nil
}

func linkedHost(id, name *string) *LinkedHost {
	if id == nil {
		return nil
	}
	h := &LinkedHost{ID: *id}
	if name != nil {
		h.Name = *name
	}
	return h
}

// PickerGuest is one guest a host can be linked to.
type PickerGuest struct {
	GuestRef
	Node GuestNode   `json:"node"`
	Host *LinkedHost `json:"host"`
}

// ListPickerGuests returns guests of every node for the link picker, and how many match.
func (s *HypervisorsStore) ListPickerGuests(ctx context.Context, search string, unlinkedOnly bool, limit int) ([]PickerGuest, int, error) {
	rows, err := s.db.DB(ctx).Queries.ListGuestsForPicker(ctx, db.ListGuestsForPickerParams{UnlinkedOnly: unlinkedOnly, Search: nilIfEmpty(search), RowLimit: safeconv.ClampToInt32(limit)})
	if err != nil {
		return nil, 0, err
	}
	out, total := make([]PickerGuest, len(rows)), 0
	for i, r := range rows {
		total = int(r.Total)
		out[i] = PickerGuest{
			GuestRef: GuestRef{ID: r.ID, ExternalID: r.ExternalID, IDLabel: r.IDLabel, Kind: r.Kind, Name: r.Name, State: r.State},
			Node:     GuestNode{HostID: r.NodeHostID, Name: r.NodeLabel, Platform: r.Platform, PlatformName: r.PlatformName, ClusterName: r.ClusterName},
			Host:     linkedHost(r.LinkedHostID, r.LinkedHostName),
		}
	}
	return out, total, nil
}

// HostHypervisor is the hypervisor column of the hosts list.
type HostHypervisor struct {
	NodeHostID string `json:"node_host_id"`
	NodeName   string `json:"node_name"`
	Platform   string `json:"platform"`
	ExternalID string `json:"external_id"`
	IDLabel    string `json:"id_label"`
	Kind       string `json:"kind"`
}

func hostHypervisors(ctx context.Context, q *db.Queries, hostIDs []string) (map[string]*HostHypervisor, error) {
	rows, err := q.ListHostHypervisors(ctx, hostIDs)
	if err != nil {
		return nil, err
	}
	out := make(map[string]*HostHypervisor, len(rows))
	for _, r := range rows {
		out[r.HostID] = &HostHypervisor{NodeHostID: r.NodeHostID, NodeName: r.NodeLabel, Platform: r.Platform, ExternalID: r.ExternalID, IDLabel: r.IDLabel, Kind: r.Kind}
	}
	return out, nil
}
