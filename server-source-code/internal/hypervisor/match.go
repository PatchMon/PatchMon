package hypervisor

import (
	"maps"
	"slices"
	"time"
)

// Link methods, trust levels and problems.
const (
	MethodUUID   = "uuid"
	MethodMAC    = "mac"
	MethodManual = "manual"

	TrustLinked   = "linked"
	TrustVerified = "verified"

	VerifiedByProof  = "proof"
	VerifiedByPerson = "person"

	ProblemAmbiguous = "ambiguous"
	ProblemChanged   = "changed"
	ProblemGone      = "gone"
	ProblemMismatch  = "mismatch"
)

// Guest is what matching needs to know about a stored guest.
type Guest struct {
	ID             string
	ExternalID     string
	HardwareUUID   *string
	PlatformUID    *string
	MACs           []string
	Gone           bool
	ClusterKey     string
	FirstSeenAt    time.Time
	NodeReportedAt time.Time
}

// copyAfter is how long two nodes may list one guest before it counts as two. A guest that moves is listed by both only
// until its old node reports again.
const copyAfter = 30 * time.Minute

// Edge says which identifiers one host shares with one guest.
type Edge struct {
	HostID  string
	GuestID string
	ByUUID  bool
	ByMAC   bool
}

// Evidence is what hosts and guests have in common. Unknown lists the hosts for which not everything was compared: for them a
// missing edge does not mean that host and guest differ.
type Evidence struct {
	Edges   []Edge
	Unknown map[string]Crowd
}

// Crowd says by which identifiers more guests match a host than are compared. It is empty when an identifier was left out
// because too many hosts have it.
type Crowd struct {
	ByUUID bool
	ByMAC  bool
}

// Link is the link of one host. VerifiedAt stays when the trust is dropped: a link that was verified once does not give way to
// another host by itself.
type Link struct {
	HostID           string
	GuestID          *string
	Method           *string
	Trust            string
	VerifiedBy       *string
	VerifiedByUserID *string
	VerifiedAt       *time.Time
	PinnedClusterKey *string
	PinnedExternalID *string
	PinnedUUID       *string
	PinnedUID        *string
	Unlinked         bool
	Problem          *string
}

// Change is a link before and after matching. After is nil when the link is removed. ClaimedBy is another guest that
// matches the host as well as the linked one.
type Change struct {
	HostID    string
	Before    *Link
	After     *Link
	ClaimedBy string
	// ByPerson says that someone chose this link, which is recorded also when the guest stays the same.
	ByPerson bool
}

// Pin records the identity of the guest a link points to.
func (l *Link) Pin(g Guest) {
	id, key, ext := g.ID, g.ClusterKey, g.ExternalID
	l.GuestID, l.PinnedClusterKey, l.PinnedExternalID = &id, &key, &ext
	l.PinnedUUID, l.PinnedUID = g.HardwareUUID, g.PlatformUID
}

// repin follows the same guest. A uid that is missing now is unknown, not gone, so the old one is kept.
func (l *Link) repin(g Guest) {
	uid := l.PinnedUID
	l.Pin(g)
	if l.PinnedUID == nil {
		l.PinnedUID = uid
	}
}

func (l *Link) differs(g Guest) bool {
	return !equal(l.PinnedUUID, g.HardwareUUID) || !SameUID(l.PinnedUID, g.PlatformUID)
}

// Proven reports whether the guest itself has shown that it is the host.
func (l *Link) Proven() bool {
	return l.Trust == TrustVerified && l.VerifiedBy != nil && *l.VerifiedBy == VerifiedByProof
}

// OnlyClaimed reports whether a proven link is flagged for nothing but another guest that matches the host too.
func (l *Link) OnlyClaimed() bool {
	return l.Proven() && l.Problem != nil && *l.Problem == ProblemAmbiguous
}

// DropTrust makes a link display-only.
func (l *Link) DropTrust() {
	l.Trust, l.VerifiedBy, l.VerifiedByUserID = TrustLinked, nil, nil
}

func newLink(hostID string) *Link { return &Link{HostID: hostID, Trust: TrustLinked} }

type hostEdges struct{ uuid, mac []string }

type matcher struct {
	guests  map[string]Guest
	hosts   map[string]*hostEdges
	byUUID  map[string][]string
	byMAC   map[string][]string
	held    map[string]string
	unknown map[string]Crowd
}

// Match works out what every link should be and returns only the differences. Running it again on its own
// result returns nothing. A guest that a link already holds is never given to another host.
func Match(now time.Time, guests []Guest, ev Evidence, links []Link) []Change {
	state := make(map[string]*Link, len(links))
	first := make(map[string]*Link, len(links))
	for i := range links {
		state[links[i].HostID], first[links[i].HostID] = &links[i], &links[i]
	}
	touched, claims := map[string]bool{}, map[string]string{}
	// One link that moves can free a guest for another, so this goes on until nothing moves.
	for range maxPasses {
		current := make([]Link, 0, len(state))
		for _, l := range state {
			if l != nil {
				current = append(current, *l)
			}
		}
		changes := matchOnce(now, guests, ev, current)
		if len(changes) == 0 {
			break
		}
		for _, c := range changes {
			state[c.HostID], touched[c.HostID], claims[c.HostID] = c.After, true, c.ClaimedBy
		}
	}
	out := make([]Change, 0, len(touched))
	for _, id := range slices.Sorted(maps.Keys(touched)) {
		if !sameLink(first[id], state[id]) {
			out = append(out, Change{HostID: id, Before: first[id], After: state[id], ClaimedBy: claims[id]})
		}
	}
	return out
}

const maxPasses = 10

// Replacement returns the link a host would get if it had none, or nil unless exactly one guest matches it.
func Replacement(now time.Time, guests []Guest, ev Evidence, links []Link, hostID string) *Link {
	if l := newMatcher(now, guests, ev, links).fresh(hostID); l != nil && l.GuestID != nil {
		return l
	}
	return nil
}

func newMatcher(now time.Time, guests []Guest, ev Evidence, links []Link) *matcher {
	m := &matcher{
		guests:  usableGuests(now, guests),
		hosts:   map[string]*hostEdges{},
		byUUID:  map[string][]string{},
		byMAC:   map[string][]string{},
		held:    map[string]string{},
		unknown: ev.Unknown,
	}
	unlinked := map[string]bool{}
	for _, l := range links {
		if l.Unlinked {
			unlinked[l.HostID] = true
		}
		if l.GuestID != nil {
			m.held[*l.GuestID] = l.HostID
		}
	}
	for _, e := range ev.Edges {
		if g, ok := m.guests[e.GuestID]; !ok || g.Gone || unlinked[e.HostID] {
			continue
		}
		h := m.hosts[e.HostID]
		if h == nil {
			h = &hostEdges{}
			m.hosts[e.HostID] = h
		}
		if e.ByUUID {
			h.uuid = append(h.uuid, e.GuestID)
			m.byUUID[e.GuestID] = append(m.byUUID[e.GuestID], e.HostID)
		}
		if e.ByMAC {
			h.mac = append(h.mac, e.GuestID)
			m.byMAC[e.GuestID] = append(m.byMAC[e.GuestID], e.HostID)
		}
	}
	for id, crowd := range ev.Unknown {
		if m.hosts[id] == nil && !unlinked[id] && crowd != (Crowd{}) {
			m.hosts[id] = &hostEdges{}
		}
	}
	return m
}

func matchOnce(now time.Time, guests []Guest, ev Evidence, links []Link) []Change {
	m := newMatcher(now, guests, ev, links)
	var changes []Change
	record := func(before, after *Link, hostID string) {
		if before != nil && before.GuestID != nil && m.held[*before.GuestID] == hostID {
			delete(m.held, *before.GuestID)
		}
		if after != nil && after.GuestID != nil {
			m.held[*after.GuestID] = hostID
		}
		if !sameLink(before, after) {
			c := Change{HostID: hostID, Before: before, After: after}
			if after != nil && after.GuestID != nil && after.Problem != nil && *after.Problem == ProblemAmbiguous {
				c.ClaimedBy, _ = m.rival(hostID, m.guests[*after.GuestID], !after.Proven())
			}
			changes = append(changes, c)
		}
	}

	existing := slices.Clone(links)
	slices.SortFunc(existing, func(a, b Link) int {
		if (a.GuestID == nil) != (b.GuestID == nil) {
			if a.GuestID != nil {
				return -1
			}
			return 1
		}
		if a.HostID < b.HostID {
			return -1
		}
		return 1
	})
	done := map[string]bool{}
	for i := range existing {
		before := existing[i]
		done[before.HostID] = true
		if before.Unlinked {
			continue
		}
		record(&before, m.next(before), before.HostID)
	}
	rest := make([]string, 0, len(m.hosts))
	for id := range m.hosts {
		if !done[id] {
			rest = append(rest, id)
		}
	}
	slices.Sort(rest)
	for _, id := range rest {
		record(nil, m.fresh(id), id)
	}
	return changes
}

func (m *matcher) next(l Link) *Link {
	manual := l.Method != nil && *l.Method == MethodManual
	if l.GuestID != nil {
		if g, ok := m.guests[*l.GuestID]; ok {
			if !g.Gone {
				return m.recheck(l, g, manual)
			}
			// The guest left, but its old node may have a new key since, and the guest is looked for under that one.
			l.PinnedClusterKey = &g.ClusterKey
		}
	}
	if l.PinnedExternalID == nil {
		return m.fresh(l.HostID)
	}
	if g, ok := m.follow(l); ok {
		moved := l
		// A person compared the guest on one node. Proof is asked for again before every action, so it survives the move,
		// unless the guest arrives without the uid it had, or its old entry was deleted in the meantime.
		if !l.Proven() || l.GuestID == nil || (l.PinnedUID != nil && g.PlatformUID == nil) {
			moved.DropTrust()
		}
		if byUUID, byMAC := m.evidence(l.HostID, g.ID); l.Problem == nil || *l.Problem != ProblemChanged || byUUID || byMAC {
			moved.Problem = nil
		}
		moved.repin(g)
		return &moved
	}
	// A proven link waits for its own guest: any host can claim to have a guest that matches.
	if !manual && !l.Proven() {
		if f := m.fresh(l.HostID); f != nil && f.GuestID != nil {
			return f
		}
		if l.GuestID == nil {
			return m.fresh(l.HostID)
		}
	}
	// A guest that had changed is still another one when it comes back, so that problem outlives its absence.
	if l.Problem == nil || *l.Problem != ProblemChanged {
		l.Problem = ptr(ProblemGone)
	}
	return &l
}

// recheck keeps a link whose guest is still reported, and flags it when guest or host no longer agree.
func (m *matcher) recheck(l Link, g Guest, manual bool) *Link {
	byUUID, byMAC := m.evidence(l.HostID, g.ID)
	evidence := byUUID || byMAC
	differs := l.differs(g)
	flagged := l.Problem != nil && *l.Problem == ProblemChanged
	if !differs {
		// A node can get a new cluster key, for example on an upgrade. The guest is the same, so only the pin follows.
		l.PinnedClusterKey = &g.ClusterKey
	}
	_, claimed := m.rival(l.HostID, g, !l.Proven())
	if crowd, unknown := m.unknown[l.HostID]; unknown && !differs {
		if crowd.ByUUID || (crowd.ByMAC && (!byUUID || !l.Proven())) || (claimed && !evidence && !l.Proven()) {
			return contested(l, manual)
		}
		if !evidence {
			if l.Problem != nil && *l.Problem == ProblemGone {
				l.Problem = nil
			}
			return &l
		}
	}
	changed := func() *Link {
		l.DropTrust()
		l.Problem = ptr(ProblemChanged)
		return &l
	}

	if manual {
		if differs {
			return changed()
		}
		if !evidence && !flagged {
			if other, _, ok := m.unique(l.HostID); ok && other != g.ID {
				l.Problem = ptr(ProblemAmbiguous)
				if !l.Proven() {
					l.DropTrust()
					l.Problem = ptr(ProblemMismatch)
				}
				return &l
			}
		}
		// A pick needs no evidence. But a person confirmed this one because host and guest shared an identifier, and a
		// flagged one stays flagged until they do again or someone picks again.
		confirmed := l.Trust == TrustVerified && l.VerifiedBy != nil && *l.VerifiedBy == VerifiedByPerson
		doubted := l.Problem != nil && *l.Problem == ProblemAmbiguous
		if !evidence && (flagged || confirmed) {
			return changed()
		}
		l.Problem = nil
		if evidence && claimed && (l.Trust == TrustVerified || doubted) {
			l.Problem = ptr(ProblemAmbiguous)
			if !l.Proven() {
				l.DropTrust()
			}
		}
		return &l
	}

	switch {
	case evidence && differs && (l.Trust == TrustVerified || flagged):
		return changed()
	case evidence:
		switch {
		case differs:
			l.Pin(g)
		case l.Trust == TrustLinked:
			l.repin(g)
		}
		l.Method = ptr(MethodMAC)
		if byUUID {
			l.Method = ptr(MethodUUID)
		}
		l.Problem = nil
		if claimed {
			l.Problem = ptr(ProblemAmbiguous)
			if !l.Proven() {
				l.DropTrust()
			}
		}
		return &l
	case l.VerifiedAt == nil && m.matchesOther(l.HostID, g.ID):
		return m.fresh(l.HostID)
	case !differs || flagged || l.Proven():
		return changed()
	}
	if f := m.fresh(l.HostID); f != nil && f.GuestID != nil {
		return f
	}
	if l.Trust == TrustVerified {
		return changed()
	}
	return m.fresh(l.HostID)
}

// contested flags a link whose host other guests match too, unless a person picked the guest.
func contested(l Link, manual bool) *Link {
	problem := ""
	if l.Problem != nil {
		problem = *l.Problem
	}
	switch {
	case problem == ProblemChanged, problem == ProblemMismatch:
	case manual && l.Trust == TrustLinked && problem != ProblemAmbiguous:
		l.Problem = nil
	default:
		l.Problem = ptr(ProblemAmbiguous)
		if !l.Proven() {
			l.DropTrust()
		}
	}
	return &l
}

// follow finds the pinned guest on the node that reports it now.
func (m *matcher) follow(l Link) (Guest, bool) {
	var found []Guest
	for _, g := range m.guests {
		if g.Gone || !equal(l.PinnedClusterKey, &g.ClusterKey) || !equal(l.PinnedExternalID, &g.ExternalID) || !equal(l.PinnedUUID, g.HardwareUUID) {
			continue
		}
		if holder, ok := m.held[g.ID]; ok && holder != l.HostID {
			continue
		}
		switch {
		case l.PinnedUID != nil && g.PlatformUID != nil:
			if *l.PinnedUID != *g.PlatformUID {
				continue
			}
		case l.PinnedUUID == nil:
			if _, byMAC := m.evidence(l.HostID, g.ID); !byMAC {
				continue
			}
		}
		found = append(found, g)
	}
	if len(found) != 1 {
		return Guest{}, false
	}
	return found[0], true
}

func (m *matcher) evidence(hostID, guestID string) (byUUID, byMAC bool) {
	h := m.hosts[hostID]
	if h == nil {
		return false, false
	}
	return slices.Contains(h.uuid, guestID), slices.Contains(h.mac, guestID)
}

// matchesOther reports whether a host other than this one matches the guest.
func (m *matcher) matchesOther(hostID, guestID string) bool {
	return slices.ContainsFunc(slices.Concat(m.byUUID[guestID], m.byMAC[guestID]), func(h string) bool { return h != hostID })
}

// rival returns another guest that matches the host at least as well as g, or with weaker set in any way. A guest that is on its
// way to another node is listed by both for a while; that is the same guest, not a rival, until both go on listing it.
func (m *matcher) rival(hostID string, g Guest, weaker bool) (guestID string, found bool) {
	h := m.hosts[hostID]
	if h == nil {
		return "", false
	}
	other := func(ids []string) (id string, here bool) {
		for _, i := range ids {
			o := m.guests[i]
			switch {
			case i == g.ID:
				here = true
			case id == "" && (o.ClusterKey != g.ClusterKey || o.ExternalID != g.ExternalID || !sameGuest(o, g) || copied(o, g)):
				id = i
			}
		}
		return id, here
	}
	byUUID, uuidHere := other(h.uuid)
	byMAC, macHere := other(h.mac)
	switch {
	case byUUID != "":
		return byUUID, true
	case byMAC != "" && (weaker || !uuidHere || !macHere):
		return byMAC, true
	}
	return "", false
}

func copied(a, b Guest) bool {
	since := a.FirstSeenAt
	if b.FirstSeenAt.After(since) {
		since = b.FirstSeenAt
	}
	since = since.Add(copyAfter)
	return a.NodeReportedAt.After(since) && b.NodeReportedAt.After(since)
}

// OtherMatch reports whether any other of these guests, all of which share an identifier with one host, is there now.
func OtherMatch(now time.Time, guests []Guest, picked string) bool {
	for id, g := range usableGuests(now, guests) {
		if id != picked && !g.Gone {
			return true
		}
	}
	return false
}

// unique returns the guest when no other guest matches the host in any way, everything was compared, and no other host
// matches the guest. Only between hosts does a UUID match beat a MAC match.
func (m *matcher) unique(hostID string) (guestID, method string, ok bool) {
	h := m.hosts[hostID]
	if _, unknown := m.unknown[hostID]; h == nil || unknown {
		return "", "", false
	}
	guests := slices.Concat(h.uuid, h.mac)
	if len(guests) == 0 || slices.ContainsFunc(guests, func(g string) bool { return g != guests[0] }) {
		return "", "", false
	}
	g := guests[0]
	if len(h.uuid) > 0 {
		return g, MethodUUID, len(m.byUUID[g]) == 1
	}
	return g, MethodMAC, len(m.byUUID[g]) == 0 && len(m.byMAC[g]) == 1
}

func (m *matcher) fresh(hostID string) *Link {
	if m.hosts[hostID] == nil {
		return nil
	}
	l := newLink(hostID)
	g, method, ok := m.unique(hostID)
	if holder, held := m.held[g]; !ok || (held && holder != hostID) {
		l.Problem = ptr(ProblemAmbiguous)
		return l
	}
	l.Pin(m.guests[g])
	l.Method = &method
	return l
}

// usableGuests drops a guest from a node that stopped reporting when another node now reports the same guest.
func usableGuests(now time.Time, guests []Guest) map[string]Guest {
	type key struct{ cluster, external string }
	current := map[key][]Guest{}
	isCurrent := func(g Guest) bool { return !g.Gone && now.Sub(g.NodeReportedAt) <= StaleAfter }
	for _, g := range guests {
		if isCurrent(g) {
			k := key{g.ClusterKey, g.ExternalID}
			current[k] = append(current[k], g)
		}
	}
	out := make(map[string]Guest, len(guests))
	for _, g := range guests {
		if !isCurrent(g) && slices.ContainsFunc(current[key{g.ClusterKey, g.ExternalID}], func(c Guest) bool { return sameGuest(g, c) }) {
			g.Gone = true
		}
		out[g.ID] = g
	}
	return out
}

func sameGuest(a, b Guest) bool {
	if a.PlatformUID != nil && b.PlatformUID != nil {
		return *a.PlatformUID == *b.PlatformUID
	}
	if a.HardwareUUID != nil || b.HardwareUUID != nil {
		return equal(a.HardwareUUID, b.HardwareUUID)
	}
	return slices.ContainsFunc(a.MACs, func(mac string) bool { return slices.Contains(b.MACs, mac) })
}

func sameLink(a, b *Link) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.HostID == b.HostID && equal(a.GuestID, b.GuestID) && equal(a.Method, b.Method) && a.Trust == b.Trust &&
		equal(a.VerifiedBy, b.VerifiedBy) && equal(a.VerifiedByUserID, b.VerifiedByUserID) && equal(a.VerifiedAt, b.VerifiedAt) &&
		equal(a.PinnedClusterKey, b.PinnedClusterKey) && equal(a.PinnedExternalID, b.PinnedExternalID) &&
		equal(a.PinnedUUID, b.PinnedUUID) && equal(a.PinnedUID, b.PinnedUID) && a.Unlinked == b.Unlinked && equal(a.Problem, b.Problem)
}

func equal[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func ptr[T any](v T) *T { return &v }
