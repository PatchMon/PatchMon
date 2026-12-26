package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/hypervisor"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func (l *hvLab) fill(node hvHost, guests int) {
	l.t.Helper()
	l.exec(`INSERT INTO hypervisor_guests (id, node_host_id, external_id, name, kind, state, first_seen_at, last_seen_at)
		SELECT 'g' || i, $1, i::text, 'g', 'vm', 'running', NOW(), NOW() FROM generate_series(1, $2::int) i`, node.id, guests)
}

// notStored sends a list that must be answered as one that did not fit.
func (l *hvLab) notStored(node hvHost, change func(map[string]any)) {
	l.t.Helper()
	l.now = l.now.Add(hypervisor.MinInventoryGap)
	var inv map[string]any
	if err := json.Unmarshal(hvFixture(l.t, "inventory.json"), &inv); err != nil {
		l.t.Fatal(err)
	}
	change(inv)
	b, _ := json.Marshal(inv)
	if code, out := l.call(http.MethodPost, "/hosts/guests", b, &node); code != http.StatusOK || out["stored"] != false || out["code"] != hypervisor.CodeTooManyGuests {
		l.t.Fatalf("a list that does not fit: %d %v", code, out)
	}
}

func (l *hvLab) nodeGuests(node hvHost) map[string]any {
	l.t.Helper()
	return l.want(http.StatusOK, http.MethodGet, "/hosts/"+node.id+"/guests", "")
}

func TestHypervisorListThatDoesNotFitKeepsTheLastOne(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	full, node, late := l.host("full"), l.host("pve1"), l.host("pve2")
	l.inventory(full, only())
	l.inventory(node, only("104"))
	l.fill(full, hypervisor.MaxContextGuests-2)
	l.inventory(node, only("104", "112"))
	stored := l.nodeGuests(node)
	if stored["total"] != 2.0 || stored["not_stored_at"] != nil {
		t.Fatalf("the last list that fits: %v", stored)
	}
	l.notStored(node, only("104", "112", "131"))
	if got := l.nodeGuests(node); got["total"] != 2.0 || got["reported_at"] != stored["reported_at"] || got["not_stored_at"] == nil {
		t.Errorf("after a list that does not fit: %v", got)
	}
	l.notStored(late, only("104"))
	if got := l.nodeGuests(late); got["total"] != 0.0 || got["not_stored_at"] == nil {
		t.Errorf("a new node whose list does not fit: %v", got)
	}
	l.inventory(node, only("104"))
	if got := l.nodeGuests(node); got["total"] != 1.0 || got["not_stored_at"] != nil {
		t.Errorf("a shorter list: %v", got)
	}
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
	l.notStored(node, list(hypervisor.MaxNodeMACs+1))
	l.inventory(node, list(hypervisor.MaxNodeMACs))
}

func TestHypervisorNodeWhoseListsDoNotFitIsNotSilent(t *testing.T) {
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
		l.notStored(node, only("104", "131"))
		also()
	}
	for range 5 {
		quarter(func() {})
	}
	for range 4 {
		quarter(func() { l.inventory(copied, only("104")) })
	}
	links := store.NewHypervisorsStore(&hostctx.DBResolver{})
	tidy := func(now time.Time) {
		t.Helper()
		if err := links.Tidy(hostctx.WithDB(context.Background(), l.d), now); err != nil {
			t.Fatal(err)
		}
	}
	tidy(l.now)
	l.expect("a copy on another node", h, "linked 104 pve1 uuid verified ambiguous")

	l.now = l.now.Add(hypervisor.KeepSilentNodeFor - 10*time.Minute)
	l.notStored(node, only("104", "131"))
	tidy(l.now.Add(time.Hour))
	if got := l.nodeGuests(node); got["total"] != 1.0 {
		t.Errorf("a week of lists that do not fit: %v", got)
	}
	tidy(l.now.Add(hypervisor.KeepSilentNodeFor + time.Minute))
	if got := l.nodeGuests(node); got["reported_at"] != nil {
		t.Errorf("a week without any list: %v", got)
	}
}
