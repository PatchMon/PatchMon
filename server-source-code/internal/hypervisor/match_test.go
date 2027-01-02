package hypervisor

import (
	"maps"
	"slices"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)

func vm(id, ext, uuid string) Guest {
	return Guest{ID: id, ExternalID: ext, HardwareUUID: &uuid, MACs: []string{"m-" + id}, ClusterKey: "c1", FirstSeenAt: now, NodeReportedAt: now}
}

func ct(id, ext string) Guest {
	return Guest{ID: id, ExternalID: ext, MACs: []string{"m-" + id}, ClusterKey: "c1", FirstSeenAt: now, NodeReportedAt: now}
}

func with(g Guest, f func(*Guest)) Guest { f(&g); return g }

func linkTo(host string, g Guest, method, trust string) Link {
	l := Link{HostID: host, Trust: trust, Method: &method}
	l.Pin(g)
	if trust == TrustVerified {
		l.VerifiedBy, l.VerifiedAt = ptr(VerifiedByProof), &now
	}
	return l
}

func uuidEdge(h, g string) Edge { return Edge{HostID: h, GuestID: g, ByUUID: true} }
func macEdge(h, g string) Edge  { return Edge{HostID: h, GuestID: g, ByMAC: true} }
func bothEdge(h, g string) Edge { return Edge{HostID: h, GuestID: g, ByUUID: true, ByMAC: true} }

func text(p *string) string {
	if p == nil {
		return "-"
	}
	return *p
}

func describe(l Link) string {
	if l.Unlinked {
		return "unlinked"
	}
	return text(l.GuestID) + " " + text(l.Method) + " " + l.Trust + " " + text(l.Problem)
}

func TestMatch(t *testing.T) {
	a, b := vm("a", "104", "uuid-a"), vm("b", "131", "uuid-b")
	c := ct("c", "112")
	onOther := func(g Guest) Guest {
		return with(g, func(g *Guest) { g.ID += "2" })
	}
	gone := func(g Guest) Guest { return with(g, func(g *Guest) { g.Gone = true }) }
	rekeyed := func(g Guest) Guest { return with(g, func(g *Guest) { g.ClusterKey = "id:new" }) }
	stale := func(g Guest) Guest {
		return with(g, func(g *Guest) { g.NodeReportedAt = now.Add(-2 * time.Hour) })
	}
	listed := func(g Guest, since time.Duration) Guest {
		return with(g, func(g *Guest) { g.FirstSeenAt = now.Add(-since) })
	}
	person := linkTo("h", a, MethodUUID, TrustVerified)
	person.VerifiedBy = ptr(VerifiedByPerson)
	uid := func(g Guest, v string) Guest { return with(g, func(g *Guest) { g.PlatformUID = &v }) }

	for _, tc := range []struct {
		name   string
		guests []Guest
		edges  []Edge
		links  []Link
		want   map[string]string
	}{
		{"uuid", []Guest{a, b}, []Edge{bothEdge("h", "a")}, nil, map[string]string{"h": "a uuid linked -"}},
		{"mac only", []Guest{c}, []Edge{macEdge("h", "c")}, nil, map[string]string{"h": "c mac linked -"}},
		{"uuid and mac point to different guests", []Guest{a, b}, []Edge{uuidEdge("h", "a"), macEdge("h", "b")}, nil, map[string]string{"h": "- - linked ambiguous"}},
		{"another guest has the host's MAC", []Guest{a, b}, []Edge{bothEdge("h", "a"), macEdge("h", "b")}, nil, map[string]string{"h": "- - linked ambiguous"}},
		{"a VM has a container's UUID and MAC", []Guest{c, a}, []Edge{macEdge("h", "c"), bothEdge("h", "a")}, nil, map[string]string{"h": "- - linked ambiguous"}},
		{"a proven link whose guest was deleted returns without trust", []Guest{onOther(a)}, []Edge{bothEdge("h", "a2")}, []Link{noGuest(linkTo("h", a, MethodUUID, TrustVerified))}, map[string]string{"h": "a2 uuid linked -"}},
		{"two hosts claim one uuid", []Guest{a}, []Edge{uuidEdge("h", "a"), uuidEdge("x", "a")}, nil,
			map[string]string{"h": "- - linked ambiguous", "x": "- - linked ambiguous"}},
		{"uuid beats another host's mac", []Guest{a}, []Edge{uuidEdge("h", "a"), macEdge("x", "a")}, nil,
			map[string]string{"h": "a uuid linked -", "x": "- - linked ambiguous"}},
		{"mac on two guests", []Guest{a, c}, []Edge{macEdge("h", "a"), macEdge("h", "c")}, nil, map[string]string{"h": "- - linked ambiguous"}},
		{"a later claim does not move a link", []Guest{a}, []Edge{uuidEdge("h", "a"), uuidEdge("x", "a")}, []Link{linkTo("h", a, MethodUUID, TrustVerified)},
			map[string]string{"h": "a uuid verified -", "x": "- - linked ambiguous"}},
		{"unlinked stays unlinked and frees the claim", []Guest{a}, []Edge{uuidEdge("h", "a"), uuidEdge("x", "a")}, []Link{{HostID: "x", Trust: TrustLinked, Unlinked: true}},
			map[string]string{"h": "a uuid linked -", "x": "unlinked"}},
		{"ambiguity that ends becomes a link", []Guest{a}, []Edge{uuidEdge("h", "a")}, []Link{{HostID: "h", Trust: TrustLinked, Problem: ptr(ProblemAmbiguous)}},
			map[string]string{"h": "a uuid linked -"}},
		{"ambiguity without any match is forgotten", []Guest{a}, nil, []Link{{HostID: "h", Trust: TrustLinked, Problem: ptr(ProblemAmbiguous)}}, map[string]string{}},
		{"cloned agent files: the match jumps, the link stays", []Guest{a, b}, []Edge{bothEdge("h", "b")}, []Link{linkTo("h", a, MethodUUID, TrustVerified)},
			map[string]string{"h": "a uuid linked changed"}},
		{"identifiers come back", []Guest{a, b}, []Edge{bothEdge("h", "a")}, []Link{flagged(linkTo("h", a, MethodUUID, TrustLinked), ProblemChanged)},
			map[string]string{"h": "a uuid linked -"}},
		{"restored over the same ID keeps the link, drops the trust", []Guest{uid(a, "new")}, []Edge{bothEdge("h", "a")}, []Link{linkTo("h", uid(a, "old"), MethodUUID, TrustVerified)},
			map[string]string{"h": "a uuid linked changed"}},
		{"reused ID ends an unverified link", []Guest{vm("a", "104", "uuid-new")}, nil, []Link{linkTo("h", a, MethodUUID, TrustLinked)}, map[string]string{}},
		{"reused ID flags a verified link", []Guest{vm("a", "104", "uuid-new")}, nil, []Link{linkTo("h", a, MethodUUID, TrustVerified)},
			map[string]string{"h": "a uuid linked changed"}},
		{"a reused container ID goes to the host that has it now", []Guest{c}, []Edge{macEdge("x", "c")}, []Link{linkTo("h", c, MethodMAC, TrustLinked)}, map[string]string{"x": "c mac linked -"}},
		{"a reused container ID, flagged before the new host came", []Guest{c}, []Edge{macEdge("x", "c")}, []Link{flagged(linkTo("h", c, MethodMAC, TrustLinked), ProblemChanged)}, map[string]string{"x": "c mac linked -"}},
		{"a reused container ID that no host has", []Guest{c}, nil, []Link{linkTo("h", c, MethodMAC, TrustLinked)}, map[string]string{"h": "c mac linked changed"}},
		{"a proven link does not give way to a new host", []Guest{c}, []Edge{macEdge("x", "c")}, []Link{linkTo("h", c, MethodMAC, TrustVerified)}, map[string]string{"h": "c mac linked changed", "x": "- - linked ambiguous"}},
		{"a pick does not give way to a new host", []Guest{c}, []Edge{macEdge("x", "c")}, []Link{linkTo("h", c, MethodManual, TrustLinked)}, map[string]string{"h": "c manual linked -", "x": "- - linked ambiguous"}},
		{"a flagged pick stays flagged when another guest matches", []Guest{a, c}, []Edge{bothEdge("h", "a")}, []Link{flagged(linkTo("h", c, MethodManual, TrustLinked), ProblemChanged)}, map[string]string{"h": "c manual linked changed"}},
		{"reused container ID without a uid", []Guest{with(c, func(g *Guest) { g.MACs = []string{"other"} })}, nil, []Link{linkTo("h", c, MethodMAC, TrustVerified)},
			map[string]string{"h": "c mac linked changed"}},
		{"migration keeps proven trust", []Guest{gone(a), onOther(a)}, []Edge{bothEdge("h", "a2")}, []Link{linkTo("h", a, MethodUUID, TrustVerified)},
			map[string]string{"h": "a2 uuid verified -"}},
		{"migration drops a person's confirmation", []Guest{gone(a), onOther(a)}, []Edge{bothEdge("h", "a2")}, []Link{person}, map[string]string{"h": "a2 uuid linked -"}},
		{"migrated away from a silent node", []Guest{stale(a), onOther(a)}, []Edge{bothEdge("h", "a"), bothEdge("h", "a2")}, []Link{linkTo("h", a, MethodUUID, TrustVerified)},
			map[string]string{"h": "a2 uuid verified -"}},
		{"another node claims a guest that is still reported", []Guest{a, onOther(a)}, []Edge{bothEdge("h", "a"), bothEdge("h", "a2")}, []Link{linkTo("h", a, MethodUUID, TrustVerified)},
			map[string]string{"h": "a uuid verified -"}},
		{"container migration needs a shared mac", []Guest{gone(c), onOther(c)}, nil, []Link{linkTo("h", c, MethodMAC, TrustVerified)}, map[string]string{"h": "c mac verified gone"}},
		{"other cluster with the same ID", []Guest{gone(a), with(onOther(a), func(g *Guest) { g.ClusterKey = "c2" })}, nil, []Link{linkTo("h", a, MethodUUID, TrustVerified)},
			map[string]string{"h": "a uuid verified gone"}},
		{"restored to a new ID", []Guest{gone(a), vm("b", "150", "uuid-a")}, []Edge{bothEdge("h", "b")}, []Link{linkTo("h", a, MethodUUID, TrustLinked)},
			map[string]string{"h": "b uuid linked -"}},
		{"a proven link waits for its guest beside another match", []Guest{gone(a), vm("b", "150", "uuid-a")}, []Edge{bothEdge("h", "b")}, []Link{linkTo("h", a, MethodUUID, TrustVerified)},
			map[string]string{"h": "a uuid verified gone"}},
		{"a proven link whose guest was deleted waits too", []Guest{vm("b", "150", "uuid-a")}, []Edge{bothEdge("h", "b")}, []Link{noGuest(linkTo("h", a, MethodUUID, TrustVerified))},
			map[string]string{"h": "- uuid verified gone"}},
		{"a proven link after its ID went to another guest", []Guest{vm("a", "104", "uuid-new"), vm("b", "150", "uuid-a")}, []Edge{bothEdge("h", "b")}, []Link{linkTo("h", a, MethodUUID, TrustVerified)},
			map[string]string{"h": "a uuid linked changed"}},
		{"a copy listed beside a proven guest for long", []Guest{listed(a, 5*time.Hour), listed(onOther(a), 31*time.Minute)}, []Edge{bothEdge("h", "a"), bothEdge("h", "a2")}, []Link{linkTo("h", a, MethodUUID, TrustVerified)},
			map[string]string{"h": "a uuid verified ambiguous"}},
		{"the copy was there first", []Guest{listed(a, 31*time.Minute), listed(onOther(a), 5*time.Hour)}, []Edge{bothEdge("h", "a"), bothEdge("h", "a2")}, []Link{linkTo("h", onOther(a), MethodUUID, TrustLinked)},
			map[string]string{"h": "a2 uuid linked ambiguous"}},
		{"both nodes list a guest that is moving", []Guest{listed(a, 5*time.Hour), listed(onOther(a), 29*time.Minute)}, []Edge{bothEdge("h", "a"), bothEdge("h", "a2")}, []Link{linkTo("h", a, MethodUUID, TrustVerified)},
			map[string]string{"h": "a uuid verified -"}},
		{"a copy beside a guest that a person confirmed", []Guest{listed(a, 5*time.Hour), listed(onOther(a), 31*time.Minute)}, []Edge{bothEdge("h", "a"), bothEdge("h", "a2")}, []Link{confirmed(linkTo("h", a, MethodManual, TrustVerified))},
			map[string]string{"h": "a manual linked ambiguous"}},
		{"gone", []Guest{gone(a)}, nil, []Link{linkTo("h", a, MethodUUID, TrustLinked)}, map[string]string{"h": "a uuid linked gone"}},
		{"back again", []Guest{a}, []Edge{bothEdge("h", "a")}, []Link{flagged(linkTo("h", a, MethodUUID, TrustVerified), ProblemGone)}, map[string]string{"h": "a uuid verified -"}},
		{"deleted guest ends an automatic link", nil, nil, []Link{noGuest(linkTo("h", a, MethodUUID, TrustLinked))}, map[string]string{}},
		{"deleted guest keeps a picked link", nil, nil, []Link{noGuest(linkTo("h", a, MethodManual, TrustLinked))}, map[string]string{"h": "- manual linked gone"}},
		{"picked link returns with its guest", []Guest{onOther(a)}, nil, []Link{noGuest(linkTo("h", a, MethodManual, TrustLinked))}, map[string]string{"h": "a2 manual linked -"}},
		{"a pick without evidence stays", []Guest{b}, nil, []Link{linkTo("h", b, MethodManual, TrustLinked)}, map[string]string{"h": "b manual linked -"}},
		{"a flagged pick stays flagged without evidence", []Guest{c}, nil, []Link{flagged(linkTo("h", c, MethodManual, TrustLinked), ProblemChanged)}, map[string]string{"h": "c manual linked changed"}},
		{"a flagged pick clears when host and guest agree again", []Guest{c}, []Edge{macEdge("h", "c")}, []Link{flagged(linkTo("h", c, MethodManual, TrustLinked), ProblemChanged)}, map[string]string{"h": "c manual linked -"}},
		{"a confirmed pick whose MAC no longer matches", []Guest{c}, nil, []Link{confirmed(linkTo("h", c, MethodManual, TrustVerified))}, map[string]string{"h": "c manual linked changed"}},
		{"a proven pick needs no evidence", []Guest{c}, nil, []Link{linkTo("h", c, MethodManual, TrustVerified)}, map[string]string{"h": "c manual verified -"}},
		{"a link that moves away frees its guest in the same run", []Guest{vm("a", "104", "uuid-new"), vm("b", "131", "uuid-b")}, []Edge{uuidEdge("x", "a"), uuidEdge("h", "b")},
			[]Link{linkTo("h", a, MethodUUID, TrustLinked), {HostID: "x", Trust: TrustLinked, Problem: ptr(ProblemAmbiguous)}}, map[string]string{"h": "b uuid linked -", "x": "a uuid linked -"}},
		{"two hosts swap guests in one run", []Guest{vm("a", "104", "uuid-b"), vm("b", "131", "uuid-a")}, []Edge{uuidEdge("h", "b"), uuidEdge("x", "a")},
			[]Link{linkTo("h", a, MethodUUID, TrustLinked), linkTo("x", b, MethodUUID, TrustLinked)}, map[string]string{"h": "b uuid linked -", "x": "a uuid linked -"}},
		{"a false guest claimed the host first", []Guest{a, with(vm("f", "900", "uuid-a"), func(g *Guest) { g.ClusterKey = "c9" })}, []Edge{bothEdge("h", "a"), bothEdge("h", "f")},
			[]Link{linkTo("h", with(vm("f", "900", "uuid-a"), func(g *Guest) { g.ClusterKey = "c9" }), MethodUUID, TrustLinked)}, map[string]string{"h": "f uuid linked ambiguous"}},
		{"a rival by MAC beside an automatic link", []Guest{c, ct("d", "113")}, []Edge{macEdge("h", "c"), macEdge("h", "d")}, []Link{linkTo("h", c, MethodMAC, TrustLinked)}, map[string]string{"h": "c mac linked ambiguous"}},
		{"a rival by UUID beside an automatic link", []Guest{a, vm("f", "900", "uuid-a")}, []Edge{bothEdge("h", "a"), uuidEdge("h", "f")}, []Link{linkTo("h", a, MethodUUID, TrustLinked)}, map[string]string{"h": "a uuid linked ambiguous"}},
		{"a rival by MAC beside a proven link", []Guest{c, ct("d", "113")}, []Edge{macEdge("h", "c"), macEdge("h", "d")}, []Link{linkTo("h", c, MethodMAC, TrustVerified)}, map[string]string{"h": "c mac verified ambiguous"}},
		{"a rival by UUID beside a proven link", []Guest{a, vm("f", "900", "uuid-a")}, []Edge{bothEdge("h", "a"), uuidEdge("h", "f")}, []Link{linkTo("h", a, MethodUUID, TrustVerified)}, map[string]string{"h": "a uuid verified ambiguous"}},
		{"a rival beside a confirmed link", []Guest{a, vm("f", "900", "uuid-a")}, []Edge{bothEdge("h", "a"), uuidEdge("h", "f")}, []Link{person}, map[string]string{"h": "a uuid linked ambiguous"}},
		{"a rival beside a proven pick", []Guest{c, ct("d", "113")}, []Edge{macEdge("h", "c"), macEdge("h", "d")}, []Link{linkTo("h", c, MethodManual, TrustVerified)}, map[string]string{"h": "c manual verified ambiguous"}},
		{"the rival of a proven link goes away", []Guest{a}, []Edge{bothEdge("h", "a")}, []Link{flagged(linkTo("h", a, MethodUUID, TrustVerified), ProblemAmbiguous)}, map[string]string{"h": "a uuid verified -"}},
		{"the rival of an automatic link goes away", []Guest{a}, []Edge{bothEdge("h", "a")}, []Link{flagged(linkTo("h", a, MethodUUID, TrustLinked), ProblemAmbiguous)}, map[string]string{"h": "a uuid linked -"}},
		{"another guest under the ID wins over a rival", []Guest{uid(a, "new"), vm("f", "900", "uuid-a")}, []Edge{bothEdge("h", "a"), uuidEdge("h", "f")}, []Link{linkTo("h", uid(a, "old"), MethodUUID, TrustVerified)}, map[string]string{"h": "a uuid linked changed"}},
		{"a uid that goes missing is unknown", []Guest{a}, []Edge{bothEdge("h", "a")}, []Link{linkTo("h", uid(a, "old"), MethodUUID, TrustVerified)}, map[string]string{"h": "a uuid verified -"}},
		{"a pick whose uid goes missing", []Guest{c}, []Edge{macEdge("h", "c")}, []Link{linkTo("h", uid(c, "old"), MethodManual, TrustVerified)}, map[string]string{"h": "c manual verified -"}},
		{"a uid goes missing as the guest moves", []Guest{gone(uid(a, "old")), onOther(a)}, []Edge{bothEdge("h", "a2")}, []Link{linkTo("h", uid(a, "old"), MethodUUID, TrustVerified)}, map[string]string{"h": "a2 uuid linked -"}},
		{"a container whose uid goes missing as it moves needs a shared mac", []Guest{gone(uid(c, "old")), onOther(c)}, nil, []Link{linkTo("h", uid(c, "old"), MethodMAC, TrustVerified)}, map[string]string{"h": "c mac verified gone"}},
		{"another uid after a move is another guest", []Guest{gone(uid(a, "old")), uid(onOther(a), "new")}, nil, []Link{linkTo("h", uid(a, "old"), MethodUUID, TrustVerified)}, map[string]string{"h": "a uuid verified gone"}},
		{"a weaker match elsewhere flags an automatic link", []Guest{a, c}, []Edge{bothEdge("h", "a"), macEdge("h", "c")}, []Link{linkTo("h", a, MethodUUID, TrustLinked)}, map[string]string{"h": "a uuid linked ambiguous"}},
		{"a weaker match elsewhere ends a person's confirmation", []Guest{a, c}, []Edge{bothEdge("h", "a"), macEdge("h", "c")}, []Link{person}, map[string]string{"h": "a uuid linked ambiguous"}},
		{"a weaker match elsewhere is nothing to a pick", []Guest{a, c}, []Edge{bothEdge("h", "a"), macEdge("h", "c")}, []Link{linkTo("h", a, MethodManual, TrustLinked)}, map[string]string{"h": "a manual linked -"}},
		{"a flagged link gives way when its ID goes to another host's guest", []Guest{vm("a", "104", "uuid-new")}, []Edge{bothEdge("x", "a")}, []Link{flagged(linkTo("h", a, MethodUUID, TrustLinked), ProblemChanged)}, map[string]string{"x": "a uuid linked -"}},
		{"a proven link does not give way when its ID goes to another host's guest", []Guest{vm("a", "104", "uuid-new")}, []Edge{bothEdge("x", "a")}, []Link{linkTo("h", a, MethodUUID, TrustVerified)}, map[string]string{"h": "a uuid linked changed", "x": "- - linked ambiguous"}},
		{"a changed guest that moves is still changed", []Guest{gone(a), onOther(a)}, nil, []Link{flagged(linkTo("h", a, MethodManual, TrustLinked), ProblemChanged)}, map[string]string{"h": "a2 manual linked changed"}},
		{"a changed guest that moves and matches again", []Guest{gone(a), onOther(a)}, []Edge{uuidEdge("h", "a2")}, []Link{flagged(linkTo("h", a, MethodManual, TrustLinked), ProblemChanged)}, map[string]string{"h": "a2 manual linked -"}},
		{"a changed guest that is away is still changed", []Guest{gone(c)}, nil, []Link{flagged(linkTo("h", c, MethodManual, TrustLinked), ProblemChanged)}, map[string]string{"h": "c manual linked changed"}},
		{"a weaker match elsewhere is no rival of a proven link", []Guest{a, c}, []Edge{bothEdge("h", "a"), macEdge("h", "c")}, []Link{linkTo("h", a, MethodUUID, TrustVerified)}, map[string]string{"h": "a uuid verified -"}},
		{"a pick keeps its guest beside a rival", []Guest{c, ct("d", "113")}, []Edge{macEdge("h", "c"), macEdge("h", "d")}, []Link{linkTo("h", c, MethodManual, TrustLinked)}, map[string]string{"h": "c manual linked -"}},
		{"the old node got a new cluster key before the guest left it", []Guest{gone(rekeyed(a)), onOther(rekeyed(a))}, []Edge{bothEdge("h", "a2")}, []Link{linkTo("h", a, MethodUUID, TrustVerified)},
			map[string]string{"h": "a2 uuid verified -"}},
		{"a pick is flagged, not replaced", []Guest{a, b}, []Edge{bothEdge("h", "a")}, []Link{linkTo("h", b, MethodManual, TrustLinked)}, map[string]string{"h": "b manual linked mismatch"}},
		{"a confirmed pick while the host matches another guest", []Guest{a, b}, []Edge{bothEdge("h", "a")}, []Link{confirmed(linkTo("h", b, MethodManual, TrustVerified))}, map[string]string{"h": "b manual linked mismatch"}},
		{"a proven pick while the host matches another guest", []Guest{a, b}, []Edge{bothEdge("h", "a")}, []Link{linkTo("h", b, MethodManual, TrustVerified)}, map[string]string{"h": "b manual verified ambiguous"}},
		{"the other match goes away", []Guest{a, b}, nil, []Link{flagged(linkTo("h", b, MethodManual, TrustLinked), ProblemMismatch)}, map[string]string{"h": "b manual linked -"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := map[string]Link{}
			for _, l := range tc.links {
				state[l.HostID] = l
			}
			apply := func() int {
				links := slices.Collect(maps.Values(state))
				changes := Match(now, tc.guests, Evidence{Edges: tc.edges}, links)
				for _, ch := range changes {
					if ch.After == nil {
						delete(state, ch.HostID)
					} else {
						state[ch.HostID] = *ch.After
					}
				}
				return len(changes)
			}
			apply()
			got := map[string]string{}
			for h, l := range state {
				got[h] = describe(l)
			}
			if !maps.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
			if n := apply(); n != 0 {
				t.Errorf("a second run changed %d links", n)
			}
			held := map[string]bool{}
			for _, l := range state {
				if l.GuestID != nil && held[*l.GuestID] {
					t.Errorf("guest %s is linked twice", *l.GuestID)
				}
				if l.GuestID != nil {
					held[*l.GuestID] = true
				}
				if l.Problem != nil && *l.Problem == ProblemChanged && l.Trust != TrustLinked {
					t.Error("a changed link is still trusted")
				}
			}
		})
	}
}

func TestMatchKeepsThePinnedUIDWhileItIsMissing(t *testing.T) {
	a, uid := vm("a", "104", "uuid-a"), func(g Guest, v string) Guest { g.PlatformUID = &v; return g }
	for _, trust := range []string{TrustLinked, TrustVerified} {
		for name, second := range map[string][]Guest{"same node": {a}, "moved": {with(uid(a, "old"), func(g *Guest) { g.Gone = true }), with(a, func(g *Guest) { g.ID = "a2" })}} {
			l := linkTo("h", uid(a, "old"), MethodUUID, trust)
			edges := []Edge{bothEdge("h", "a"), bothEdge("h", "a2")}
			for _, ch := range Match(now, second, Evidence{Edges: edges}, []Link{l}) {
				l = *ch.After
			}
			if text(l.PinnedUID) != "old" {
				t.Errorf("%s, %s: pinned uid is %s", trust, name, text(l.PinnedUID))
			}
		}
	}
}

func TestMatchWhenNotEverythingWasCompared(t *testing.T) {
	c, a := ct("c", "112"), vm("a", "104", "uuid-a")
	hosts, byMAC, byUUID := Crowd{}, Crowd{ByMAC: true}, Crowd{ByUUID: true}
	for name, tc := range map[string]struct {
		crowd Crowd
		edges []Edge
		guest Guest
		link  Link
		want  string
	}{
		"too many hosts, proven":                 {hosts, nil, c, linkTo("h", c, MethodMAC, TrustVerified), "c mac verified -"},
		"too many hosts, automatic":              {hosts, nil, c, linkTo("h", c, MethodMAC, TrustLinked), "c mac linked -"},
		"too many hosts, confirmed":              {hosts, nil, c, confirmed(linkTo("h", c, MethodManual, TrustVerified)), "c manual verified -"},
		"too many hosts, claimed before":         {hosts, nil, c, flagged(linkTo("h", c, MethodMAC, TrustVerified), ProblemAmbiguous), "c mac verified ambiguous"},
		"too many hosts, back after it was gone": {hosts, nil, c, flagged(linkTo("h", c, MethodMAC, TrustVerified), ProblemGone), "c mac verified -"},
		"too many hosts, another guest":          {hosts, nil, vm("a", "104", "uuid-new"), linkTo("h", a, MethodUUID, TrustVerified), "a uuid linked changed"},

		"too many guests, proven":                 {byMAC, nil, c, linkTo("h", c, MethodMAC, TrustVerified), "c mac verified ambiguous"},
		"too many guests, automatic":              {byMAC, nil, c, linkTo("h", c, MethodMAC, TrustLinked), "c mac linked ambiguous"},
		"too many guests, confirmed":              {byMAC, nil, c, confirmed(linkTo("h", c, MethodManual, TrustVerified)), "c manual linked ambiguous"},
		"too many guests, picked":                 {byMAC, nil, c, linkTo("h", c, MethodManual, TrustLinked), "c manual linked -"},
		"too many guests, picked and doubted":     {byMAC, nil, c, flagged(linkTo("h", c, MethodManual, TrustLinked), ProblemAmbiguous), "c manual linked ambiguous"},
		"too many guests, back after it was gone": {byMAC, nil, c, flagged(linkTo("h", c, MethodMAC, TrustLinked), ProblemGone), "c mac linked ambiguous"},
		"too many guests, changed before":         {byMAC, nil, c, flagged(linkTo("h", c, MethodManual, TrustLinked), ProblemChanged), "c manual linked changed"},
		"too many guests, another guest":          {byUUID, nil, vm("a", "104", "uuid-new"), linkTo("h", a, MethodUUID, TrustVerified), "a uuid linked changed"},
		"too many guests by UUID":                 {byUUID, []Edge{macEdge("h", "a")}, a, linkTo("h", a, MethodUUID, TrustVerified), "a uuid verified ambiguous"},
		"too many hosts, another guest matches":   {hosts, []Edge{macEdge("h", "z")}, c, linkTo("h", c, MethodMAC, TrustLinked), "c mac linked ambiguous"},
		"too many hosts, another beside a proven": {hosts, []Edge{macEdge("h", "z")}, c, linkTo("h", c, MethodMAC, TrustVerified), "c mac verified -"},
		"too many by MAC, automatic by UUID":      {byMAC, []Edge{uuidEdge("h", "a")}, a, linkTo("h", a, MethodUUID, TrustLinked), "a uuid linked ambiguous"},
		"too many guests by MAC, linked by UUID":  {byMAC, []Edge{uuidEdge("h", "a")}, a, linkTo("h", a, MethodUUID, TrustVerified), "a uuid verified -"},
	} {
		got := tc.link
		for _, ch := range Match(now, []Guest{tc.guest, ct("z", "999")}, Evidence{Edges: tc.edges, Unknown: map[string]Crowd{"h": tc.crowd}}, []Link{tc.link}) {
			got = *ch.After
		}
		if describe(got) != tc.want {
			t.Errorf("%s: %s, want %s", name, describe(got), tc.want)
		}
	}
}

func TestMatchMakesNoNewLinkWhenNotEverythingWasCompared(t *testing.T) {
	a := vm("a", "104", "uuid-a")
	for name, tc := range map[string]struct {
		crowd Crowd
		edges []Edge
		want  string
	}{
		"too many hosts, no other match": {Crowd{}, nil, "none"},
		"too many hosts, another match":  {Crowd{}, []Edge{bothEdge("h", "a")}, "- - linked ambiguous"},
		"too many guests":                {Crowd{ByMAC: true}, nil, "- - linked ambiguous"},
		"too many guests, another match": {Crowd{ByMAC: true}, []Edge{uuidEdge("h", "a")}, "- - linked ambiguous"},
	} {
		ev := Evidence{Edges: tc.edges, Unknown: map[string]Crowd{"h": tc.crowd}}
		got := "none"
		for _, ch := range Match(now, []Guest{a}, ev, nil) {
			got = describe(*ch.After)
		}
		if got != tc.want {
			t.Errorf("%s: %s, want %s", name, got, tc.want)
		}
		if l := Replacement(now, []Guest{a}, ev, []Link{flagged(linkTo("h", a, MethodUUID, TrustLinked), ProblemChanged)}, "h"); l != nil {
			t.Errorf("%s: a replacement: %s", name, describe(*l))
		}
	}
	unlinked := []Link{{HostID: "h", Trust: TrustLinked, Unlinked: true}}
	if got := Match(now, []Guest{a}, Evidence{Unknown: map[string]Crowd{"h": {ByMAC: true}}}, unlinked); len(got) != 0 {
		t.Errorf("an unlinked host: %+v", got)
	}
}

func TestMatchNamesTheRival(t *testing.T) {
	a, f := vm("a", "104", "uuid-a"), vm("f", "900", "uuid-a")
	got := Match(now, []Guest{a, f}, Evidence{Edges: []Edge{bothEdge("h", "a"), uuidEdge("h", "f")}}, []Link{linkTo("h", a, MethodUUID, TrustVerified)})
	if len(got) != 1 || got[0].ClaimedBy != "f" {
		t.Errorf("changes = %+v", got)
	}
}

func flagged(l Link, problem string) Link { l.Problem = &problem; return l }
func confirmed(l Link) Link               { l.VerifiedBy = ptr(VerifiedByPerson); return l }
func noGuest(l Link) Link                 { l.GuestID = nil; return l }
