package policysched_test

import (
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/policysched"
)

func TestARolloutSkipsHostsThatCannotHaveASnapshotAndWaitsForTheRest(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"canary", "unlinked", "offline"} {
		f.host(h, "")
		f.pkg(h, "openssl", "1", "2")
	}
	f.policy("nightly", ringedNightly, "canary", "unlinked", "offline")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"canary"},{"type":"host","id":"unlinked"},{"type":"host","id":"offline"}]`)
	nodeBack := false
	f.fail = func(r policysched.Run) error {
		switch {
		case r.HostID == "unlinked":
			return &policysched.NotReadyError{Code: "not_linked", Reason: "unlinked is not linked to a hypervisor."}
		case r.HostID == "offline" && !nodeBack:
			return &policysched.NotReadyError{Code: "node_offline", Reason: "The agent on pve1 is offline.", Waits: true}
		}
		return nil
	}
	f.sweep(window, "", "")
	if runs := f.take(); len(runs) != 1 || runs[0].HostID != "canary" {
		t.Fatalf("runs %+v", runs)
	}
	id, status, _, _ := f.rollout("nightly")
	if status != policysched.RolloutRunning {
		t.Fatalf("rollout %s", status)
	}
	if st, _ := f.ringHost(id, "unlinked"); st != policysched.RingHostSkipped {
		t.Errorf("a host without a link is %s", st)
	}
	if n := f.events(id, "host_skipped"); n != 1 {
		t.Errorf("%d skip events", n)
	}
	if st, _ := f.ringHost(id, "offline"); st != policysched.RingHostPending {
		t.Errorf("a host whose node is offline is %s", st)
	}
	nodeBack = true
	f.sweep(window.Add(time.Minute), "", "")
	if runs := f.take(); len(runs) != 1 || runs[0].HostID != "offline" {
		t.Fatalf("after the node came back: %+v", runs)
	}
}

func TestAHostThatIsNotReadyIsPickedUpWhenItIs(t *testing.T) {
	f := newFixture(t)
	f.host("a", "")
	f.updates("a", 1, false)
	f.policy("nightly", ringedNightly, "a")
	ready := false
	f.fail = func(policysched.Run) error {
		if !ready {
			return &policysched.NotReadyError{Code: "not_linked", Reason: "a is not linked to a hypervisor."}
		}
		return nil
	}
	if res := f.sweep(window, "", ""); res.Created != 0 || res.Skipped != 1 || res.Failures != 0 {
		t.Fatalf("result %+v", res)
	}
	ready = true
	if res := f.sweep(window.Add(time.Minute), "", ""); res.Created != 1 {
		t.Fatalf("result %+v", res)
	}
}
