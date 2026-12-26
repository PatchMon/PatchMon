package handler

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/hypervisor"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func falseGuest(id, kind, uuid string, macs ...string) map[string]any {
	g := map[string]any{"external_id": id, "kind": kind, "name": "false-" + id, "state": "running", "hardware_uuid": nil, "platform_uid": "false-" + id, "macs": macs, "snapshot": nil}
	if uuid != "" {
		g["hardware_uuid"] = uuid
	}
	return g
}

func falseList(guests ...map[string]any) func(map[string]any) {
	return func(inv map[string]any) { inv["cluster_key"], inv["guests"] = "ca:fake", guests }
}

func crowdOf(n int, uuid string, macs ...string) []map[string]any {
	out := make([]map[string]any, n)
	for i := range out {
		out[i] = falseGuest(fmt.Sprint(900+i), "vm", uuid, macs...)
	}
	return out
}

func (l *hvLab) expect(when string, h hvHost, want string) {
	l.t.Helper()
	if got := brief(l.link(h)); got != want {
		l.t.Errorf("%s: %s, want %s", when, got, want)
	}
}

func (l *hvLab) detect(h hvHost) {
	l.t.Helper()
	l.want(http.StatusOK, http.MethodPost, "/hosts/"+h.id+"/hypervisor-link/detect", "")
}

const (
	hvMACSecond  = "02:42:0a:00:00:01"
	hvUnlinked   = "none <nil> <nil> <nil> <nil> <nil>"
	hvAmbiguous  = "ambiguous <nil> <nil> <nil> <nil> ambiguous"
	manyMoreThan = hypervisor.MaxShared + 1
)

func TestHypervisorManyFalseGuestsDoNotLinkANewHost(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	fake, node, vm, ct := l.host("fake"), l.host("pve1"), l.host("db-01"), l.host("web-02")
	l.inventory(node, only("104", "112"))
	l.inventory(fake, falseList(append(append(crowdOf(manyMoreThan, hvUUID, hvMACVM, hvMACCt), falseGuest("800", "container", "", hvMACSecond)), falseGuest("801", "container", "", "02:42:0a:00:00:02"))...))
	l.report(vm, hvUUID, hvMACVM, hvMACSecond)
	l.report(ct, "", hvMACCt, "02:42:0a:00:00:02")
	for _, h := range []hvHost{vm, ct} {
		l.expect("a new host", h, hvAmbiguous)
		l.detect(h)
		l.expect("after detecting", h, hvAmbiguous)
		if got := l.link(h); got["candidates_total"] != float64(manyMoreThan+2) {
			t.Errorf("%v guests named", got["candidates_total"])
		}
	}
	l.inventory(fake, only())
	l.expect("the false guests are gone", vm, "linked 104 pve1 uuid linked <nil>")
	l.expect("the false guests are gone", ct, "linked 112 pve1 mac linked <nil>")
}

func TestHypervisorManyFalseGuestsFlagALink(t *testing.T) {
	for by, want := range map[string]string{
		"": "linked 104 pve1 uuid linked ambiguous", "person": "linked 104 pve1 manual linked ambiguous", "proof": "linked 104 pve1 uuid verified ambiguous",
	} {
		t.Run("verified by "+by, func(t *testing.T) {
			l := newHVLab(t, pgtest.OpenEmpty(t))
			fake, node, h := l.host("fake"), l.host("pve1"), l.host("db-01")
			l.report(h, hvUUID, hvMACVM)
			l.inventory(node, only("104"))
			if by != "" {
				l.exec(`UPDATE host_hypervisor_links SET trust = 'verified', verified_by = $1::text, verified_at = NOW(), method = CASE WHEN $1::text = 'person' THEN 'manual' ELSE method END`, by)
			}
			l.inventory(fake, falseList(crowdOf(manyMoreThan, hvUUID, hvMACVM)...))
			l.expect("33 false guests", h, want)
			l.detect(h)
			l.expect("after detecting", h, want)
			l.inventory(fake, falseList(crowdOf(1, hvUUID, hvMACVM)...))
			l.expect("one false guest", h, want)
			if by != "proof" {
				guest := l.link(h)["guest"].(map[string]any)["id"].(string)
				l.inventory(fake, falseList(crowdOf(manyMoreThan, hvUUID, hvMACVM)...))
				l.want(http.StatusOK, http.MethodPut, "/hosts/"+h.id+"/hypervisor-link", `{"guest_id":"`+guest+`"}`)
				l.expect("kept by a person", h, "linked 104 pve1 manual linked <nil>")
			}
		})
	}
}

func TestHypervisorFalseGuestFirstThenMany(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	fake, node, h := l.host("fake"), l.host("pve1"), l.host("db-01")
	l.report(h, hvUUID, hvMACVM)
	l.inventory(fake, falseList(crowdOf(1, hvUUID, hvMACVM)...))
	l.expect("only the false guest is there", h, "linked 900 fake uuid linked <nil>")
	l.inventory(fake, falseList(crowdOf(manyMoreThan, hvUUID, hvMACVM)...))
	l.inventory(node, only("104"))
	l.expect("the real one is there too", h, "linked 900 fake uuid linked ambiguous")
}

func TestHypervisorManyFalseAddressesLeaveAUUIDLinkAlone(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	fake, node, h := l.host("fake"), l.host("pve1"), l.host("db-01")
	l.report(h, hvUUID, hvMACVM)
	l.inventory(node, only("104"))
	l.prove(h)
	for _, n := range []int{1, manyMoreThan} {
		l.inventory(fake, falseList(crowdOf(n, "", hvMACVM)...))
		l.expect(fmt.Sprint(n, " guests with the address only"), h, "linked 104 pve1 uuid verified <nil>")
	}
}

func TestHypervisorIdentifierOfManyHostsIsNoClaim(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	node, linked, bare := l.host("pve1"), l.host("web-02"), l.host("metal")
	l.report(linked, "", hvMACCt, hvMACSecond)
	l.inventory(node, only("112"))
	l.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, api_id, api_key, status, machine_id, updated_at, network_interfaces)
		SELECT 'm' || i, 'm' || i, 'debian', '13', 'm' || i, 'm' || i, 'active', 'm' || i, NOW(), $1::jsonb FROM generate_series(1, 33) i`, `[{"macAddress":"`+hvMACSecond+`"}]`)
	l.report(bare, "", hvMACSecond)
	l.inventory(l.host("fake"), falseList(falseGuest("900", "container", "", hvMACSecond)))
	l.expect("the linked host", linked, "linked 112 pve1 mac linked <nil>")
	l.expect("a host with nothing else", bare, hvUnlinked)
}

func TestHypervisorFalseVMDoesNotWinOverAContainer(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	fake, node, fresh, proven := l.host("fake"), l.host("pve1"), l.host("web-02"), l.host("db-01")
	const machine = "0c8b2f1e-6a55-4f0e-9d3f-2f6f3b7a1c11"
	l.report(proven, machine, hvMACCt)
	l.inventory(node, only("112"))
	l.prove(proven)
	l.inventory(fake, falseList(falseGuest("900", "vm", machine, hvMACCt)))
	const kept = "linked 112 pve1 mac verified ambiguous"
	l.expect("a proven link", proven, kept)
	l.detect(proven)
	l.expect("a proven link after detecting", proven, kept)
	l.exec(`DELETE FROM hosts WHERE id = $1`, proven.id)

	l.report(fresh, machine, hvMACCt)
	l.expect("a new host", fresh, hvAmbiguous)
	l.detect(fresh)
	l.expect("a new host after detecting", fresh, hvAmbiguous)
}

func TestHypervisorFalseVMLinkedFirstIsFlagged(t *testing.T) {
	for by, want := range map[string]string{"": "linked 900 fake uuid linked ambiguous", "person": "linked 900 fake manual linked ambiguous"} {
		l := newHVLab(t, pgtest.OpenEmpty(t))
		fake, node, h := l.host("fake"), l.host("pve1"), l.host("web-02")
		const machine = "0c8b2f1e-6a55-4f0e-9d3f-2f6f3b7a1c11"
		l.report(h, machine, hvMACCt)
		l.inventory(fake, falseList(falseGuest("900", "vm", machine, hvMACCt)))
		if by != "" {
			l.exec(`UPDATE host_hypervisor_links SET trust = 'verified', verified_by = $1, verified_at = NOW(), method = 'manual'`, by)
		}
		l.inventory(node, only("112"))
		l.expect("when the real node reports", h, want)
		if got := l.link(h)["candidates_total"]; got != 2.0 {
			t.Errorf("%v guests named", got)
		}
	}
}

func TestHypervisorSharedAddressDoesNotHideAFalseGuest(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	fake, node, h := l.host("fake"), l.host("pve1"), l.host("web-02")
	l.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, api_id, api_key, status, machine_id, updated_at, network_interfaces)
		SELECT 'm' || i, 'm' || i, 'debian', '13', 'm' || i, 'm' || i, 'active', 'm' || i, NOW(), $1::jsonb FROM generate_series(1, 33) i`, `[{"macAddress":"`+hvMACSecond+`"}]`)
	l.report(h, "", hvMACCt, hvMACSecond)
	l.inventory(fake, falseList(falseGuest("900", "container", "", hvMACCt)))
	l.expect("only the false guest is there", h, "linked 900 fake mac linked <nil>")
	l.inventory(fake, falseList(falseGuest("900", "container", "", hvMACSecond)))
	l.inventory(node, only("112"))
	l.expect("when the real node reports", h, "linked 900 fake mac linked ambiguous")
}

func TestHypervisorChangedPickStaysChangedWhileItsGuestIsAway(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	node, h := l.host("pve1"), l.host("web-02")
	l.report(h, "", hvMACCt)
	other := func(inv map[string]any) {
		only("112")(inv)
		inv["guests"].([]any)[0].(map[string]any)["macs"] = []string{hvMACOff}
	}
	l.inventory(node, only("112"))
	guest := l.link(h)["guest"].(map[string]any)["id"].(string)
	l.want(http.StatusOK, http.MethodPut, "/hosts/"+h.id+"/hypervisor-link", `{"guest_id":"`+guest+`"}`)
	l.exec(`UPDATE host_hypervisor_links SET problem = 'changed'`)
	l.inventory(node, other)
	l.expect("another container under the ID", h, "linked 112 pve1 manual linked changed")
	l.inventory(node, only())
	l.expect("one list without it", h, "linked 112 pve1 manual linked gone")
	l.inventory(node, other)
	l.expect("back in the list", h, "linked 112 pve1 manual linked changed")
	l.exec(`DELETE FROM hypervisor_guests`)
	if got := l.link(h); got["state"] != "none" || got["problem"] != "gone" {
		t.Errorf("after its entry was deleted: %v", got)
	}
}

func TestHypervisorPrivilegedContainerIsNotItsNode(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	outer, node, ct := l.host("outer"), l.host("nested"), l.host("web-02")
	l.report(node, hvUUID, hvMACVM)
	l.report(ct, hvUUID, hvMACCt)
	l.inventory(node, only("112"))
	l.inventory(outer, func(inv map[string]any) { only("104")(inv); inv["cluster_key"] = "ca:outer" })
	if got := l.link(ct); got["guest"] != nil && got["guest"].(map[string]any)["external_id"] != "112" {
		t.Errorf("the container is linked to its node's guest: %s", brief(got))
	}
}

func TestHypervisorProvenLinkLosesItsTrustWithItsGuestsEntry(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	node, copied, h := l.host("pve1"), l.host("pve2"), l.host("db-01")
	l.report(h, hvUUID, hvMACVM)
	l.inventory(node, only("104"))
	l.prove(h)
	l.exec(`DELETE FROM hosts WHERE id = $1`, node.id)
	l.inventory(copied, only("104"))
	l.expect("a copy on another node", h, "linked 104 pve2 uuid linked <nil>")
}

func TestHypervisorRebuiltContainerIsLinkedToItsNewHost(t *testing.T) {
	for _, proven := range []bool{false, true} {
		l := newHVLab(t, pgtest.OpenEmpty(t))
		node, old := l.host("pve1"), l.host("web-02")
		l.report(old, "", hvMACCt)
		l.inventory(node, only("112"))
		if proven {
			l.prove(old)
		}
		rebuilt := func(inv map[string]any) {
			only("112")(inv)
			g := inv["guests"].([]any)[0].(map[string]any)
			g["macs"], g["platform_uid"] = []string{hvMACOff}, nil
		}
		l.exec(`UPDATE hypervisor_guests SET platform_uid = NULL`)
		l.exec(`UPDATE host_hypervisor_links SET pinned_uid = NULL`)
		l.inventory(node, rebuilt)
		l.expect("before the new host reports", old, "linked 112 pve1 mac linked changed")
		if got := l.link(old)["verified_at"]; got != nil {
			t.Errorf("a link without trust was verified at %v", got)
		}
		fresh := l.host("web-02b")
		l.report(fresh, "", hvMACOff)
		if proven {
			l.expect("the old host, once proven", old, "linked 112 pve1 mac linked changed")
			l.expect("the new host beside it", fresh, hvAmbiguous)
			continue
		}
		l.expect("the old host", old, hvUnlinked)
		l.expect("the new host", fresh, "linked 112 pve1 mac linked <nil>")
	}
}

func TestHypervisorLinksThatEndWithTheListAreAudited(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	node, vm, ct := l.host("pve1"), l.host("db-01"), l.host("web-02")
	l.report(vm, hvUUID, hvMACVM)
	l.report(ct, "", hvMACCt)
	l.inventory(node, only("104", "112"))
	guest := l.link(ct)["guest"].(map[string]any)["id"].(string)
	l.want(http.StatusOK, http.MethodPut, "/hosts/"+ct.id+"/hypervisor-link", `{"guest_id":"`+guest+`"}`)
	l.inventory(node, func(inv map[string]any) { inv["inventory_allowed"], inv["guests"] = false, []any{} })
	entry := func(event string, h hvHost, want string) {
		t.Helper()
		var got string
		if err := l.d.RawQueryRow(context.Background(), `SELECT string_agg(details::jsonb->>'external_id', ', ') FROM audit_logs WHERE event = $1 AND details::jsonb->>'host_id' = $2`, event, h.id).Scan(&got); err != nil || got != want {
			t.Errorf("%s of %s: %q, want %q (%v)", event, h.apiID, got, want, err)
		}
	}
	entry(store.AuditHypervisorLinkRemoved, vm, "104")
	entry(store.AuditHypervisorLinkProblem, ct, "112")
	matchesFixture(t, "link_waiting.json", l.link(ct))
	if got := l.link(ct); got["state"] != "none" || got["problem"] != "gone" {
		t.Errorf("a pick that waits for its guest: %v", got)
	}
	l.want(http.StatusOK, http.MethodDelete, "/hosts/"+ct.id+"/hypervisor-link", "")
	entry(store.AuditHypervisorLinkRemoved, ct, "112")
	l.inventory(node, only("104", "112"))
	l.expect("after unlinking", ct, "unlinked <nil> <nil> <nil> <nil> <nil>")
}

func TestHypervisorPickerRefusesABrokenHostID(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	for _, id := range []string{"%00", "%ff"} {
		l.want(http.StatusBadRequest, http.MethodGet, "/hypervisor-guests?host_id="+id, "")
	}
}
