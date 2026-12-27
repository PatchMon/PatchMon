package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/hypervisor"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func (l *hvLab) fill(node hvHost, guests int) {
	l.t.Helper()
	l.exec(`INSERT INTO hypervisor_guests (id, node_host_id, external_id, name, kind, state, first_seen_at, last_seen_at)
		SELECT 'g' || i, $1, i::text, 'g', 'vm', 'running', NOW(), NOW() FROM generate_series(1, $2::int) i`, node.id, guests)
}

// leavesOut sends a list of which n guests must find no room.
func (l *hvLab) leavesOut(n int, node hvHost, change func(map[string]any)) {
	l.t.Helper()
	l.now = l.now.Add(hypervisor.MinInventoryGap)
	var inv map[string]any
	if err := json.Unmarshal(hvFixture(l.t, "inventory.json"), &inv); err != nil {
		l.t.Fatal(err)
	}
	change(inv)
	b, _ := json.Marshal(inv)
	if code, out := l.call(http.MethodPost, "/hosts/guests", b, &node); code != http.StatusOK || out["left_out"] != float64(n) || out["code"] != hypervisor.CodeTooManyGuests {
		l.t.Fatalf("a list of which %d guests do not fit: %d %v", n, code, out)
	}
}

func (l *hvLab) has(node hvHost, leftOut int, ids ...string) {
	l.t.Helper()
	got := l.want(http.StatusOK, http.MethodGet, "/hosts/"+node.id+"/guests?limit=500", "")
	list := []string{}
	for _, g := range got["guests"].([]any) {
		list = append(list, g.(map[string]any)["external_id"].(string))
	}
	if !slices.Equal(list, ids) || got["left_out"] != float64(leftOut) {
		l.t.Errorf("guests %v, %v left out, want %v and %d", list, got["left_out"], ids, leftOut)
	}
}

// more is a list with the fixture's guests of these IDs and n unknown ones after them.
func more(n int, ids ...string) func(map[string]any) {
	return func(inv map[string]any) {
		only(ids...)(inv)
		guests, _ := inv["guests"].([]any)
		for i := range n {
			guests = append(guests, falseGuest(fmt.Sprint(700+i), "container", ""))
		}
		inv["guests"] = guests
	}
}

func TestHypervisorOnlyWhatFitsIsStored(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	full, node, late := l.host("full"), l.host("pve1"), l.host("pve2")
	l.inventory(full, only())
	l.inventory(node, only("104"))
	l.fill(full, hypervisor.MaxContextGuests-2)
	l.inventory(node, only("104", "112"))
	l.has(node, 0, "104", "112")
	l.leavesOut(3, node, more(3, "104", "112"))
	l.has(node, 3, "104", "112")
	l.leavesOut(1, late, only("104"))
	l.has(late, 1)
	l.leavesOut(2, node, more(3, "112"))
	l.has(node, 2, "112", "700")
	l.inventory(node, only("104"))
	l.has(node, 0, "104")
}

func TestHypervisorNodeHasAShareOfTheAddresses(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	node := l.host("pve1")
	list := func(macs int) func(map[string]any) {
		return func(inv map[string]any) {
			guests := make([]map[string]any, 0, macs/hypervisor.MaxMACs+1)
			for i := 0; i < macs; i += hypervisor.MaxMACs {
				own := []string{}
				for j := i; j < min(i+hypervisor.MaxMACs, macs); j++ {
					own = append(own, fmt.Sprintf("bc:24:11:%02x:%02x:%02x", j>>16, j>>8&255, j&255))
				}
				guests = append(guests, map[string]any{"external_id": fmt.Sprint(100 + i), "kind": "container", "name": "g", "state": "running", "macs": own})
			}
			inv["guests"] = guests
		}
	}
	l.inventory(node, list(hypervisor.MaxNodeMACs))
	l.leavesOut(1, node, list(hypervisor.MaxNodeMACs+1))
	if got := l.want(http.StatusOK, http.MethodGet, "/hosts/"+node.id+"/guests", ""); got["total"] != 313.0 || got["left_out"] != 1.0 {
		t.Errorf("after one address too many: %v of the guests, %v left out", got["total"], got["left_out"])
	}
	l.inventory(node, list(hypervisor.MaxNodeMACs))
}

func TestHypervisorFullNodeIsNotSilent(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	full, node, copied, h := l.host("full"), l.host("pve1"), l.host("pve2"), l.host("db-01")
	l.report(h, hvUUID, hvMACVM)
	l.inventory(full, only())
	l.inventory(node, only("104"))
	l.inventory(copied, only("112"))
	l.prove(h)
	l.fill(full, hypervisor.MaxContextGuests-2)
	quarter := func(also func()) {
		l.now = l.now.Add(15 * time.Minute)
		l.leavesOut(1, node, only("104", "131"))
		also()
	}
	for range 5 {
		quarter(func() {})
	}
	for range 4 {
		quarter(func() { l.inventory(copied, only("104")) })
	}
	if err := l.h.links.Tidy(hostctx.WithDB(context.Background(), l.d), l.now); err != nil {
		t.Fatal(err)
	}
	l.expect("a copy on another node", h, "linked 104 pve1 uuid verified ambiguous")
}

func TestHypervisorGuestLeavesAFullNode(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	full, node, next, h := l.host("full"), l.host("pve1"), l.host("pve2"), l.host("db-01")
	l.report(h, hvUUID, hvMACVM)
	l.inventory(full, only())
	l.inventory(node, only("104", "112"))
	l.inventory(next, only("131"))
	l.prove(h)
	l.fill(full, hypervisor.MaxContextGuests-3)
	l.leavesOut(2, node, more(3, "112"))
	l.expect("before the new node reports", h, "linked 104 pve1 uuid verified gone")
	l.inventory(next, only("104"))
	l.expect("after it moved", h, "linked 104 pve2 uuid verified <nil>")
}
