package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/hypervisor"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/safeconv"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

// Audit events for hypervisor links.
const (
	AuditHypervisorLinkSet     = "hypervisor_link_set"
	AuditHypervisorLinkRemoved = "hypervisor_link_removed"
	AuditHypervisorLinkProblem = "hypervisor_link_problem"
	AuditHypervisorReported    = "hypervisor_reported"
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

const (
	matchingTries            = 3
	matchingLockTimeout      = "5s"
	matchingStatementTimeout = "10s"
	matchingLimit            = 20 * time.Second
)

// matchingTx runs fn under one lock per database and, when fn asks for it, brings every link up to date. audit is used
// for the links of hostID, the host a person changed; links of other hosts that change with it are automatic.
func (s *HypervisorsStore) matchingTx(ctx context.Context, now time.Time, hostID string, audit AuditEntry, fn func(q *db.Queries) (match bool, err error)) error {
	return matchingTx(ctx, s.db.DB(ctx), now, hostID, audit, fn)
}

func matchingTx(ctx context.Context, d *database.DB, now time.Time, hostID string, audit AuditEntry, fn func(q *db.Queries) (bool, error)) error {
	leave, err := linkQueues.enter(ctx, d)
	if err != nil {
		return err
	}
	defer leave()
	limited, cancel := context.WithTimeout(ctx, matchingLimit)
	defer cancel()
	err = retryHypervisorTx(func() error { return matchingOnce(limited, d, now, hostID, audit, fn) })
	if err != nil && limited.Err() != nil && ctx.Err() == nil {
		return fmt.Errorf("%w: %w", ErrMatchingBusy, err)
	}
	return err
}

// retryHypervisorTx tries again when a host or guest was deleted meanwhile, and names the errors of the time limits.
func retryHypervisorTx(run func() error) error {
	for try := 1; ; try++ {
		err := run()
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) {
			return err
		}
		switch pgErr.Code {
		case "55P03", "57014":
			return fmt.Errorf("%w: %w", ErrMatchingBusy, err)
		case "23503":
		default:
			if !database.IsRetryable(err) {
				return err
			}
		}
		if try == matchingTries {
			return err
		}
	}
}

func beginLimited(ctx context.Context, d *database.DB) (pgx.Tx, error) {
	tx, err := d.Begin(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '"+matchingLockTimeout+"'; SET LOCAL statement_timeout = '"+matchingStatementTimeout+"'"); err != nil {
		_ = tx.Rollback(context.WithoutCancel(ctx))
		return nil, err
	}
	return tx, nil
}

func matchingOnce(ctx context.Context, d *database.DB, now time.Time, hostID string, audit AuditEntry, fn func(q *db.Queries) (bool, error)) error {
	tx, err := beginLimited(ctx, d)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := d.Queries.WithTx(tx)
	if err := q.LockHypervisorMatching(ctx); err != nil {
		return err
	}
	match, err := fn(q)
	if err != nil {
		return err
	}
	if match {
		// With a cached generic plan the lookup by MAC address compares every address with every other.
		setCustomPlans(ctx, tx)
		if err := matchLinks(ctx, q, now, hostID, audit); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// fitting returns what can be stored of a node's list when the node or the context has no room for all of it. A guest that is here
// keeps its place and takes its changes along, unless it has more addresses now. The rest follows in the order of the list, and
// what finds no room is waiting.
func fitting(n db.CountContextGuestsRow, known []db.ListNodeGuestIdentitiesRow, guests []hypervisor.ReportedGuest) (taken []hypervisor.ReportedGuest, waiting map[string]bool) {
	room := max(int(n.Own), hypervisor.MaxContextGuests-int(n.Others))
	roomMACs := min(hypervisor.MaxNodeMACs, max(int(n.OwnMacs), hypervisor.MaxContextMACs-int(n.OtherMacs)))
	here := make(map[string]int, len(known))
	for _, k := range known {
		if !k.Gone {
			here[k.ExternalID] = len(k.Macs)
		}
	}
	for _, g := range guests {
		if macs, ok := here[g.ExternalID]; ok {
			room--
			roomMACs -= macs
		}
	}
	taken, waiting = make([]hypervisor.ReportedGuest, 0, len(guests)), map[string]bool{}
	for _, g := range guests {
		macs, ok := here[g.ExternalID]
		place, more := 1, len(g.MACs)-macs
		if ok {
			place = 0
		}
		if (ok && more <= 0) || (place <= room && more <= roomMACs) {
			room -= place
			roomMACs -= more
			taken = append(taken, g)
		} else {
			waiting[g.ExternalID] = true
		}
	}
	return taken, waiting
}

// ErrInventoryTooSoon is returned for a guest list that follows the node's last one too closely.
var ErrInventoryTooSoon = errors.New("guest list sent too soon after the last one")

// SaveInventory replaces the guests of one node. Only that node's rows are written, and it does not wait for matching.
// match reports whether links must be matched again, because something they depend on changed: an identifier, the
// cluster, which guests there are, or a node going silent or coming back. leftOut is how many guests found no room.
func (s *HypervisorsStore) SaveInventory(ctx context.Context, nodeHostID string, inv *hypervisor.Inventory, now time.Time) (match bool, leftOut int, err error) {
	caps, err := json.Marshal(inv.Capabilities)
	if err != nil {
		return false, 0, err
	}
	err = s.inventoryTx(ctx, func(q *db.Queries) error {
		match, leftOut, err = saveInventory(ctx, q, nodeHostID, inv, caps, now)
		return err
	})
	return match, leftOut, err
}

func guestRows(guests []hypervisor.ReportedGuest) ([]byte, error) {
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
	rows := make([]row, len(guests))
	for i, g := range guests {
		rows[i] = row{uuid.NewString(), g.ExternalID, g.Name, g.Kind, g.State, g.HardwareUUID, g.PlatformUID, g.MACs, g.Snapshot}
	}
	return json.Marshal(rows)
}

func (s *HypervisorsStore) inventoryTx(ctx context.Context, fn func(q *db.Queries) error) error {
	d := s.db.DB(ctx)
	leave, err := inventoryQueues.enter(ctx, d)
	if err != nil {
		return err
	}
	defer leave()
	return retryHypervisorTx(func() error {
		tx, err := beginLimited(ctx, d)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
		if err := fn(d.Queries.WithTx(tx)); err != nil {
			return err
		}
		return tx.Commit(ctx)
	})
}

func saveInventory(ctx context.Context, q *db.Queries, nodeHostID string, inv *hypervisor.Inventory, caps []byte, now time.Time) (match bool, leftOut int, err error) {
	row, err := q.LockHypervisor(ctx, nodeHostID)
	before, err := nilIfNoRows(&row, err)
	if err != nil {
		return false, 0, err
	}
	if before != nil && now.Sub(before.ReportedAt.Time) < hypervisor.MinInventoryGap {
		return false, 0, ErrInventoryTooSoon
	}
	known, err := q.ListNodeGuestIdentities(ctx, nodeHostID)
	if err != nil {
		return false, 0, err
	}
	n, err := q.CountContextGuests(ctx, nodeHostID)
	if err != nil {
		return false, 0, err
	}
	guests, waiting := fitting(n, known, inv.Guests)
	leftOut = len(waiting)
	replaced, changed := compareGuests(slices.DeleteFunc(slices.Clone(known), func(k db.ListNodeGuestIdentitiesRow) bool { return waiting[k.ExternalID] }), guests)
	if len(replaced) > 0 {
		// The one write outside this node's rows. Under the lock, or a match that is running now could put the trust back.
		if err := q.LockHypervisorMatching(ctx); err != nil {
			return false, 0, err
		}
	}
	if before == nil || before.ClusterKey != inv.ClusterKey || now.Sub(before.ReportedAt.Time) > hypervisor.StaleAfter {
		changed = true
	} else if !changed {
		// A silent node's guest may now be this node's. Each node notices that once, at its first report after.
		if changed, err = q.TwinWentSilent(ctx, db.TwinWentSilentParams{NodeHostID: nodeHostID, ClusterKey: inv.ClusterKey,
			After: timestamptz(before.ReportedAt.Time.Add(-hypervisor.StaleAfter)), Until: timestamptz(now.Add(-hypervisor.StaleAfter))}); err != nil {
			return false, 0, err
		}
	}
	if err := q.UpsertHypervisor(ctx, db.UpsertHypervisorParams{
		HostID: nodeHostID, Platform: inv.Platform, PlatformName: inv.PlatformName, Version: inv.Version, IDLabel: inv.IDLabel,
		NodeName: inv.NodeName, ClusterKey: inv.ClusterKey, ClusterName: inv.ClusterName, Clustered: inv.Clustered,
		InventoryAllowed: inv.InventoryAllowed, SnapshotsAllowed: inv.Snapshots.Allowed, MaxUsedPercent: inv.Snapshots.MaxUsedPercent,
		Capabilities: caps, ReportedAt: timestamptz(now), LeftOut: safeconv.ClampToInt32(leftOut),
	}); err != nil {
		return false, 0, err
	}
	if before == nil {
		if err := auditNewHypervisor(ctx, q, nodeHostID, inv); err != nil {
			return false, 0, err
		}
	}
	if !inv.InventoryAllowed {
		return changed || len(known) > 0, 0, q.DeleteHypervisorGuests(ctx, nodeHostID)
	}
	if len(replaced) > 0 {
		if err := flagReplacedGuests(ctx, q, nodeHostID, replaced, now); err != nil {
			return false, 0, err
		}
	}
	payload, err := guestRows(guests)
	if err != nil {
		return false, 0, err
	}
	if err := q.UpsertHypervisorGuests(ctx, db.UpsertHypervisorGuestsParams{NodeHostID: nodeHostID, SeenAt: timestamptz(now), Payload: payload}); err != nil {
		return false, 0, err
	}
	reported := make([]string, len(inv.Guests))
	for i, g := range inv.Guests {
		reported[i] = g.ExternalID
	}
	if err := q.MarkHypervisorGuestsGone(ctx, db.MarkHypervisorGuestsGoneParams{SeenAt: timestamptz(now), NodeHostID: nodeHostID, Reported: reported}); err != nil {
		return false, 0, err
	}
	expired, err := q.DeleteHypervisorGuestsNotNeeded(ctx, db.DeleteHypervisorGuestsNotNeededParams{NodeHostID: nodeHostID, Before: timestamptz(now.Add(-hypervisor.KeepGoneFor))})
	return changed || expired > 0, leftOut, err
}

func auditNewHypervisor(ctx context.Context, q *db.Queries, nodeHostID string, inv *hypervisor.Inventory) error {
	names, err := q.ListHostNames(ctx, []string{nodeHostID})
	if err != nil {
		return err
	}
	meta := map[string]any{"host_id": nodeHostID, "node_name": inv.NodeName, "platform_name": inv.PlatformName, "guests": len(inv.Guests), "automatic": true}
	if len(names) > 0 {
		meta["host_name"] = names[0].FriendlyName
	}
	if inv.ClusterName != nil {
		meta["cluster_name"] = *inv.ClusterName
	}
	return insertAuditLog(ctx, q, AuditEntry{Event: AuditHypervisorReported, Success: true, Metadata: meta})
}

// ForgetNode removes a host's hypervisor data when its agent says that the host no longer is one.
func (s *HypervisorsStore) ForgetNode(ctx context.Context, nodeHostID string) (match bool, err error) {
	err = s.inventoryTx(ctx, func(q *db.Queries) error {
		n, err := q.DeleteHypervisor(ctx, nodeHostID)
		match = n > 0
		return err
	})
	return match, err
}

// Match brings every link up to date. started runs once the turn has come, before anything is read: a change that is
// marked after it needs another run.
func (s *HypervisorsStore) Match(ctx context.Context, now time.Time, started func()) error {
	return s.matchingTx(ctx, now, "", AuditEntry{}, func(q *db.Queries) (bool, error) {
		if started != nil {
			started()
		}
		return q.AnyHypervisorData(ctx)
	})
}

// Tidy removes nodes that sent no list for KeepSilentNodeFor and matches once more, so a change whose mark was lost is
// picked up too.
func (s *HypervisorsStore) Tidy(ctx context.Context, now time.Time) error {
	d := s.db.DB(ctx)
	if any, err := d.Queries.AnyHypervisorData(ctx); err != nil || !any {
		return err
	}
	return s.matchingTx(ctx, now, "", AuditEntry{}, func(q *db.Queries) (bool, error) {
		return true, q.DeleteHypervisorsSilentSince(ctx, timestamptz(now.Add(-hypervisor.KeepSilentNodeFor)))
	})
}

// IsNode reports whether a host has sent a guest list.
func (s *HypervisorsStore) IsNode(ctx context.Context, hostID string) (bool, error) {
	return s.db.DB(ctx).Queries.IsHypervisor(ctx, hostID)
}

// compareGuests reports whether anything links depend on differs from what is stored, and which IDs now belong to
// another guest that only its MAC addresses tell apart.
func compareGuests(known []db.ListNodeGuestIdentitiesRow, reported []hypervisor.ReportedGuest) (replaced []string, changed bool) {
	byID := make(map[string]db.ListNodeGuestIdentitiesRow, len(known))
	present := 0
	for _, k := range known {
		byID[k.ExternalID] = k
		if !k.Gone {
			present++
		}
	}
	changed = present != len(reported)
	for _, g := range reported {
		k, ok := byID[g.ExternalID]
		if !ok {
			changed = true
			continue
		}
		if k.Gone || k.Kind != g.Kind || !samePtr(k.HardwareUuid, g.HardwareUUID) || !samePtr(k.PlatformUid, g.PlatformUID) || !slices.Equal(k.Macs, g.MACs) {
			changed = true
		}
		unnamed := k.HardwareUuid == nil && g.HardwareUUID == nil && (k.PlatformUid == nil || g.PlatformUID == nil)
		if unnamed && len(k.Macs) > 0 && !slices.ContainsFunc(g.MACs, func(m string) bool { return slices.Contains(k.Macs, m) }) {
			replaced = append(replaced, g.ExternalID)
		}
	}
	return replaced, changed
}

func samePtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// flagReplacedGuests drops the trust of links whose guest is another one now. Matching cannot see this: the links pin
// no MAC address.
func flagReplacedGuests(ctx context.Context, q *db.Queries, nodeHostID string, externalIDs []string, now time.Time) error {
	rows, err := q.ListLinksOfGuests(ctx, db.ListLinksOfGuestsParams{NodeHostID: nodeHostID, ExternalIds: externalIDs})
	if err != nil {
		return err
	}
	changes, info := []hypervisor.Change{}, map[string]db.ListGuestsForMatchingRow{}
	guests, err := q.ListGuestsForMatching(ctx)
	if err != nil {
		return err
	}
	for _, g := range guests {
		info[g.ID] = g
	}
	for _, row := range rows {
		before := linkFromRow(row)
		if before.Problem != nil && *before.Problem == hypervisor.ProblemChanged {
			continue
		}
		after := before
		after.DropTrust()
		after.Problem = ptrTo(hypervisor.ProblemChanged)
		changes = append(changes, hypervisor.Change{HostID: before.HostID, Before: &before, After: &after})
	}
	return applyLinkChanges(ctx, q, now, "", AuditEntry{}, changes, info)
}

func ptrTo[T any](v T) *T { return &v }

// matchAfterHostDelete gives a guest that a deleted host held, or claimed, to a host that still waits for it.
func matchAfterHostDelete(ctx context.Context, d *database.DB) {
	waiting, err := d.Queries.LinksWaitForGuest(ctx)
	if err == nil && waiting {
		err = matchingTx(ctx, d, time.Now().UTC(), "", AuditEntry{}, func(*db.Queries) (bool, error) { return true, nil })
	}
	if err != nil {
		slog.Warn("hypervisor: matching after a host was deleted failed", "error", err)
	}
}

// ReportedInterfaces is what a host had reported before the report that is being stored.
type ReportedInterfaces struct {
	Any  bool
	MACs []string
}

// InterfacesBefore reads what ReportNeedsMatch compares a report with. Call it before the report is stored.
func (s *HypervisorsStore) InterfacesBefore(ctx context.Context, hostID string, withMACs bool) (ReportedInterfaces, error) {
	row, err := s.db.DB(ctx).Queries.GetHostReportedInterfaces(ctx, db.GetHostReportedInterfacesParams{HostID: hostID, WithMacs: withMACs})
	return ReportedInterfaces{Any: row.Reported, MACs: row.Macs}, err
}

// ReportNeedsMatch reports whether a stored host report changed an identifier that a known guest has. macs is nil for a report
// without network interfaces.
func (s *HypervisorsStore) ReportNeedsMatch(ctx context.Context, before *models.Host, had ReportedInterfaces, machineID string, macs []string) (bool, error) {
	// The first report of a host: its machine ID may be known since enrolment, but was never matched.
	first := !had.Any
	old := ""
	if before.MachineID != nil {
		old = strings.ToLower(*before.MachineID)
	}
	machine := strings.ToLower(machineID)
	if machine == "" {
		machine = old
	}
	uuids := []string{}
	if first || machine != old {
		if machine != "" {
			uuids = append(uuids, machine)
		}
		if !first && old != "" {
			uuids = append(uuids, old)
		}
	}
	changed := []string{}
	if macs != nil {
		changed = inOnlyOne(had.MACs, macs)
	}
	if len(uuids)+len(changed) == 0 {
		return false, nil
	}
	return s.db.DB(ctx).Queries.HypervisorGuestsHaveIdentity(ctx, db.HypervisorGuestsHaveIdentityParams{Uuids: uuids, Macs: changed})
}

// inOnlyOne returns the values that just one of the lists has. It sorts both.
func inOnlyOne(a, b []string) []string {
	slices.Sort(a)
	slices.Sort(b)
	a, b = slices.Compact(a), slices.Compact(b)
	out := []string{}
	for len(a) > 0 && len(b) > 0 {
		switch c := strings.Compare(a[0], b[0]); {
		case c == 0:
			a, b = a[1:], b[1:]
		case c < 0:
			out, a = append(out, a[0]), a[1:]
		default:
			out, b = append(out, b[0]), b[1:]
		}
	}
	return append(append(out, a...), b...)
}

// matching is everything matching looks at, as one transaction sees it.
type matching struct {
	guests   []hypervisor.Guest
	evidence hypervisor.Evidence
	links    []hypervisor.Link
	info     map[string]db.ListGuestsForMatchingRow
}

func loadMatching(ctx context.Context, q *db.Queries) (*matching, error) {
	guestRows, err := q.ListGuestsForMatching(ctx)
	if err != nil {
		return nil, err
	}
	m := &matching{guests: make([]hypervisor.Guest, len(guestRows)), info: make(map[string]db.ListGuestsForMatchingRow, len(guestRows))}
	if m.evidence, err = matchingEvidence(ctx, q, guestRows); err != nil {
		return nil, err
	}
	linkRows, err := q.ListHypervisorLinks(ctx)
	if err != nil {
		return nil, err
	}
	for i, g := range guestRows {
		m.info[g.ID], m.guests[i] = g, matchGuest(g)
	}
	m.links = make([]hypervisor.Link, len(linkRows))
	for i, l := range linkRows {
		m.links[i] = linkFromRow(l)
	}
	return m, nil
}

func matchLinks(ctx context.Context, q *db.Queries, now time.Time, hostID string, audit AuditEntry) error {
	m, err := loadMatching(ctx, q)
	if err != nil {
		return err
	}
	return applyLinkChanges(ctx, q, now, hostID, audit, hypervisor.Match(now, m.guests, m.evidence, m.links), m.info)
}

// identifiers finds the guests with a UUID or MAC address by binary search. It holds places in the guest list, not rows.
type identifiers []identifier

type identifier struct {
	value string
	guest int32
}

func (ids identifiers) sorted() identifiers {
	slices.SortFunc(ids, func(a, b identifier) int {
		return cmp.Or(strings.Compare(a.value, b.value), cmp.Compare(a.guest, b.guest))
	})
	return ids
}

func (ids identifiers) values() []string {
	var out []string
	for i, id := range ids {
		if i == 0 || id.value != ids[i-1].value {
			out = append(out, id.value)
		}
	}
	return out
}

// find returns the guests with an identifier. compared is false when too many share it.
func (ids identifiers) find(value string) (found identifiers, compared bool) {
	start := sort.Search(len(ids), func(i int) bool { return ids[i].value >= value })
	end := start
	for end < len(ids) && ids[end].value == value {
		if end++; end-start > hypervisor.MaxShared {
			return nil, false
		}
	}
	return ids[start:end], true
}

// macOfManyHosts is what ListHostsWithMACs returns for an address that more than MaxShared hosts have.
const macOfManyHosts = "-"

// matchingEvidence finds the hosts that share a hardware UUID or MAC address with a guest that is there.
func matchingEvidence(ctx context.Context, q *db.Queries, guests []db.ListGuestsForMatchingRow) (hypervisor.Evidence, error) {
	ev := hypervisor.Evidence{Unknown: map[string]hypervisor.Crowd{}}
	var uuids, macs identifiers
	for i, g := range guests {
		if g.Gone {
			continue
		}
		at := safeconv.ClampToInt32(i)
		if g.Kind == hypervisor.KindVM && g.HardwareUuid != nil {
			uuids = append(uuids, identifier{*g.HardwareUuid, at})
		}
		for _, m := range g.Macs {
			macs = append(macs, identifier{m, at})
		}
	}
	byHost := map[string]*[]hypervisor.Edge{}
	edges := func(host string) *[]hypervisor.Edge {
		if byHost[host] == nil {
			byHost[host] = &[]hypervisor.Edge{}
		}
		return byHost[host]
	}
	add := func(host string, found identifiers, set func(*hypervisor.Edge)) (fits bool) {
		list := edges(host)
		for _, id := range found {
			g := &guests[id.guest]
			if g.NodeHostID == host {
				continue
			}
			i := slices.IndexFunc(*list, func(e hypervisor.Edge) bool { return e.GuestID == g.ID })
			if i < 0 {
				if len(*list) >= 2*hypervisor.MaxShared {
					return false
				}
				i, *list = len(*list), append(*list, hypervisor.Edge{HostID: host, GuestID: g.ID})
			}
			set(&(*list)[i])
		}
		return true
	}
	if len(uuids) > 0 {
		rows, err := q.ListHostsWithMachineIDs(ctx, uuids.sorted().values())
		if err != nil {
			return ev, err
		}
		hosts := map[string]int{}
		for _, r := range rows {
			hosts[r.MachineID]++
		}
		for _, r := range rows {
			found, compared := uuids.find(r.MachineID)
			if !compared || hosts[r.MachineID] > hypervisor.MaxShared {
				ev.Unknown[r.ID] = hypervisor.Crowd{ByUUID: !compared}
				continue
			}
			add(r.ID, found, func(e *hypervisor.Edge) { e.ByUUID = true })
		}
	}
	if len(macs) > 0 {
		rows, err := q.ListHostsWithMACs(ctx, db.ListHostsWithMACsParams{Macs: macs.sorted().values(), Most: hypervisor.MaxShared})
		if err != nil {
			return ev, err
		}
		for _, r := range rows {
			crowd := ev.Unknown[r.ID]
			if r.Mac == macOfManyHosts {
				ev.Unknown[r.ID] = crowd
				continue
			}
			found, compared := macs.find(r.Mac)
			if r.Mac == "" || !compared || !add(r.ID, found, func(e *hypervisor.Edge) { e.ByMAC = true }) {
				crowd.ByMAC = true
				ev.Unknown[r.ID] = crowd
			}
		}
	}
	for _, list := range byHost {
		ev.Edges = append(ev.Edges, *list...)
	}
	slices.SortFunc(ev.Edges, func(a, b hypervisor.Edge) int {
		return cmp.Or(cmp.Compare(a.HostID, b.HostID), cmp.Compare(a.GuestID, b.GuestID))
	})
	return ev, nil
}

func applyLinkChanges(ctx context.Context, q *db.Queries, now time.Time, hostID string, audit AuditEntry, changes []hypervisor.Change, info map[string]db.ListGuestsForMatchingRow) error {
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
		if c.ByPerson {
			event, guestID, method, problem = AuditHypervisorLinkSet, deref(c.After.GuestID), c.After.Method, nil
		}
		if event == "" {
			continue
		}
		if problem != nil && *problem == hypervisor.ProblemAmbiguous && !c.ByPerson {
			if again, err := claimedToday(ctx, q, c.HostID, info[c.ClaimedBy].NodeHostID); err != nil || again {
				if err != nil {
					return err
				}
				continue
			}
		}
		e := AuditEntry{}
		if c.HostID == hostID {
			e = audit
		}
		e.Event, e.Success = event, true
		e.Metadata = map[string]any{"host_id": c.HostID, "host_name": names[c.HostID], "automatic": e.ActorUserID == ""}
		if g, ok := info[guestID]; ok {
			e.Metadata["node_host_id"], e.Metadata["node_name"], e.Metadata["external_id"] = g.NodeHostID, g.NodeName, g.ExternalID
		} else if guestID == "" && c.Before != nil && c.Before.PinnedExternalID != nil {
			e.Metadata["external_id"] = *c.Before.PinnedExternalID
		}
		if g, ok := info[c.ClaimedBy]; ok && event == AuditHypervisorLinkProblem {
			e.Metadata["claimed_by_node_host_id"], e.Metadata["claimed_by_node_name"], e.Metadata["claimed_by_external_id"] = g.NodeHostID, g.NodeName, g.ExternalID
		}
		if method != nil {
			e.Metadata["method"] = *method
		}
		if problem != nil {
			e.Metadata["problem"] = *problem
		}
		if c.ByPerson && c.Before != nil {
			e.Metadata["kept"] = deref(c.Before.GuestID) == guestID
			if c.Before.Problem != nil {
				e.Metadata["settled_problem"] = *c.Before.Problem
			}
		}
		if err := insertAuditLog(ctx, q, e); err != nil {
			return err
		}
	}
	return nil
}

// claimedToday reports whether the audit log has this claim already. A node can make and drop one with every list.
func claimedToday(ctx context.Context, q *db.Queries, hostID, nodeHostID string) (bool, error) {
	_, err := q.ClaimPolicySchedulerLease(ctx, db.ClaimPolicySchedulerLeaseParams{Name: "hypervisor-claim:" + hostID + ":" + nodeHostID, Holder: uuid.NewString(), TtlSeconds: (24 * time.Hour).Seconds()})
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	return false, err
}

func linkEvent(c hypervisor.Change) (event, guestID string, method, problem *string) {
	var before, after hypervisor.Link
	if c.Before != nil {
		before = *c.Before
	}
	if c.After != nil {
		after = *c.After
	}
	switch old, cur := deref(before.GuestID), deref(after.GuestID); {
	case after.Problem != nil && deref(after.Problem) != deref(before.Problem):
		if cur == "" {
			cur = old
		}
		return AuditHypervisorLinkProblem, cur, after.Method, after.Problem
	case cur != "" && cur != old:
		return AuditHypervisorLinkSet, cur, after.Method, nil
	case old != "" && cur == "", after.Unlinked && !before.Unlinked, c.After == nil && before.PinnedExternalID != nil:
		return AuditHypervisorLinkRemoved, old, before.Method, nil
	}
	return "", "", nil, nil
}

func matchGuest(g db.ListGuestsForMatchingRow) hypervisor.Guest {
	return hypervisor.Guest{ID: g.ID, ExternalID: g.ExternalID, HardwareUUID: g.HardwareUuid, PlatformUID: g.PlatformUid, MACs: g.Macs,
		Gone: g.Gone, ClusterKey: g.ClusterKey, FirstSeenAt: g.FirstSeenAt.Time, NodeReportedAt: g.ReportedAt.Time}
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
	return s.matchingTx(ctx, now, hostID, audit, func(q *db.Queries) (bool, error) {
		guests, err := q.ListGuestsForMatching(ctx)
		if err != nil {
			return false, err
		}
		i := slices.IndexFunc(guests, func(g db.ListGuestsForMatchingRow) bool { return g.ID == guestID })
		if i < 0 || guests[i].Gone {
			return false, ErrGuestNotFound
		}
		g := guests[i]
		if g.NodeHostID == hostID {
			return false, ErrGuestOnOwnHost
		}
		holder, err := q.GetHypervisorLinkByGuest(ctx, &guestID)
		if found, err := nilIfNoRows(&holder, err); err != nil {
			return false, err
		} else if found != nil && found.HostID != hostID {
			return false, guestLinkedError(ctx, q, found.HostID, g)
		}
		before, err := currentLink(ctx, q, hostID)
		if err != nil {
			return false, err
		}
		method := hypervisor.MethodManual
		after := hypervisor.Link{HostID: hostID, Trust: hypervisor.TrustLinked}
		if before != nil && deref(before.GuestID) == guestID && (before.Problem == nil || before.OnlyClaimed()) {
			after = *before
		} else {
			after.Pin(matchGuest(g))
		}
		if !after.Proven() {
			after.Method = &method
		}
		return true, applyLinkChanges(ctx, q, now, hostID, audit, []hypervisor.Change{{HostID: hostID, Before: before, After: &after, ByPerson: true}},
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
	return s.matchingTx(ctx, now, hostID, audit, func(q *db.Queries) (bool, error) {
		before, err := currentLink(ctx, q, hostID)
		if err != nil || (before != nil && before.Unlinked) {
			return false, err
		}
		info, err := linkedGuestInfo(ctx, q, before)
		if err != nil {
			return false, err
		}
		after := hypervisor.Link{HostID: hostID, Trust: hypervisor.TrustLinked, Unlinked: true}
		return true, applyLinkChanges(ctx, q, now, hostID, audit, []hypervisor.Change{{HostID: hostID, Before: before, After: &after}}, info)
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

// DetectLink allows automatic linking again and runs it. A link with a problem, picked by a person or not, is replaced when
// exactly one guest matches the host now. Otherwise it stays as it is.
func (s *HypervisorsStore) DetectLink(ctx context.Context, hostID string, audit AuditEntry, now time.Time) error {
	return s.matchingTx(ctx, now, hostID, audit, func(q *db.Queries) (bool, error) {
		l, err := currentLink(ctx, q, hostID)
		if err != nil || l == nil || (l.Problem == nil && !l.Unlinked) || l.OnlyClaimed() {
			return err == nil, err
		}
		if l.Unlinked || l.PinnedExternalID == nil {
			return true, q.DeleteHypervisorLink(ctx, hostID)
		}
		m, err := loadMatching(ctx, q)
		if err != nil {
			return false, err
		}
		found := hypervisor.Replacement(now, m.guests, m.evidence, m.links, hostID)
		if found == nil {
			return true, nil
		}
		return true, applyLinkChanges(ctx, q, now, hostID, audit, []hypervisor.Change{{HostID: hostID, Before: l, After: found, ByPerson: true}}, m.info)
	})
}

// GuestNode is the node a guest runs on, as the UI shows it.
type GuestNode struct {
	HostID       string  `json:"host_id,omitempty"`
	Name         string  `json:"name,omitempty"`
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
	Name       string `json:"name,omitempty"`
	State      string `json:"state"`
}

// Unnamed is the guest for someone who may not see hosts.
func (g GuestRef) Unnamed() GuestRef { g.Name = ""; return g }

// Unnamed is the node for someone who may not see hosts.
func (n GuestNode) Unnamed() GuestNode { n.HostID, n.Name, n.ClusterName = "", "", nil; return n }

// LinkedGuest is a guest with its node.
type LinkedGuest struct {
	GuestRef
	Node       GuestNode   `json:"node"`
	Host       *LinkedHost `json:"host"`
	NodeAPIID  string      `json:"-"`
	ReportedAt time.Time   `json:"-"`
	Gone       bool        `json:"-"`
}

// HypervisorLinkView is the link of one host with everything the link card shows.
type HypervisorLinkView struct {
	Link       *hypervisor.Link
	Guest      *LinkedGuest
	Candidates []LinkedGuest
	// CandidatesTotal counts all guests that match, also those that Candidates leaves out.
	CandidatesTotal int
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
	}
	if l.Problem != nil && *l.Problem == hypervisor.ProblemAmbiguous {
		rows, err := q.ListCandidateGuestIDs(ctx, db.ListCandidateGuestIDsParams{HostID: hostID, RowLimit: maxLinkCandidates})
		if err != nil {
			return nil, err
		}
		ids := make([]string, len(rows))
		for i, r := range rows {
			ids[i], v.CandidatesTotal = r.ID, int(r.Total)
		}
		if v.Candidates, err = linkedGuests(ctx, q, ids); err != nil {
			return nil, err
		}
		slices.SortFunc(v.Candidates, func(a, b LinkedGuest) int { return cmp.Compare(slices.Index(ids, a.ID), slices.Index(ids, b.ID)) })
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
			Host:      linkedHost(r.LinkedHostID, r.LinkedHostName),
			NodeAPIID: r.NodeApiID, ReportedAt: r.ReportedAt.Time, Gone: r.GoneAt.Valid,
		}
	}
	return out, nil
}

// LinkedHost names the host linked to a guest.
type LinkedHost struct {
	ID   string `json:"id,omitempty"`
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
	LeftOut          int         `json:"left_out"`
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
	out.ReportedAt, out.LeftOut = pgtime.PtrTz(node.ReportedAt), int(node.LeftOut)
	out.InventoryAllowed, out.SnapshotsAllowed = node.InventoryAllowed, node.SnapshotsAllowed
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

// ListPickerGuests returns guests of every node for the link picker, and how many match. Without names the search
// covers guest IDs only, or it would tell what the answer leaves out.
func (s *HypervisorsStore) ListPickerGuests(ctx context.Context, search, forHostID string, names, unlinkedOnly bool, limit int) ([]PickerGuest, int, error) {
	rows, err := s.db.DB(ctx).Queries.ListGuestsForPicker(ctx, db.ListGuestsForPickerParams{SearchNames: names, UnlinkedOnly: unlinkedOnly, ForHostID: nilIfEmpty(forHostID), Search: nilIfEmpty(search), RowLimit: safeconv.ClampToInt32(limit)})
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
