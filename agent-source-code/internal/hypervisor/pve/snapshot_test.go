package pve

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"patchmon-agent/internal/hypervisor"
)

const (
	runID    = "1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d"
	snapName = "patchmon-20261230T0200-1a2b3c4d"
	proof    = "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
	snapTime = 1798596014
)

var testNow = time.Date(2026, 12, 30, 2, 0, 0, 0, time.UTC)

var (
	vm = hypervisor.Identity{ExternalID: "104", Kind: "vm", HardwareUUID: "5b0c0f5e-0d0b-4f0e-9a55-3f1f4c1f7f10", PlatformUID: "k2v9x0q7m4c8b1z6t3ha", MACs: []string{"bc:24:11:aa:bb:cc"}}
	ct = hypervisor.Identity{ExternalID: "112", Kind: "container", MACs: []string{"bc:24:11:aa:bb:dd"}}

	newSnapshot = hypervisor.Snapshot{Name: snapName, RunID: runID, DeleteAfter: "2027-01-02T02:00:00Z"}
	oldSnapshot = hypervisor.Snapshot{Name: snapName, Ref: snapName, RunID: runID, TakenAt: "2026-12-30T02:00:14Z", DeleteAfter: "2027-01-02T02:00:00Z"}
)

// simulated is a Proxmox node that answers the driver's commands and can fail at any of them.
type simulated struct {
	*Driver
	mu      sync.Mutex
	replies map[string]string
	conf    map[string]any
	snaps   []map[string]any
	active  string
	taskOf  string
	started time.Time
	qmp     string
	fs      string
	status  string
	calls   []string
	failAt  int
	tasks   []string
	onTask  func(verb string) (string, error)
}

func ours() map[string]any {
	return map[string]any{"name": snapName, "description": "Taken by PatchMon before patching.\npatchmon-run: " + runID + "\n", "snaptime": snapTime}
}

func newSimulated(t *testing.T, g hypervisor.Identity) *simulated {
	t.Helper()
	n := newNode(t)
	s := &simulated{active: "inactive", taskOf: g.ExternalID, started: testNow, fs: "thawed", status: "running", failAt: -1, replies: map[string]string{
		"/cluster/status":           testdata(t, "status-standalone.json"),
		"/version":                  testdata(t, "version.json"),
		"/cluster/ha/resources":     "[]",
		"/cluster/replication":      "[]",
		"/storage":                  `[{"storage":"local","type":"dir","path":"/var/lib/vz"},{"storage":"local-lvm","type":"lvmthin","vgname":"pve","thinpool":"data"},{"storage":"tank","type":"zfspool","pool":"tank"}]`,
		"/nodes/pve1/storage":       `[{"storage":"local","type":"dir","active":1,"total":100,"used":22},{"storage":"local-lvm","active":1,"total":1000,"used":719},{"storage":"tank","active":1,"total":1000,"used":400}]`,
		"/nodes/pve1/disks/lvmthin": `[{"lv":"data","vg":"pve","lv_size":1000,"used":719,"metadata_size":1000,"metadata_used":39}]`,
		"feature":                   `{"hasFeature":1,"nodes":["pve1"]}`,
	}}
	if g.Kind == "vm" {
		s.qmp = "running"
		s.conf = map[string]any{"name": "db-01", "ostype": "l26", "smbios1": "uuid=" + g.HardwareUUID, "net0": "virtio=BC:24:11:AA:BB:CC,bridge=vmbr0", "meta": "ctime=1,uid=" + g.PlatformUID, "agent": "enabled=1,fstrim_cloned_disks=1", "scsi0": "local-lvm:vm-104-disk-0,size=32G", "ide2": "local:iso/debian.iso,media=cdrom", "cores": 2}
		s.replies["file"] = `{"content":"` + proof + `\n","bytes-read":65}`
	} else {
		s.conf = map[string]any{"hostname": "web-02", "net0": "name=eth0,hwaddr=BC:24:11:AA:BB:DD,type=veth", "rootfs": "tank:subvol-112-disk-0,size=8G", "mp0": "tank:subvol-112-disk-1,mp=/data", "lxc": [][]string{{"lxc.mount.entry", "/srv/x srv/x none bind"}, {"lxc.mount.entry", "/dev/net/tun dev/net/tun none bind,create=file"}, {"lxc.apparmor.profile", "unconfined"}}}
		s.replies["file"] = proof + "\n"
	}
	s.onTask = func(verb string) (string, error) {
		if verb == "create" {
			s.snaps = append(s.snaps, ours())
			return "freeze guest filesystem\nthaw guest filesystem\n\"UPID:pve1:...\"", nil
		}
		s.snaps = nil
		return "", nil
	}
	s.Driver = &Driver{root: n.root, poll: time.Millisecond, maxUsedPercent: 85, run: s.answer, task: s.runTask, now: func() time.Time { return testNow }, cgroups: t.TempDir(), thawPatience: 20 * time.Millisecond}
	s.cgroup(t, "112", "0")
	s.cgroup(t, "112/ns", "0")
	return s
}

func (s *simulated) cgroup(t *testing.T, group, frozen string) {
	t.Helper()
	dir := filepath.Join(s.cgroups, "lxc", filepath.FromSlash(group))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cgroup.events"), []byte("populated 1\nfrozen "+frozen+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func scopeAnswer(active, guest string, started time.Time) []byte {
	description := taskUnit
	if active != "inactive" {
		description = "PatchMon snapshot task for guest " + guest + " started " + started.Format(time.RFC3339)
	}
	return []byte("ActiveState=" + active + "\nDescription=" + description + "\n")
}

func (s *simulated) answer(_ context.Context, limit int, argv ...string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	call := strings.Join(argv, " ")
	s.calls = append(s.calls, call)
	if len(s.calls)-1 == s.failAt {
		return nil, errors.New("injected failure")
	}
	if argv[0] == systemctlPath {
		return scopeAnswer(s.active, s.taskOf, s.started), nil
	}
	if argv[0] == pctPath {
		if limit != 256 {
			return nil, errors.New("the proof must be capped at 256 bytes")
		}
		return []byte(s.replies["file"]), nil
	}
	path := argv[2]
	var out any
	switch {
	case strings.HasSuffix(path, "/config"):
		out = s.conf
	case strings.HasSuffix(path, "/snapshot"):
		out = append([]map[string]any{{"name": "current", "description": "You are here!", "running": 1}}, s.snaps...)
	case strings.HasSuffix(path, "/status/current"):
		out = map[string]any{"status": s.status, "qmpstatus": s.qmp}
	case strings.HasSuffix(path, "/feature"):
		return []byte(s.replies["feature"]), nil
	case strings.HasSuffix(path, "/agent/fsfreeze-status"):
		if s.fs == "" {
			return nil, errors.New("QEMU guest agent is not running")
		}
		out = map[string]any{"result": s.fs}
	case strings.HasSuffix(path, "/agent/file-read"):
		return []byte(s.replies["file"]), nil
	default:
		return []byte(s.replies[path]), nil
	}
	return json.Marshal(out)
}

func (s *simulated) runTask(argv ...string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tasks = append(s.tasks, strings.Join(argv, " "))
	return s.onTask(argv[slices.Index(argv, pveshPath)+1])
}

func wantCode(t *testing.T, what string, err error, code string) {
	t.Helper()
	if got := hypervisor.CodeOf(err, "none"); err == nil || got != code {
		t.Errorf("%s: got %v (%s), want %s", what, err, got, code)
	}
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	t.Cleanup(cancel)
	return c
}

func TestCreateStatusDelete(t *testing.T) {
	for _, g := range []hypervisor.Identity{vm, ct} {
		s := newSimulated(t, g)
		if st, err := s.SnapshotStatus(ctx(t), g, newSnapshot); err != nil || st.State != "absent" || st.TakenAt != nil {
			t.Fatalf("%s before: %+v %v", g.Kind, st, err)
		}
		ref, err := s.CreateSnapshot(ctx(t), g, newSnapshot)
		mounts := map[string]int{"vm": 0, "container": 1}[g.Kind]
		if err != nil || ref != (hypervisor.Ref{Ref: snapName, TakenAt: "2026-12-30T02:00:14Z", Frozen: true, UncoveredMounts: mounts}) {
			t.Fatalf("%s: %+v %v", g.Kind, ref, err)
		}
		if st, err := s.SnapshotStatus(ctx(t), g, newSnapshot); err != nil || st.State != "ready" || *st.TakenAt != ref.TakenAt {
			t.Errorf("%s after: %+v %v", g.Kind, st, err)
		}
		_, err = s.CreateSnapshot(ctx(t), g, newSnapshot)
		wantCode(t, "a second snapshot", err, "snapshot_exists")
		for range 2 {
			if err := s.DeleteSnapshot(ctx(t), g, oldSnapshot); err != nil {
				t.Errorf("%s delete, also when already gone: %v", g.Kind, err)
			}
		}
		api, vmstate := "qemu/104", " --vmstate 0"
		if g.Kind == "container" {
			api, vmstate = "lxc/112", ""
		}
		scope := "/usr/bin/systemd-run --scope --quiet --collect --unit=patchmon-guest-snapshot.scope --description=PatchMon snapshot task for guest " +
			g.ExternalID + " started 2026-12-30T02:00:00Z -- /usr/bin/pvesh "
		want := []string{
			scope + "create /nodes/pve1/" + api + "/snapshot --snapname " + snapName + " --description Taken by PatchMon before patching.\npatchmon-run: " + runID +
				"\nPatchMon removes it after 2027-01-02T02:00:00Z. It is safe to delete." + vmstate + " --output-format json",
			scope + "delete /nodes/pve1/" + api + "/snapshot/" + snapName + " --output-format json",
		}
		if !slices.Equal(s.tasks, want) {
			t.Errorf("ran %q\nwant %q", s.tasks, want)
		}
	}
}

func operations(s *simulated, g hypervisor.Identity) map[string]func(context.Context) error {
	return map[string]func(context.Context) error{
		"read_proof": func(c context.Context) error { _, err := s.ReadProof(c, g); return err },
		"check":      func(c context.Context) error { _, err := s.Check(c, g); return err },
		"create":     func(c context.Context) error { _, err := s.CreateSnapshot(c, g, newSnapshot); return err },
		"status":     func(c context.Context) error { _, err := s.SnapshotStatus(c, g, newSnapshot); return err },
		"delete":     func(c context.Context) error { return s.DeleteSnapshot(c, g, oldSnapshot) },
	}
}

func TestIdentityIsCheckedOnEveryOperation(t *testing.T) {
	cases := map[string]struct {
		guest  hypervisor.Identity
		change func(s *simulated, g *hypervisor.Identity)
		code   string
	}{
		"another UUID": {vm, func(s *simulated, _ *hypervisor.Identity) {
			s.conf["smbios1"] = "uuid=6c1d1a6f-1e1c-4a1f-8b66-4a2a5d2a8a21"
		}, "identity_changed"},
		"no UUID in Proxmox": {vm, func(s *simulated, _ *hypervisor.Identity) { delete(s.conf, "smbios1") }, "identity_changed"},
		"no UUID anywhere": {vm, func(s *simulated, g *hypervisor.Identity) {
			delete(s.conf, "smbios1")
			g.HardwareUUID = ""
		}, "identity_changed"},
		"reused VM ID": {vm, func(s *simulated, _ *hypervisor.Identity) { s.conf["meta"] = "uid=aaaaaaaaaaaaaaaaaaaa" }, "identity_changed"},
		"another MAC":  {ct, func(s *simulated, _ *hypervisor.Identity) { s.conf["net0"] = "hwaddr=BC:24:11:00:00:01" }, "identity_changed"},
		"no MACs":      {ct, func(_ *simulated, g *hypervisor.Identity) { g.MACs = nil }, "identity_changed"},
		"reused container ID": {ct, func(s *simulated, g *hypervisor.Identity) {
			s.conf["meta"], g.PlatformUID = "uid=aaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbb"
		}, "identity_changed"},
		"wrong kind":       {vm, func(_ *simulated, g *hypervisor.Identity) { g.Kind = "container" }, "guest_gone"},
		"not on this node": {vm, func(_ *simulated, g *hypervisor.Identity) { g.ExternalID = "105" }, "guest_gone"},
		"path in the ID":   {vm, func(_ *simulated, g *hypervisor.Identity) { g.ExternalID = "104/../131" }, "identity_changed"},
		"option as the ID": {vm, func(_ *simulated, g *hypervisor.Identity) { g.ExternalID = "--help" }, "identity_changed"},
	}
	for name, c := range cases {
		for op := range operations(nil, c.guest) {
			s, g := newSimulated(t, c.guest), c.guest
			s.snaps = []map[string]any{ours()}
			c.change(s, &g)
			code := c.code
			if code == "guest_gone" && (op == "status" || op == "delete") {
				code = "guest_not_here"
			}
			wantCode(t, name+", "+op, operations(s, g)[op](ctx(t)), code)
			if len(s.tasks) != 0 {
				t.Errorf("%s, %s: changed something: %q", name, op, s.tasks)
			}
			for _, call := range s.calls {
				if strings.Contains(call, pctPath) || strings.Contains(call, "file-read") {
					t.Errorf("%s, %s: reached into the guest: %s", name, op, call)
				}
			}
		}
	}
}

func TestCreateRefusals(t *testing.T) {
	cases := map[string]struct {
		change func(s *simulated)
		code   string
	}{
		"disk on a directory": {func(s *simulated) { s.conf["scsi1"] = "local:104/vm-104-disk-1.qcow2" }, "storage_unsupported"},
		"passed-through disk": {func(s *simulated) { s.conf["scsi1"] = "/dev/disk/by-id/x" }, "storage_unsupported"},
		"unknown storage":     {func(s *simulated) { s.conf["efidisk0"] = "ceph:vm-104-disk-1" }, "storage_unsupported"},
		"no disks":            {func(s *simulated) { delete(s.conf, "scsi0") }, "storage_unsupported"},
		"inactive storage": {func(s *simulated) {
			s.replies["/nodes/pve1/storage"] = `[{"storage":"local-lvm","active":0,"total":0,"used":0}]`
		}, "storage_unsupported"},
		"unknown metadata": {func(s *simulated) { s.replies["/nodes/pve1/disks/lvmthin"] = `[]` }, "storage_unsupported"},
		"no feature":       {func(s *simulated) { s.replies["feature"] = `{"hasFeature":0}` }, "storage_unsupported"},
		"data at the limit": {func(s *simulated) {
			s.replies["/nodes/pve1/storage"] = `[{"storage":"local-lvm","active":1,"total":100,"used":85}]`
		}, "storage_too_full"},
		"metadata at the limit": {func(s *simulated) {
			s.replies["/nodes/pve1/disks/lvmthin"] = `[{"lv":"data","vg":"pve","metadata_size":100,"metadata_used":85}]`
		}, "storage_too_full"},
		"locked":            {func(s *simulated) { s.conf["lock"] = "backup" }, "guest_locked"},
		"template":          {func(s *simulated) { s.conf["template"] = 1 }, "snapshots_not_supported"},
		"high availability": {func(s *simulated) { s.replies["/cluster/ha/resources"] = `[{"sid":"vm:104","type":"vm"}]` }, "guest_protected"},
		"replication":       {func(s *simulated) { s.replies["/cluster/replication"] = `[{"id":"104-0","guest":104}]` }, "guest_protected"},
		"another of ours":   {func(s *simulated) { s.snaps = []map[string]any{{"name": "patchmon-20260101T0000-ffffffff"}} }, "snapshot_exists"},
		"busy node":         {func(s *simulated) { s.active = "active" }, "provider_busy"},
	}
	for name, c := range cases {
		s := newSimulated(t, vm)
		c.change(s)
		_, err := s.CreateSnapshot(ctx(t), vm, newSnapshot)
		wantCode(t, name, err, c.code)
		if len(s.tasks) != 0 {
			t.Errorf("%s: started %q", name, s.tasks)
		}
	}
	c := newSimulated(t, ct)
	c.conf["mp1"] = "/mnt/media,mp=/media"
	_, err := c.CreateSnapshot(ctx(t), ct, newSnapshot)
	wantCode(t, "bind mount point", err, "storage_unsupported")
	s := newSimulated(t, vm)
	s.snaps = []map[string]any{{"name": "before-upgrade", "snaptime": 1}}
	if _, err := s.CreateSnapshot(ctx(t), vm, newSnapshot); err != nil {
		t.Errorf("a person's snapshot is no obstacle: %v", err)
	}
}

func TestCreateIsBelievedOnlyWhenProxmoxShowsIt(t *testing.T) {
	cases := map[string]struct {
		task   func(s *simulated) (string, error)
		code   string
		frozen bool
	}{
		"error, but taken": {func(s *simulated) (string, error) {
			s.snaps = append(s.snaps, ours())
			return "", errors.New("exit status 1")
		}, "", false},
		"freeze failed": {func(s *simulated) (string, error) {
			s.snaps = append(s.snaps, ours())
			return "freeze guest filesystem\nunable to freeze guest fs - timeout\n", nil
		}, "", false},
		"success, but absent": {func(*simulated) (string, error) { return "TASK OK", nil }, "snapshot_failed", false},
		"failed":              {func(*simulated) (string, error) { return "lvcreate failed", errors.New("exit status 255") }, "snapshot_failed", false},
		"left locked": {func(s *simulated) (string, error) {
			e := ours()
			e["snapstate"] = "prepare"
			s.snaps, s.conf["lock"] = append(s.snaps, e), "snapshot"
			return "", errors.New("killed")
		}, "snapshot_failed", false},
		"left locked, and part of the task still runs": {func(s *simulated) (string, error) {
			e := ours()
			e["snapstate"] = "prepare"
			s.snaps, s.conf["lock"], s.active = append(s.snaps, e), "snapshot", "active"
			return "", errors.New("killed")
		}, "snapshot_timeout", false},
		"taken, then locked by a backup": {func(s *simulated) (string, error) {
			s.snaps, s.conf["lock"] = append(s.snaps, ours()), "backup"
			return "", nil
		}, "snapshot_timeout", false},
		"half done": {func(s *simulated) (string, error) {
			e := ours()
			e["snapstate"] = "prepare"
			s.snaps = append(s.snaps, e)
			return "", nil
		}, "snapshot_failed", false},
		"someone else's": {func(s *simulated) (string, error) {
			s.snaps = append(s.snaps, map[string]any{"name": snapName, "snaptime": 5, "description": "mine"})
			return "", nil
		}, "snapshot_failed", false},
	}
	for name, c := range cases {
		s := newSimulated(t, vm)
		s.onTask = func(string) (string, error) { return c.task(s) }
		ref, err := s.CreateSnapshot(ctx(t), vm, newSnapshot)
		if c.code != "" {
			wantCode(t, name, err, c.code)
		} else if err != nil || ref.Frozen != c.frozen {
			t.Errorf("%s: %+v %v", name, ref, err)
		}
	}
}

func TestATaskThatFinishesWhileItIsCheckedIsNotInterrupted(t *testing.T) {
	s := newSimulated(t, vm)
	s.onTask = func(string) (string, error) {
		e := ours()
		e["snapstate"] = "prepare"
		s.snaps, s.conf["lock"], s.active = []map[string]any{e}, "snapshot", "active"
		return "", errors.New("pvesh was killed, its worker was not")
	}
	run := s.run
	s.run = func(ctx context.Context, limit int, argv ...string) ([]byte, error) {
		if argv[0] == systemctlPath && len(s.tasks) == 1 {
			s.mu.Lock()
			s.snaps, s.active = []map[string]any{ours()}, "inactive"
			delete(s.conf, "lock")
			s.mu.Unlock()
		}
		return run(ctx, limit, argv...)
	}
	if ref, err := s.CreateSnapshot(ctx(t), vm, newSnapshot); err != nil || ref.Ref != snapName {
		t.Errorf("%+v %v", ref, err)
	}
}

func TestAnInterruptedRemovalIsReportedAndCanBeAskedAbout(t *testing.T) {
	for _, g := range []hypervisor.Identity{vm, ct} {
		s := newSimulated(t, g)
		s.snaps = []map[string]any{ours()}
		s.onTask = func(string) (string, error) {
			s.snaps[0]["snapstate"], s.conf["lock"] = "delete", "snapshot-delete"
			return "", errors.New("killed")
		}
		wantCode(t, g.Kind, s.DeleteSnapshot(ctx(t), g, oldSnapshot), "snapshot_failed")
		st, err := s.SnapshotStatus(ctx(t), g, oldSnapshot)
		if err != nil || st.State != "failed" || problem(st) != "guest_locked" {
			t.Errorf("%s: %+v %v", g.Kind, st, err)
		}
		if len(s.tasks) != 1 {
			t.Errorf("%s: ran %q", g.Kind, s.tasks)
		}
	}
}

func TestAMissingUIDIsUnknownNotAnotherGuest(t *testing.T) {
	for _, g := range []hypervisor.Identity{vm, ct} {
		for name, c := range map[string]struct{ meta, uid string }{
			"not in Proxmox yet":    {"creation-qemu=11.0.3,ctime=1798218977", "kfsjwfe7lgi3aiisqf5k"},
			"no meta at all":        {"", "kfsjwfe7lgi3aiisqf5k"},
			"not known to PatchMon": {"rtime=1798222984806,uid=kfsjwfe7lgi3aiisqf5k", ""},
			"on neither side":       {"", ""},
		} {
			s, want := newSimulated(t, g), g
			want.PlatformUID = c.uid
			if s.conf["meta"] = c.meta; c.meta == "" {
				delete(s.conf, "meta")
			}
			if got, err := s.ReadProof(ctx(t), want); err != nil || got != proof {
				t.Errorf("%s, %s: %v", g.Kind, name, err)
			}
			if r, err := s.Check(ctx(t), want); err != nil || !r.Ready {
				t.Errorf("%s, %s: %+v %v", g.Kind, name, r, err)
			}
		}
	}
}

func TestATaskThatOutlivesTheLimitIsNotStopped(t *testing.T) {
	s := newSimulated(t, vm)
	release, ended := make(chan struct{}), make(chan struct{})
	s.task = func(...string) (string, error) {
		<-release
		close(ended)
		return "", nil
	}
	c, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := s.CreateSnapshot(c, vm, newSnapshot)
	wantCode(t, "time limit", err, "snapshot_timeout")
	close(release)
	<-ended
}

func TestFailureAtEveryCallIsAnErrorAndNeverSuccess(t *testing.T) {
	for _, g := range []hypervisor.Identity{vm, ct} {
		for op := range operations(nil, g) {
			setup := func() *simulated {
				s := newSimulated(t, g)
				if op == "delete" {
					s.snaps = []map[string]any{ours()}
				}
				return s
			}
			clean := setup()
			if err := operations(clean, g)[op](ctx(t)); err != nil {
				t.Fatalf("%s %s: %v", g.Kind, op, err)
			}
			for i := range clean.calls {
				if strings.Contains(clean.calls[i], "fsfreeze-status") {
					continue
				}
				s := setup()
				s.failAt = i
				err := operations(s, g)[op](ctx(t))
				if len(s.tasks) == 0 && err == nil {
					t.Errorf("%s %s: a failure at %q gave success", g.Kind, op, clean.calls[i])
				}
				if len(s.tasks) > 1 {
					t.Errorf("%s %s: ran twice: %q", g.Kind, op, s.tasks)
				}
			}
		}
	}
}

func TestDeleteOnlyOurOwn(t *testing.T) {
	entry := func(change func(map[string]any)) []map[string]any {
		e := ours()
		change(e)
		return []map[string]any{e}
	}
	same := func(map[string]any) {}
	cases := map[string]struct {
		snaps []map[string]any
		req   func(*hypervisor.Snapshot)
		code  string
	}{
		"edited description": {entry(func(e map[string]any) { e["description"] = "keep this" }), nil, "not_our_snapshot"},
		"another run":        {entry(func(e map[string]any) { e["description"] = "patchmon-run: ffffffff-5e6f-4a7b-8c9d-0e1f2a3b4c5d" }), nil, "not_our_snapshot"},
		"marker in a line":   {entry(func(e map[string]any) { e["description"] = "not patchmon-run: " + runID }), nil, "not_our_snapshot"},
		"longer marker":      {entry(func(e map[string]any) { e["description"] = "patchmon-run: " + runID + "x" }), nil, "not_our_snapshot"},
		"another time":       {entry(func(e map[string]any) { e["snaptime"] = snapTime + 1 }), nil, "not_our_snapshot"},
		"a person's name":    {entry(same), func(s *hypervisor.Snapshot) { s.Name, s.Ref = "before-upgrade", "before-upgrade" }, "not_our_snapshot"},
		"current":            {entry(same), func(s *hypervisor.Snapshot) { s.Name, s.Ref = "current", "current" }, "not_our_snapshot"},
		"path":               {entry(same), func(s *hypervisor.Snapshot) { s.Name += "/../x"; s.Ref = s.Name }, "not_our_snapshot"},
		"ref differs":        {entry(same), func(s *hypervisor.Snapshot) { s.Ref = "before-upgrade" }, "not_our_snapshot"},
		"no ref":             {entry(same), func(s *hypervisor.Snapshot) { s.Ref = "" }, "not_our_snapshot"},
		"no time":            {entry(same), func(s *hypervisor.Snapshot) { s.TakenAt = "" }, "not_our_snapshot"},
	}
	for name, c := range cases {
		s, req := newSimulated(t, vm), oldSnapshot
		s.snaps = c.snaps
		if c.req != nil {
			c.req(&req)
		}
		wantCode(t, name, s.DeleteSnapshot(ctx(t), vm, req), c.code)
		if len(s.tasks) != 0 {
			t.Errorf("%s: ran %q", name, s.tasks)
		}
	}
	s := newSimulated(t, vm)
	s.snaps, s.conf["lock"] = []map[string]any{ours()}, "backup"
	wantCode(t, "locked", s.DeleteSnapshot(ctx(t), vm, oldSnapshot), "guest_locked")
	s = newSimulated(t, vm)
	s.snaps = []map[string]any{ours()}
	s.onTask = func(string) (string, error) { return "needed by replication job", errors.New("exit status 255") }
	wantCode(t, "Proxmox refuses", s.DeleteSnapshot(ctx(t), vm, oldSnapshot), "snapshot_failed")
	for _, task := range s.tasks {
		if strings.Contains(task, "force") {
			t.Errorf("never force: %s", task)
		}
	}
	s = newSimulated(t, vm)
	s.snaps = []map[string]any{ours()}
	s.conf["scsi1"], s.replies["/cluster/ha/resources"] = "local:x", `[{"sid":"vm:104"}]`
	if err := s.DeleteSnapshot(ctx(t), vm, oldSnapshot); err != nil {
		t.Errorf("a guest that can no longer be snapshotted still gets its snapshot removed: %v", err)
	}
}

func TestAGuestThatMovedWithItsSnapshot(t *testing.T) {
	for _, g := range []hypervisor.Identity{vm, ct} {
		s := newSimulated(t, g)
		s.snaps = []map[string]any{ours()}
		dir := map[string]string{"vm": "qemu-server", "container": "lxc"}[g.Kind]
		file := filepath.Join(dir, g.ExternalID+".conf")
		if err := os.MkdirAll(filepath.Join(s.root, "nodes", "pve2", dir), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(s.root, "nodes", "pve1", file), filepath.Join(s.root, "nodes", "pve2", file)); err != nil {
			t.Fatal(err)
		}
		wantCode(t, "delete on the old node", s.DeleteSnapshot(ctx(t), g, oldSnapshot), "guest_not_here")
		_, err := s.SnapshotStatus(ctx(t), g, newSnapshot)
		wantCode(t, "status on the old node", err, "guest_not_here")
		if len(s.tasks) != 0 {
			t.Errorf("the old node ran %q", s.tasks)
		}
		for _, c := range s.calls {
			if strings.Contains(c, "pve2") {
				t.Errorf("the old node reached for the new one: %s", c)
			}
		}
		s.replies["/cluster/status"] = strings.ReplaceAll(s.replies["/cluster/status"], "pve1", "pve2")
		for path, reply := range s.replies {
			s.replies[strings.ReplaceAll(path, "pve1", "pve2")] = reply
		}
		if st, err := s.SnapshotStatus(ctx(t), g, newSnapshot); err != nil || st.State != "ready" {
			t.Errorf("status on the new node: %+v %v", st, err)
		}
		if err := s.DeleteSnapshot(ctx(t), g, oldSnapshot); err != nil || len(s.tasks) != 1 || !strings.Contains(s.tasks[0], "/nodes/pve2/") {
			t.Errorf("delete on the new node: %v %q", err, s.tasks)
		}
		if err := s.DeleteSnapshot(ctx(t), g, oldSnapshot); err != nil {
			t.Errorf("guest here, snapshot gone: %v", err)
		}
	}
}

func problem(st hypervisor.State) string {
	if st.Problem == nil {
		return ""
	}
	return *st.Problem
}

func TestStatus(t *testing.T) {
	const none = "not listed"
	for _, c := range []struct {
		snapstate, lock, qmp, unit, want, problem string
	}{
		{"", "", "running", "inactive", "ready", ""},
		{"", "snapshot", "running", "active", "creating", ""},
		{"", "backup", "running", "inactive", "creating", ""},
		{"prepare", "snapshot", "running", "active", "creating", ""},
		{"prepare", "snapshot", "save-vm", "active", "creating", ""},
		{"prepare", "snapshot", "running", "inactive", "failed", "guest_locked"},
		{"prepare", "snapshot", "save-vm", "inactive", "failed", "guest_paused"},
		{"prepare", "", "save-vm", "inactive", "failed", "guest_paused"},
		{"prepare", "", "paused", "inactive", "failed", "guest_paused"},
		{"prepare", "", "running", "inactive", "failed", ""},
		{"prepare", "backup", "paused", "inactive", "failed", ""},
		{"delete", "snapshot-delete", "running", "active", "deleting", ""},
		{"delete", "snapshot-delete", "running", "inactive", "failed", "guest_locked"},
		{"", "", "paused", "inactive", "ready", ""},
		{"", "", "io-error", "inactive", "ready", ""},
		{"", "snapshot", "save-vm", "inactive", "creating", ""},
		{none, "", "stopped", "inactive", "absent", ""},
		{none, "", "save-vm", "inactive", "absent", "guest_paused"},
		{none, "", "save-vm", "active", "creating", ""},
		{none, "snapshot", "save-vm", "inactive", "absent", ""},
		{none, "backup", "paused", "inactive", "absent", ""},
	} {
		s, e := newSimulated(t, vm), ours()
		if c.snapstate != "" {
			e["snapstate"] = c.snapstate
		}
		if c.lock != "" {
			s.conf["lock"] = c.lock
		}
		if c.snapstate != none {
			s.snaps = []map[string]any{e}
		}
		s.qmp, s.active = c.qmp, c.unit
		st, err := s.SnapshotStatus(ctx(t), vm, newSnapshot)
		if err != nil || st.State != c.want || problem(st) != c.problem {
			t.Errorf("%+v: %+v %v", c, st, err)
		}
		if len(s.tasks) != 0 {
			t.Errorf("%+v: status changed something: %q", c, s.tasks)
		}
		for _, call := range s.calls {
			if !strings.HasPrefix(call, pveshPath+" get ") && !strings.HasPrefix(call, systemctlPath+" show ") && call != pveshPath+" create /nodes/pve1/qemu/104/agent/fsfreeze-status --output-format json" {
				t.Errorf("%+v: status only reads, but ran %q", c, call)
			}
		}
	}
	s := newSimulated(t, ct)
	e := ours()
	e["snapstate"], s.conf["lock"] = "prepare", "snapshot"
	s.snaps = []map[string]any{e}
	if st, err := s.SnapshotStatus(ctx(t), ct, newSnapshot); err != nil || st.State != "failed" || problem(st) != "guest_locked" {
		t.Errorf("a container left locked: %+v %v", st, err)
	}
	s = newSimulated(t, vm)
	s.qmp = ""
	if st, err := s.SnapshotStatus(ctx(t), vm, newSnapshot); err == nil {
		t.Errorf("an unknown run state is not the same as running: %+v", st)
	}
	s = newSimulated(t, vm)
	s.active = "active"
	if st, err := s.SnapshotStatus(ctx(t), vm, newSnapshot); err != nil || st.State != "creating" {
		t.Errorf("not listed yet: %+v %v", st, err)
	}
	s = newSimulated(t, vm)
	s.snaps = []map[string]any{{"name": snapName, "snaptime": 5, "description": "mine"}}
	_, err := s.SnapshotStatus(ctx(t), vm, newSnapshot)
	wantCode(t, "someone else's", err, "not_our_snapshot")
}

func TestATaskThatStartsDuringStatusIsNotAnInterruptedOne(t *testing.T) {
	s, e := newSimulated(t, vm), ours()
	e["snapstate"], s.conf["lock"], s.qmp = "prepare", "snapshot", "save-vm"
	s.snaps = []map[string]any{e}
	run := s.run
	s.run = func(ctx context.Context, limit int, argv ...string) ([]byte, error) {
		out, err := run(ctx, limit, argv...)
		if argv[0] == systemctlPath {
			s.mu.Lock()
			s.active = "active"
			s.mu.Unlock()
		}
		return out, err
	}
	if st, err := s.SnapshotStatus(ctx(t), vm, newSnapshot); err != nil || st.State != "creating" || st.Problem != nil {
		t.Errorf("%+v %v", st, err)
	}
}

func TestAPersonsSnapshotDuringStatusDoesNotLookInterrupted(t *testing.T) {
	s := newSimulated(t, vm)
	run, read := s.run, false
	s.run = func(ctx context.Context, limit int, argv ...string) ([]byte, error) {
		out, err := run(ctx, limit, argv...)
		if strings.HasSuffix(argv[2], "/config") && !read {
			read = true
			s.mu.Lock()
			s.conf["lock"], s.qmp = "snapshot", "save-vm"
			s.mu.Unlock()
		}
		return out, err
	}
	if st, err := s.SnapshotStatus(ctx(t), vm, newSnapshot); err != nil || st.State != "absent" || st.Problem != nil {
		t.Errorf("%+v %v", st, err)
	}
}

func TestStatusReadsTheRunStateAndTheListTogether(t *testing.T) {
	s := newSimulated(t, vm)
	run, list, state := s.run, make(chan struct{}), make(chan struct{})
	s.run = func(ctx context.Context, limit int, argv ...string) ([]byte, error) {
		mine, other := list, state
		switch {
		case strings.HasSuffix(argv[2], "/status/current"):
			mine, other = state, list
		case !strings.HasSuffix(argv[2], "/snapshot"):
			return run(ctx, limit, argv...)
		}
		close(mine)
		select {
		case <-other:
			return run(ctx, limit, argv...)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if st, err := s.SnapshotStatus(ctx(t), vm, newSnapshot); err != nil || st.State != "absent" {
		t.Errorf("%+v %v", st, err)
	}
}

func TestTheLiveConfigurationKeepsNoSecrets(t *testing.T) {
	s := newSimulated(t, vm)
	s.conf["cipassword"], s.conf["args"], s.conf["description"] = "s3cr3t", "s3cr3t", "s3cr3t"
	g, err := s.guest(ctx(t), vm)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range g.conf {
		if v == "s3cr3t" {
			t.Errorf("kept %s", k)
		}
	}
}

func TestReadProof(t *testing.T) {
	for _, g := range []hypervisor.Identity{vm, ct} {
		s := newSimulated(t, g)
		if got, err := s.ReadProof(ctx(t), g); err != nil || got != proof {
			t.Errorf("%s: %q %v", g.Kind, got, err)
		}
		want := "/usr/bin/pvesh get /nodes/pve1/qemu/104/agent/file-read --file /etc/patchmon/guest-proof --count 256 --output-format json"
		if g.Kind == "container" {
			want = "/usr/sbin/pct exec 112 --keep-env 0 -- /bin/cat /etc/patchmon/guest-proof"
		}
		if s.calls[len(s.calls)-1] != want {
			t.Errorf("ran %q", s.calls[len(s.calls)-1])
		}
		for _, bad := range []string{"", "x", proof + proof, "\x1b[31m", "<script>"} {
			s := newSimulated(t, g)
			s.replies["file"] = bad
			if g.Kind == "vm" {
				b, _ := json.Marshal(map[string]string{"content": bad})
				s.replies["file"] = string(b)
			}
			got, err := s.ReadProof(ctx(t), g)
			wantCode(t, "a hostile guest", err, "proof_failed")
			if got != "" {
				t.Errorf("returned %q", got)
			}
		}
	}
	s := newSimulated(t, vm)
	s.conf["ostype"] = "win11"
	_, _ = s.ReadProof(ctx(t), vm)
	if last := s.calls[len(s.calls)-1]; !strings.Contains(last, `--file C:\ProgramData\PatchMon\guest-proof `) {
		t.Errorf("Windows path: %s", last)
	}
}

func TestListWithStorage(t *testing.T) {
	n := newNode(t)
	s := newSimulated(t, vm)
	n.out = s.replies
	n.out["/cluster/resources"] = testdata(t, "resources.json")
	n.maxUsedPercent = 85
	n.write(t, "nodes/pve1/lxc/112.conf", testdata(t, "112.conf")+"lxc.mount.entry: /srv/x srv/x none bind\nlxc.mount.entry = /srv/y srv/y none bind\n[snap]\nlxc.mount.entry: /srv/z z none bind\n")
	n.out["/cluster/replication"] = `[{"guest":"131"}]`
	guests, err := n.List(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, g := range guests {
		b, _ := json.Marshal(g.Snapshot)
		got = append(got, g.ExternalID+" "+string(b))
	}
	want := []string{
		`104 {"supported":true,"reason":null,"uncovered_mounts":0,"storage":[{"name":"local-lvm","type":"lvmthin","used_percent":71,"metadata_percent":3}]}`,
		`112 {"supported":false,"reason":"storage_unsupported","uncovered_mounts":3,"storage":[{"name":"local-lvm","type":"lvmthin","used_percent":71,"metadata_percent":3}]}`,
		`131 {"supported":false,"reason":"guest_protected","uncovered_mounts":0,"storage":[]}`,
		`140 {"supported":false,"reason":"storage_unsupported","uncovered_mounts":0,"storage":[]}`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
