package pve

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"patchmon-agent/internal/hypervisor"
)

const upidLine = "\"UPID:pve1:00000EC4:00007C8B:6B2EA4FE:qmsnapshot:101:root@pam:\"\n"

func TestWhatHasToBeKnownAfterASnapshot(t *testing.T) {
	const froze = "freeze guest filesystem\nsnapshotting 'drive-scsi0' (x)\nthaw guest filesystem\n"
	const refused = "freeze guest filesystem\nunable to freeze guest fs - the command is not allowed\nthaw guest filesystem\n"
	for output, want := range map[string]thawProof{
		testdata(t, filepath.Join("recorded", "snapshot-create-qemu-101.stdout")): proofThawed,
		testdata(t, filepath.Join("recorded", "snapshot-create-lxc-102.stdout")):  proofThawed,
		"": proofThawed,
		"UPID only, as Proxmox 8.4 prints it\n" + upidLine:                                                    proofThawed,
		"guest-fsfreeze-freeze problems - got timeout\n" + upidLine:                                           proofThawed,
		"QEMU Guest Agent is not running - VM 104 qga command 'guest-ping' failed - got timeout\n" + upidLine: proofNotNeeded,
		"guest-fsfreeze-thaw problems - got timeout\n" + upidLine:                                             proofImpossible,
		"skipping guest filesystem freeze - disabled in VM options\n" + upidLine:                              proofNotNeeded,
		"skipping guest filesystem freeze - agent configured but not running?\n" + upidLine:                   proofNotNeeded,
		"skipping guest filesystem freeze - already frozen\n" + upidLine:                                      proofThawed,
		refused: proofNotFrozen,
		refused + "guest-fsfreeze-thaw problems - the command is not allowed\n":                                                       proofNotFrozen,
		"freeze guest filesystem\nquerying status after freezing guest fs failed - timeout after 60 minutes\nthaw guest filesystem\n": proofThawed,
		froze + "guest-fsfreeze-thaw problems - Agent error: unable to thaw guest filesystem\n" + upidLine:                            proofImpossible,
		froze + "WARN: guest-fsfreeze-thaw problems - x\n":                                                                            proofImpossible,
		froze + "fsthaw '/proc/123/root//' failed - Invalid argument\n" + upidLine:                                                    proofImpossible,
		froze + "something Proxmox never said before\n" + upidLine:                                                                    proofThawed,
	} {
		if got, line := neededProof(output, true); got != want || (got == proofImpossible) != (line != "") {
			t.Errorf("%q: %d %q, want %d", output, got, line, want)
		}
	}
}

func TestASnapshotCountsOnlyWhenItsGuestIsThawed(t *testing.T) {
	const froze = "freeze guest filesystem\nthaw guest filesystem\n"
	const refused = "freeze guest filesystem\nunable to freeze guest fs - disabled\nthaw guest filesystem\n"
	cases := []struct {
		name, output, fs, status string
		good                     bool
	}{
		{"thawed", froze, "thawed", "running", true},
		{"no answer", froze, "", "running", false},
		{"still frozen", froze, "frozen", "running", false},
		{"stopped since", froze, "", "stopped", true},
		{"a thaw problem", froze + "guest-fsfreeze-thaw problems - x\n", "", "running", false},
		{"a thaw problem, although it reads thawed", froze + "guest-fsfreeze-thaw problems - x\n", "thawed", "running", false},
		{"freeze refused, no answer", refused, "", "running", true},
		{"freeze refused, but frozen", refused, "frozen", "running", false},
		{"freeze timed out, no answer", "freeze guest filesystem\nquerying status after freezing guest fs failed - x\nthaw guest filesystem\n", "", "running", false},
		{"nothing frozen, no answer", "skipping guest filesystem freeze - agent configured but not running?\n", "", "running", true},
		{"Proxmox 8.4 says nothing, thawed", upidLine, "thawed", "running", true},
		{"Proxmox 8.4 says nothing, no answer", upidLine, "", "running", false},
		{"Proxmox 8.4 says nothing, frozen", upidLine, "frozen", "running", false},
		{"Proxmox 8.4 says nothing, stopped", upidLine, "", "stopped", true},
		{"Proxmox 8.4, guest agent not running", "QEMU Guest Agent is not running - x\n" + upidLine, "", "running", true},
		{"frozen before, no answer", "skipping guest filesystem freeze - already frozen\n", "", "running", false},
	}
	for _, g := range []hypervisor.Identity{vm, ct} {
		for _, c := range cases {
			s := newSimulated(t, g)
			s.onTask = func(string) (string, error) {
				s.snaps = append(s.snaps, ours())
				s.fs, s.status = c.fs, c.status
				if c.status == "stopped" {
					s.qmp = "stopped"
				}
				s.freezeGroups(t)
				return c.output, nil
			}
			ref, err := s.CreateSnapshot(ctx(t), g, newSnapshot)
			if c.good {
				if err != nil || ref.Ref != snapName {
					t.Errorf("%s, %s: %+v %v", g.Kind, c.name, ref, err)
				}
			} else {
				wantCode(t, g.Kind+", "+c.name, err, "guest_frozen")
			}
			st, err := s.SnapshotStatus(ctx(t), g, newSnapshot)
			thawed := "unknown"
			if st.Thawed != nil {
				thawed = map[bool]string{true: "thawed", false: "frozen"}[*st.Thawed]
			}
			want := c.fs
			if c.status == "stopped" {
				want = "thawed"
			} else if want == "" {
				want = "unknown"
			}
			if wantProblem := map[string]string{"frozen": "guest_frozen"}[want]; err != nil || st.State != "ready" || problem(st) != wantProblem || thawed != want {
				t.Errorf("%s, %s: status %+v %q %s %v", g.Kind, c.name, st, problem(st), thawed, err)
			}
		}
	}
}

func TestAGuestThatIsNeverFrozenNeedsNoProof(t *testing.T) {
	s := newSimulated(t, vm)
	s.conf["agent"], s.fs = "0", ""
	s.onTask = func(string) (string, error) { s.snaps = append(s.snaps, ours()); return upidLine, nil }
	if _, err := s.CreateSnapshot(ctx(t), vm, newSnapshot); err != nil {
		t.Error(err)
	}
	for before, after := range map[string]string{"1": "0", "0": "1"} {
		s := newSimulated(t, vm)
		s.conf["agent"], s.fs = before, ""
		s.onTask = func(string) (string, error) {
			s.snaps, s.conf["agent"] = append(s.snaps, ours()), after
			return upidLine, nil
		}
		_, err := s.CreateSnapshot(ctx(t), vm, newSnapshot)
		wantCode(t, "agent option "+before+", then "+after, err, "guest_frozen")
	}
	if proof, _ := neededProof("freeze guest filesystem\n", false); proof != proofThawed {
		t.Errorf("the option was switched off after the freeze: %d", proof)
	}
}

func TestAFailedSnapshotStillNeedsAThawedGuest(t *testing.T) {
	const froze = "freeze guest filesystem\nthaw guest filesystem\n"
	const cleanup = "snapshot create failed: starting cleanup\nno space left\n"
	for _, g := range []hypervisor.Identity{vm, ct} {
		for name, c := range map[string]struct{ output, fs, code string }{
			"thawed":                  {froze, "thawed", "snapshot_failed"},
			"no answer":               {froze, "", "guest_frozen"},
			"still frozen":            {froze, "frozen", "guest_frozen"},
			"a thaw problem":          {froze + "guest-fsfreeze-thaw problems - x\n", "", "guest_frozen"},
			"nothing said, no answer": {"", "", "guest_frozen"},
			"nothing said, thawed":    {"", "thawed", "snapshot_failed"},
			"freeze refused":          {"freeze guest filesystem\nunable to freeze guest fs - disabled\nthaw guest filesystem\n", "", "snapshot_failed"},
		} {
			s := newSimulated(t, g)
			s.onTask = func(string) (string, error) {
				s.fs = c.fs
				s.freezeGroups(t)
				return c.output + cleanup, errors.New("exit status 255")
			}
			_, err := s.CreateSnapshot(ctx(t), g, newSnapshot)
			wantCode(t, g.Kind+", "+name, err, c.code)
		}
	}
}

func (s *simulated) freezeGroups(t *testing.T) {
	for _, group := range []string{"112", "112/ns"} {
		s.cgroup(t, group, map[string]string{"thawed": "0", "frozen": "1", "": "?"}[s.fs])
	}
}

func TestNoTaskStartsAfterTheTimeLimit(t *testing.T) {
	for _, g := range []hypervisor.Identity{vm, ct} {
		s := newSimulated(t, g)
		c, cancel := context.WithCancel(ctx(t))
		started := make(chan struct{})
		s.onTask = func(string) (string, error) { close(started); return "", nil }
		run, reads := s.run, 0
		s.run = func(ctx context.Context, limit int, argv ...string) ([]byte, error) {
			out, err := run(ctx, limit, argv...)
			if strings.HasSuffix(argv[2], "/config") {
				if reads++; reads == 2 {
					cancel()
				}
			}
			return out, err
		}
		_, err := s.CreateSnapshot(c, g, newSnapshot)
		wantCode(t, g.Kind, err, "snapshot_timeout")
		select {
		case <-started:
			t.Errorf("%s: a task was started", g.Kind)
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func TestNoTaskStartsAfterTheNodeWasSuspended(t *testing.T) {
	for asleep, starts := range map[time.Duration]bool{0: true, 10 * time.Minute: true, 10*time.Minute + time.Second: false, 26 * time.Hour: false} {
		s := newSimulated(t, vm)
		clock := testNow
		s.now = func() time.Time { return clock }
		run := s.run
		s.run = func(ctx context.Context, limit int, argv ...string) ([]byte, error) {
			if strings.HasSuffix(argv[2], "/feature") {
				clock = clock.Add(asleep)
			}
			return run(ctx, limit, argv...)
		}
		_, err := s.CreateSnapshot(context.WithoutCancel(t.Context()), vm, newSnapshot)
		if starts {
			if err != nil || len(s.tasks) != 1 {
				t.Errorf("%s: %v, %d tasks", asleep, err, len(s.tasks))
			}
			continue
		}
		wantCode(t, asleep.String(), err, "snapshot_timeout")
		if len(s.tasks) != 0 {
			t.Errorf("%s: started %q", asleep, s.tasks)
		}
	}
}

func TestSnapshotsNeedATestedProxmox(t *testing.T) {
	for version, tooOld := range map[string]bool{"9.1": false, "9.1.0~3": false, "9.3.1": false, "9.10.2": false, "10.0": false, "9.0.18": true, "8.4.21": true, "8.10.1": true, "": true, "x": true, "9": true} {
		if got := olderRelease(version, "9.1"); got != tooOld {
			t.Errorf("%q: %t", version, got)
		}
	}
	for _, g := range []hypervisor.Identity{vm, ct} {
		s := newSimulated(t, g)
		s.replies["/version"] = `{"release":"8.4","version":"8.4.21"}`
		r, err := s.Check(ctx(t), g)
		if err != nil || r.Ready || r.Code == nil || *r.Code != "hypervisor_too_old" {
			t.Errorf("%s: %+v %v", g.Kind, r, err)
		}
		_, err = s.CreateSnapshot(ctx(t), g, newSnapshot)
		wantCode(t, g.Kind, err, "hypervisor_too_old")
		if len(s.tasks) != 0 {
			t.Errorf("%s: touched the guest: %q", g.Kind, s.tasks)
		}
		s.snaps = []map[string]any{ours()}
		if st, err := s.SnapshotStatus(ctx(t), g, newSnapshot); err != nil || st.State != "ready" {
			t.Errorf("%s status: %+v %v", g.Kind, st, err)
		}
		if err := s.DeleteSnapshot(ctx(t), g, oldSnapshot); err != nil || len(s.snaps) != 0 {
			t.Errorf("%s delete: %v", g.Kind, err)
		}
	}
}

func TestTheGuestListSaysThatProxmoxIsTooOld(t *testing.T) {
	for version, want := range map[string]bool{"8.4.21": true, "9.1.1": false} {
		s := newSimulated(t, vm)
		s.replies["/version"], s.replies["/cluster/resources"] = `{"version":"`+version+`"}`, testdata(t, "resources.json")
		guests, err := s.List(ctx(t), true)
		if err != nil || len(guests) == 0 {
			t.Fatal(guests, err)
		}
		for _, g := range guests {
			if tooOld := g.Snapshot.Reason != nil && *g.Snapshot.Reason == "hypervisor_too_old"; tooOld != want || want && g.Snapshot.Supported {
				t.Errorf("%s, guest %s: %+v", version, g.ExternalID, g.Snapshot)
			}
		}
	}
}

func TestCheckSaysWhetherProxmoxCanFreezeTheGuest(t *testing.T) {
	for agent, want := range map[string]bool{"1": true, "enabled=1": true, "enabled=0": false, "0": false, "off,type=virtio": false, "No": false, "on": true, "fstrim_cloned_disks=1,enabled=1": true,
		"fstrim_cloned_disks=1": false, "": false, "enabled=what": true, "1,freeze-fs=0": true} {
		s := newSimulated(t, vm)
		s.conf["agent"], s.fs = agent, ""
		if agent == "" {
			delete(s.conf, "agent")
		}
		if r, err := s.Check(ctx(t), vm); err != nil || r.CanFreeze != want {
			t.Errorf("agent %q: %+v %v", agent, r, err)
		}
		s.conf["lock"] = "backup"
		if r, err := s.Check(ctx(t), vm); err != nil || r.Ready || r.CanFreeze != want {
			t.Errorf("agent %q, locked: %+v %v", agent, r, err)
		}
	}
	s := newSimulated(t, ct)
	if r, err := s.Check(ctx(t), ct); err != nil || !r.CanFreeze {
		t.Errorf("container: %+v %v", r, err)
	}
}

func TestStatusSaysWhetherProxmoxCanFreezeTheGuest(t *testing.T) {
	says := func(what string, s *simulated, g hypervisor.Identity, state string, want bool) {
		t.Helper()
		if st, err := s.SnapshotStatus(ctx(t), g, newSnapshot); err != nil || st.State != state || st.CanFreeze == nil || *st.CanFreeze != want {
			t.Errorf("%s: %+v %v", what, st, err)
		}
	}
	silent := func(what string, s *simulated, state string) {
		t.Helper()
		st, err := s.SnapshotStatus(ctx(t), vm, newSnapshot)
		b, _ := json.Marshal(st)
		if err != nil || st.State != state || strings.Contains(string(b), "can_freeze") {
			t.Errorf("%s: %s %v", what, b, err)
		}
	}
	for agent, want := range map[string]bool{"1": true, "0": false} {
		s := newSimulated(t, vm)
		s.conf["agent"] = agent
		says("absent, agent "+agent, s, vm, "absent", want)
		s.active = "active"
		silent("our task creates, agent "+agent, s, "creating")
		deleting := ours()
		deleting["snapstate"] = "delete"
		s.snaps = []map[string]any{deleting}
		silent("our task deletes, agent "+agent, s, "deleting")
		s.active, s.snaps = "inactive", []map[string]any{ours()}
		says("ready, agent "+agent, s, vm, "ready", want)
		s.snaps, s.conf["meta"] = nil, "uid=aaaaaaaaaaaaaaaaaaaa"
		silent("changed guest, agent "+agent, s, "absent")
	}
	says("container", newSimulated(t, ct), ct, "absent", true)
	s := newSimulated(t, vm)
	s.conf["agent"], s.qmp = "0", "save-vm"
	run, reads := s.run, 0
	s.run = func(ctx context.Context, limit int, argv ...string) ([]byte, error) {
		if strings.HasSuffix(argv[2], "/config") {
			if reads++; reads == 2 {
				s.mu.Lock()
				s.conf["agent"] = "1"
				s.mu.Unlock()
			}
		}
		return run(ctx, limit, argv...)
	}
	says("switched on between the two looks", s, vm, "absent", true)
}

func TestAStartedFreezeIsReportedWhenProxmoxCannotBeReadAfterwards(t *testing.T) {
	for output, code := range map[string]string{"freeze guest filesystem\nthaw guest filesystem\n": "guest_frozen", "": "guest_frozen", "skipping guest filesystem freeze - disabled in VM options\n": "snapshot_timeout"} {
		s := newSimulated(t, vm)
		run, blind := s.run, false
		s.onTask = func(string) (string, error) { blind = true; return output, nil }
		s.run = func(ctx context.Context, limit int, argv ...string) ([]byte, error) {
			s.mu.Lock()
			fail := blind && argv[0] != systemctlPath
			s.mu.Unlock()
			if fail {
				return nil, errors.New("no answer from Proxmox")
			}
			return run(ctx, limit, argv...)
		}
		_, err := s.CreateSnapshot(ctx(t), vm, newSnapshot)
		wantCode(t, output, err, code)
	}
}

func TestAThawIsWaitedFor(t *testing.T) {
	s := newSimulated(t, vm)
	run, asked := s.run, 0
	s.run = func(ctx context.Context, limit int, argv ...string) ([]byte, error) {
		if strings.HasSuffix(argv[2], "fsfreeze-status") {
			switch asked++; asked {
			case 1:
				return nil, errors.New("got timeout")
			case 2:
				return []byte(`{"result":"frozen"}`), nil
			}
		}
		return run(ctx, limit, argv...)
	}
	if _, err := s.CreateSnapshot(ctx(t), vm, newSnapshot); err != nil || asked != 3 {
		t.Errorf("asked %d times: %v", asked, err)
	}
}

func TestAGuestIsNotAskedWhileATaskHoldsIt(t *testing.T) {
	for name, c := range map[string]struct {
		change func(s *simulated)
		asked  bool
	}{
		"our own task":            {func(s *simulated) { s.active = "active" }, false},
		"a task of unknown guest": {func(s *simulated) { s.active, s.taskOf = "active", "x" }, false},
		"a backup":                {func(s *simulated) { s.conf["lock"] = "backup" }, false},
		"another guest's task":    {func(s *simulated) { s.active, s.taskOf = "active", "999" }, true},
		"nothing":                 {func(*simulated) {}, true},
	} {
		s := newSimulated(t, vm)
		s.snaps, s.fs = []map[string]any{ours()}, "frozen"
		c.change(s)
		st, err := s.SnapshotStatus(ctx(t), vm, newSnapshot)
		if asked := strings.Contains(strings.Join(s.calls, "\n"), "fsfreeze"); err != nil || asked != c.asked || (st.Thawed != nil) != c.asked || (problem(st) == "guest_frozen") != c.asked {
			t.Errorf("%s: asked %t, %+v %v", name, asked, st, err)
		}
	}
}

func TestAContainerWhoseFreezeCannotBeReadIsNotSnapshotted(t *testing.T) {
	for name, c := range map[string]struct {
		status string
		ready  bool
	}{"running": {"running", false}, "stopped": {"stopped", true}} {
		s := newSimulated(t, ct)
		s.status = c.status
		if err := os.RemoveAll(filepath.Join(s.cgroups, "lxc")); err != nil {
			t.Fatal(err)
		}
		r, err := s.Check(ctx(t), ct)
		if err != nil || r.Ready != c.ready || !c.ready && (r.Code == nil || *r.Code != "snapshots_not_supported") {
			t.Errorf("%s: %+v %v", name, r, err)
		}
		if _, err = s.CreateSnapshot(ctx(t), ct, newSnapshot); c.ready {
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		wantCode(t, name, err, "snapshots_not_supported")
		if len(s.tasks) != 0 {
			t.Errorf("%s: touched the container: %q", name, s.tasks)
		}
	}
}

func TestAChangedGuestWithoutTheSnapshotStillSaysWhatIsWrong(t *testing.T) {
	for _, g := range []hypervisor.Identity{vm, ct} {
		for name, c := range map[string]struct {
			lock, fs, qmp, code, problem string
			thawed                       bool
		}{
			"nothing":          {fs: "thawed", qmp: "running", thawed: true},
			"frozen":           {fs: "frozen", qmp: "running", problem: "guest_frozen"},
			"paused":           {fs: "", qmp: "save-vm", problem: map[string]string{"vm": "guest_paused"}[g.Kind]},
			"locked":           {lock: "snapshot", fs: "thawed", qmp: "running", code: "identity_changed"},
			"held by a backup": {lock: "backup", fs: "thawed", qmp: "running", code: "identity_changed"},
		} {
			s := newSimulated(t, g)
			s.conf["smbios1"], s.conf["net0"] = "uuid=6c1d1a6f-1e1c-4a1f-8b66-4a2a5d2a8a21", "hwaddr=BC:24:11:00:00:01"
			if s.fs, s.qmp = c.fs, c.qmp; c.lock != "" {
				s.conf["lock"] = c.lock
			}
			s.freezeGroups(t)
			st, err := s.SnapshotStatus(ctx(t), g, newSnapshot)
			errDelete := s.DeleteSnapshot(ctx(t), g, oldSnapshot)
			if c.code != "" {
				wantCode(t, g.Kind+" status, "+name, err, c.code)
				wantCode(t, g.Kind+" delete, "+name, errDelete, c.code)
				continue
			}
			if err != nil || errDelete != nil || st.State != "absent" || problem(st) != c.problem || (st.Thawed != nil && *st.Thawed) != c.thawed {
				t.Errorf("%s, %s: %+v %q %v, delete %v", g.Kind, name, st, problem(st), err, errDelete)
			}
		}
	}
}

func TestASnapshotGoneFromAGuestThatChanged(t *testing.T) {
	for _, g := range []hypervisor.Identity{vm, ct} {
		for name, c := range map[string]struct {
			snaps  []map[string]any
			active string
			gone   bool
		}{
			"gone":              {nil, "inactive", true},
			"still there":       {[]map[string]any{ours()}, "inactive", false},
			"gone, task active": {nil, "active", false},
		} {
			s := newSimulated(t, g)
			s.snaps, s.active = c.snaps, c.active
			s.conf["meta"], s.conf["net0"] = "uid=aaaaaaaaaaaaaaaaaaaa", "hwaddr=BC:24:11:00:00:01"
			st, err := s.SnapshotStatus(ctx(t), g, newSnapshot)
			errDelete := s.DeleteSnapshot(ctx(t), g, oldSnapshot)
			if c.gone {
				if err != nil || st.State != "absent" || errDelete != nil {
					t.Errorf("%s, %s: %+v %v, delete %v", g.Kind, name, st, err, errDelete)
				}
			} else {
				wantCode(t, g.Kind+" status, "+name, err, "identity_changed")
				wantCode(t, g.Kind+" delete, "+name, errDelete, map[string]string{"active": "provider_busy", "inactive": "identity_changed"}[c.active])
			}
			if len(s.tasks) != 0 {
				t.Errorf("%s, %s: touched the guest: %q", g.Kind, name, s.tasks)
			}
		}
		s := newSimulated(t, g)
		s.conf["meta"], s.conf["net0"] = "uid=aaaaaaaaaaaaaaaaaaaa", "hwaddr=BC:24:11:00:00:01"
		run := s.run
		s.run = func(ctx context.Context, limit int, argv ...string) ([]byte, error) {
			if strings.HasSuffix(argv[2], "/snapshot") {
				return []byte("[]"), nil
			}
			return run(ctx, limit, argv...)
		}
		_, err := s.SnapshotStatus(ctx(t), g, newSnapshot)
		wantCode(t, g.Kind+", no usable list", err, "identity_changed")
	}
}

func TestFreezeState(t *testing.T) {
	for agent, asked := range map[string]bool{"1": true, "enabled=1": true, "1,fstrim_cloned_disks=1": true, "0": false, "enabled=0,type=virtio": false, "": false} {
		s := newSimulated(t, vm)
		s.fs = "frozen"
		g := &guest{kind: hypervisor.KindVM, id: "104", path: "/nodes/pve1/qemu/104", conf: guestConfig{"agent": agent}}
		if got := s.agentFreezeState(ctx(t), g); (got == stateFrozen) != asked || (len(s.calls) == 1) != asked {
			t.Errorf("agent %q: %q after %q", agent, got, s.calls)
		}
	}
	g := &guest{kind: hypervisor.KindVM, id: "104", path: "/nodes/pve1/qemu/104", conf: guestConfig{"agent": "1"}}
	for answer, want := range map[string]freezeState{`{"result":"thawed"}`: stateThawed, `{"result":"frozen"}`: stateFrozen,
		`{"result":{"error":{"desc":"disabled"}}}`: freezeUnknown, `{"result":"<b>frozen</b>"}`: freezeUnknown, `{}`: freezeUnknown, `x`: freezeUnknown} {
		d := &Driver{run: func(context.Context, int, ...string) ([]byte, error) { return []byte(answer), nil }}
		if got := d.agentFreezeState(ctx(t), g); got != want {
			t.Errorf("%s: %q", answer, got)
		}
	}
	s, box := newSimulated(t, ct), &guest{kind: hypervisor.KindContainer, id: "112"}
	if got := s.containerFreezeState(box.id); got != stateThawed {
		t.Errorf("a running container: %q", got)
	}
	s.cgroup(t, "112/ns", "1")
	if got := s.containerFreezeState(box.id); got != stateFrozen {
		t.Errorf("only the inner control group is frozen: %q", got)
	}
	if err := os.RemoveAll(filepath.Join(s.cgroups, "lxc")); err != nil {
		t.Fatal(err)
	}
	if got := s.containerFreezeState(box.id); got != freezeUnknown {
		t.Errorf("a container that does not run: %q", got)
	}
}

func TestATaskThatHangsIsAProblemOfItsOwnGuestOnly(t *testing.T) {
	unfinished := func() map[string]any {
		e := ours()
		e["snapstate"] = "prepare"
		return e
	}
	for _, g := range []hypervisor.Identity{vm, ct} {
		for name, c := range map[string]struct {
			taskOf         string
			ran            time.Duration
			listed, lock   bool
			qmp            string
			fs             string
			state, problem string
		}{
			"26 hours":                          {g.ExternalID, 26 * time.Hour, true, true, "save-vm", "", "creating", "task_hanging"},
			"26 hours, nothing listed":          {g.ExternalID, 26 * time.Hour, false, false, "running", "thawed", "creating", "task_hanging"},
			"just past the limit":               {g.ExternalID, 10*time.Minute + time.Second, true, true, "running", "frozen", "creating", "task_hanging"},
			"within the limit":                  {g.ExternalID, 10 * time.Minute, true, true, "save-vm", "frozen", "creating", ""},
			"the clock was put back":            {g.ExternalID, -time.Hour, true, true, "running", "thawed", "creating", ""},
			"another guest's, nothing here":     {"999", 26 * time.Hour, false, false, "running", "thawed", "absent", ""},
			"another guest's, ours interrupted": {"999", time.Minute, true, true, "running", "thawed", "failed", "guest_locked"},
			"another guest's, frozen here":      {"999", time.Minute, false, false, "running", "frozen", "absent", "guest_frozen"},
		} {
			s := newSimulated(t, g)
			s.active, s.taskOf, s.started, s.qmp, s.fs = "active", c.taskOf, testNow.Add(-c.ran), c.qmp, c.fs
			if c.fs == "frozen" {
				s.cgroup(t, "112/ns", "1")
			}
			if c.listed {
				s.snaps = []map[string]any{unfinished()}
			}
			if c.lock {
				s.conf["lock"] = "snapshot"
			}
			st, err := s.SnapshotStatus(ctx(t), g, newSnapshot)
			if err != nil || st.State != c.state || problem(st) != c.problem {
				t.Errorf("%s, %s: %s %q %v", g.Kind, name, st.State, problem(st), err)
			}
			if since := testNow.Add(-c.ran).Format(time.RFC3339); (st.Since != nil) != (c.problem == "task_hanging") || st.Since != nil && *st.Since != since {
				t.Errorf("%s, %s: since %v", g.Kind, name, st.Since)
			}
			if len(s.tasks) != 0 {
				t.Errorf("%s, %s: touched the task: %q", g.Kind, name, s.tasks)
			}
		}
	}
	s := newSimulated(t, vm)
	s.active, s.taskOf, s.qmp = "active", "999", "save-vm"
	if st, err := s.SnapshotStatus(ctx(t), vm, newSnapshot); err != nil || st.State != "absent" || problem(st) != "guest_paused" {
		t.Errorf("left paused while another guest's task runs: %+v %v", st, err)
	}
	run := s.run
	s.run = func(ctx context.Context, limit int, argv ...string) ([]byte, error) {
		if argv[0] == systemctlPath {
			return []byte("ActiveState=active\nDescription=/usr/bin/pvesh create\n"), nil
		}
		return run(ctx, limit, argv...)
	}
	if st, err := s.SnapshotStatus(ctx(t), vm, newSnapshot); err != nil || st.State != "creating" || st.Problem != nil {
		t.Errorf("a scope that does not say whose it is counts for every guest: %+v %v", st, err)
	}
}

func TestAGuestReplacedOnTheWayIsNotSnapshotted(t *testing.T) {
	other := map[string]func(s *simulated){
		"vm":        func(s *simulated) { s.conf["smbios1"] = "uuid=6c1d1a6f-1e1c-4a1f-8b66-4a2a5d2a8a21" },
		"container": func(s *simulated) { s.conf["net0"] = "hwaddr=BC:24:11:00:00:01" },
	}
	for _, g := range []hypervisor.Identity{vm, ct} {
		s := newSimulated(t, g)
		run := s.run
		s.run = func(ctx context.Context, limit int, argv ...string) ([]byte, error) {
			out, err := run(ctx, limit, argv...)
			if strings.HasSuffix(argv[2], "/feature") {
				s.mu.Lock()
				other[g.Kind](s)
				s.mu.Unlock()
			}
			return out, err
		}
		_, err := s.CreateSnapshot(ctx(t), g, newSnapshot)
		wantCode(t, g.Kind+" replaced during the checks", err, "identity_changed")
		if len(s.tasks) != 0 {
			t.Errorf("%s: snapshotted the other guest: %q", g.Kind, s.tasks)
		}

		s = newSimulated(t, g)
		s.onTask = func(string) (string, error) { other[g.Kind](s); s.snaps = append(s.snaps, ours()); return "", nil }
		ref, err := s.CreateSnapshot(ctx(t), g, newSnapshot)
		wantCode(t, g.Kind+" replaced during the task", err, "snapshot_failed")
		if ref.Ref != "" {
			t.Errorf("%s: reported %+v", g.Kind, ref)
		}
	}
}

func TestTheProofOnAnOlderProxmox(t *testing.T) {
	s := newSimulated(t, vm)
	run := s.run
	refusal := errors.New("/usr/bin/pvesh: exit status 255: 400 Parameter verification failed. count: property is not defined in schema and the schema does not allow additional properties")
	s.run = func(ctx context.Context, limit int, argv ...string) ([]byte, error) {
		out, err := run(ctx, limit, argv...)
		if strings.Contains(strings.Join(argv, " "), "--count") {
			return nil, refusal
		}
		return out, err
	}
	if got, err := s.ReadProof(ctx(t), vm); err != nil || got != proof {
		t.Errorf("%q %v", got, err)
	}
	if last := s.calls[len(s.calls)-1]; !strings.HasSuffix(last, "/agent/file-read --file /etc/patchmon/guest-proof --output-format json") {
		t.Errorf("asked again with %q", last)
	}
	s.calls, refusal = nil, errors.New("QEMU guest agent is not running")
	_, err := s.ReadProof(ctx(t), vm)
	wantCode(t, "another error", err, "proof_failed")
	if n := strings.Count(strings.Join(s.calls, "\n"), "file-read"); n != 1 {
		t.Errorf("asked %d times", n)
	}
}

func TestALongTaskOutputKeepsItsEnd(t *testing.T) {
	out, err := runTaskIn(t.TempDir(), "/bin/sh", "-c", "echo freeze guest filesystem; i=0; while [ $i -lt 3000 ]; do echo 'waiting for a very long time, line after line'; i=$((i+1)); done; echo thaw guest filesystem; echo guest-fsfreeze-thaw problems")
	if err != nil || len(out) > maxTaskOutput+16 || !strings.HasPrefix(out, "freeze guest filesystem\n") || !strings.HasSuffix(out, "\nguest-fsfreeze-thaw problems\n") {
		t.Errorf("%d bytes, %v", len(out), err)
	}
	if v, _ := neededProof(out, true); v != proofImpossible {
		t.Errorf("verdict %d", v)
	}
}
