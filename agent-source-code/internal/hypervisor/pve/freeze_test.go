package pve

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"patchmon-agent/internal/hypervisor"
)

const upidLine = "\"UPID:pve1:00000EC4:00007C8B:6B2EA4FE:qmsnapshot:101:root@pam:\"\n"

func TestThawVerdicts(t *testing.T) {
	const froze = "freeze guest filesystem\nsnapshotting 'drive-scsi0' (lab-thin:vm-101-disk-0)\nthaw guest filesystem\n"
	for output, want := range map[string]thawVerdict{
		testdata(t, filepath.Join("recorded", "snapshot-create-qemu-101.stdout")): thawClean,
		testdata(t, filepath.Join("recorded", "snapshot-create-lxc-102.stdout")):  thawClean,
		"": thawClean,
		"skipping guest filesystem freeze - disabled in VM options\nsnapshotting 'drive-scsi0' (x)\n" + upidLine:                                                         thawClean,
		froze + "waiting for QEMU to finish the 'savevm-end' command...\nsynced guest clock via guest agent to 2026-12-27 08:00:00\n" + upidLine:                         thawClean,
		froze + "could not sync guest time after snapshot - Agent error: x\ntimeout waiting for 'savevm-end' to complete\n" + upidLine:                                   thawClean,
		froze + "guest-fsfreeze-thaw problems - Agent error: unable to thaw guest filesystem\n" + upidLine:                                                               thawFailed,
		froze + "WARN: guest-fsfreeze-thaw problems - x\n":                                                                                                               thawFailed,
		froze + "fsthaw '/proc/123/root//' failed - Invalid argument\n" + upidLine:                                                                                       thawFailed,
		"skipping guest filesystem freeze - already frozen\nsnapshotting 'drive-scsi0' (x)\n" + upidLine:                                                                 thawUnclear,
		froze + "thawing guest filesystem failed - Agent error: unable to thaw guest filesystem\nguest filesystem is still frozen, trying to thaw it again\n" + upidLine: thawUnclear,
		froze + "something Proxmox never said before\n" + upidLine:                                                                                                       thawUnclear,
		"freeze guest filesystem\nsnapshotting 'drive-scsi0' (x)\n":                                                                                                      thawUnclear,
	} {
		if got, line := thawOf(output); got != want || (got == thawClean) != (line == "") {
			t.Errorf("%q: %d %q, want %d", output, got, line, want)
		}
	}
}

func TestASnapshotWhoseGuestMayStillBeFrozenFails(t *testing.T) {
	const clean, failed = "freeze guest filesystem\nthaw guest filesystem\n", "freeze guest filesystem\nthaw guest filesystem\nguest-fsfreeze-thaw problems - Agent error: hook failed\n"
	const unknown = "freeze guest filesystem\nthaw guest filesystem\nlxc: command failed\n"
	cases := []struct {
		name, output, fs string
		frozen           bool
	}{
		{"clean and thawed", clean, "thawed", false},
		{"clean, no answer", clean, "", false},
		{"clean, but still frozen", clean, "frozen", true},
		{"a thaw problem, although the file systems are thawed", failed, "thawed", true},
		{"a thaw problem", failed, "", true},
		{"a line nobody knows, but thawed", unknown, "thawed", false},
		{"a line nobody knows, no answer", unknown, "", true},
		{"frozen before, no answer", "skipping guest filesystem freeze - already frozen\n", "", true},
		{"frozen before, thawed since", "skipping guest filesystem freeze - already frozen\n", "thawed", false},
	}
	for _, g := range []hypervisor.Identity{vm, ct} {
		for _, c := range cases {
			s := newSimulated(t, g)
			s.fs = c.fs
			for _, group := range []string{"112", "112/ns"} {
				s.cgroup(t, group, map[string]string{"thawed": "0", "frozen": "1", "": "?"}[c.fs])
			}
			s.onTask = func(string) (string, error) { s.snaps = append(s.snaps, ours()); return c.output, nil }
			ref, err := s.CreateSnapshot(ctx(t), g, newSnapshot)
			if !c.frozen {
				if err != nil || ref.Ref != snapName {
					t.Errorf("%s, %s: %+v %v", g.Kind, c.name, ref, err)
				}
				continue
			}
			wantCode(t, g.Kind+", "+c.name, err, "guest_frozen")
			st, err := s.SnapshotStatus(ctx(t), g, newSnapshot)
			if want := map[string]string{"frozen": "guest_frozen"}[c.fs]; err != nil || st.State != "ready" || problem(st) != want {
				t.Errorf("%s, %s: status %+v %q %v", g.Kind, c.name, st, problem(st), err)
			}
		}
	}
}

func TestAGuestFrozenForAMomentIsAskedAgain(t *testing.T) {
	s := newSimulated(t, vm)
	run, asked := s.run, 0
	s.run = func(ctx context.Context, limit int, argv ...string) ([]byte, error) {
		if strings.HasSuffix(argv[2], "fsfreeze-status") {
			if asked++; asked == 1 {
				return []byte(`{"result":"frozen"}`), nil
			}
		}
		return run(ctx, limit, argv...)
	}
	if _, err := s.CreateSnapshot(ctx(t), vm, newSnapshot); err != nil || asked != 2 {
		t.Errorf("asked %d times: %v", asked, err)
	}
}

func TestFreezeState(t *testing.T) {
	for agent, asked := range map[string]bool{"1": true, "enabled=1": true, "1,fstrim_cloned_disks=1": true, "0": false, "enabled=0,type=virtio": false, "": false} {
		s := newSimulated(t, vm)
		s.fs = "frozen"
		g := &guest{kind: hypervisor.KindVM, id: "104", path: "/nodes/pve1/qemu/104", conf: guestConfig{"agent": agent}}
		if got := s.freezeState(ctx(t), g); (got == stateFrozen) != asked || (len(s.calls) == 1) != asked {
			t.Errorf("agent %q: %q after %q", agent, got, s.calls)
		}
	}
	g := &guest{kind: hypervisor.KindVM, id: "104", path: "/nodes/pve1/qemu/104", conf: guestConfig{"agent": "1"}}
	for answer, want := range map[string]freezeState{`{"result":"thawed"}`: stateThawed, `{"result":"frozen"}`: stateFrozen,
		`{"result":{"error":{"desc":"disabled"}}}`: freezeUnknown, `{"result":"<b>frozen</b>"}`: freezeUnknown, `{}`: freezeUnknown, `x`: freezeUnknown} {
		d := &Driver{run: func(context.Context, int, ...string) ([]byte, error) { return []byte(answer), nil }}
		if got := d.freezeState(ctx(t), g); got != want {
			t.Errorf("%s: %q", answer, got)
		}
	}
	s, box := newSimulated(t, ct), &guest{kind: hypervisor.KindContainer, id: "112"}
	if got := s.freezeState(ctx(t), box); got != stateThawed {
		t.Errorf("a running container: %q", got)
	}
	s.cgroup(t, "112/ns", "1")
	if got := s.freezeState(ctx(t), box); got != stateFrozen {
		t.Errorf("only the inner control group is frozen: %q", got)
	}
	if err := os.RemoveAll(filepath.Join(s.cgroups, "lxc")); err != nil {
		t.Fatal(err)
	}
	if got := s.freezeState(ctx(t), box); got != freezeUnknown {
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
	if v, _ := thawOf(out); v != thawFailed {
		t.Errorf("verdict %d", v)
	}
}
