package pve

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"patchmon-agent/internal/hypervisor"
)

// recorded answers with the output of a standalone Proxmox VE 9.2.21 node.
func recorded(t *testing.T) *Driver {
	t.Helper()
	read := func(name string) []byte { return []byte(testdata(t, filepath.Join("recorded", name))) }
	files := map[string]string{
		"/version": "version", "/cluster/status": "cluster-status", "/cluster/resources": "cluster-resources-vm", "/storage": "storage",
		"/nodes/pve1/storage": "nodes-storage", "/nodes/pve1/disks/lvmthin": "disks-lvmthin",
		"/cluster/ha/resources": "ha-resources", "/cluster/replication": "replication",
		"/nodes/pve1/qemu/101/status/current": "qemu-101-status",
	}
	for _, g := range []string{"qemu/101", "lxc/102"} {
		name := strings.ReplaceAll(g, "/", "-")
		files["/nodes/pve1/"+g+"/config"] = name + "-config-current"
		files["/nodes/pve1/"+g+"/snapshot"] = name + "-snapshots"
		files["/nodes/pve1/"+g+"/feature"] = name + "-feature-snapshot"
	}
	d := &Driver{root: t.TempDir(), poll: time.Millisecond, now: time.Now, cgroups: t.TempDir(), thawPatience: 20 * time.Millisecond, maxUsedPercent: 85, run: func(_ context.Context, _ int, argv ...string) ([]byte, error) {
		if argv[0] == systemctlPath {
			return scopeAnswer("inactive", "", time.Time{}), nil
		}
		if argv[2] == "/nodes/pve1/qemu/101/agent/fsfreeze-status" {
			return []byte(`{"result":"thawed"}`), nil
		}
		f, ok := files[argv[2]]
		if !ok {
			return nil, errors.New("not recorded: " + argv[2])
		}
		return read(f + ".json"), nil
	}}
	for id, dir := range map[string]string{"101": "qemu-server", "102": "lxc", "103": "lxc", "104": "qemu-server", "105": "qemu-server"} {
		path := filepath.Join(d.root, "nodes", "pve1", dir)
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, id+".conf"), read(id+".conf"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(d.root, "pve-root-ca.pem"), []byte(testdata(t, "pve-root-ca.txt")), 0o600); err != nil {
		t.Fatal(err)
	}
	group := filepath.Join(d.cgroups, "lxc", "102")
	if err := os.MkdirAll(group, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(group, "cgroup.events"), []byte("populated 1\nfrozen 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestRecordedNode(t *testing.T) {
	d := recorded(t)
	desc, err := d.Describe(context.Background())
	if err != nil || desc.Version != "9.2.21" || desc.NodeName != "pve1" || desc.Clustered || desc.ClusterName != nil || desc.ClusterKey != testCAKey {
		t.Errorf("%+v %v", desc, err)
	}
	guests, err := d.List(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	type summary struct{ id, kind, name, state, uuid, mac, storage string }
	var got []summary
	for _, g := range guests {
		s := summary{g.ExternalID, g.Kind, g.Name, g.State, "", g.MACs[0], g.Snapshot.Storage[0].Name}
		if g.HardwareUUID != nil {
			s.uuid = *g.HardwareUUID
		}
		if !g.Snapshot.Supported || len(g.Snapshot.Storage) != 1 || len(g.MACs) != 1 {
			t.Errorf("%s: %+v", g.ExternalID, g.Snapshot)
		}
		got = append(got, s)
	}
	want := []summary{
		{"101", "vm", "lab-vm-thin", "running", "a7efd547-ae8c-4690-b032-a759a03d515d", "bc:24:11:4b:a9:4b", "lab-thin"},
		{"102", "container", "lab-ct-unpriv", "running", "", "bc:24:11:19:d9:34", "lab-thin"},
		{"103", "container", "lab-ct-priv", "running", "", "bc:24:11:ca:ae:09", "lab-zfs"},
		{"104", "vm", "lab-vm-zfs", "stopped", "5acd6c2c-e722-42d7-abf9-523eda627e04", "bc:24:11:d1:94:28", "lab-zfs"},
		{"105", "vm", "lab-vm-stopped", "stopped", "c46fb611-6f97-47b9-8b93-bef860eff672", "bc:24:11:9c:fe:8e", "lab-thin"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestRecordedFreezeMessages(t *testing.T) {
	for output, want := range map[string]bool{
		"freeze guest filesystem\nsnapshotting 'drive-scsi0' (lab-thin:vm-101-disk-0)\nthaw guest filesystem\n":                                                                                                                   true,
		"skipping guest filesystem freeze - agent configured but not running?\nsnapshotting 'drive-scsi0' (lab-thin:vm-101-disk-0)\n":                                                                                             false,
		"skipping guest filesystem freeze - disabled in VM options\nsnapshotting 'drive-scsi0' (lab-thin:vm-101-disk-0)\n":                                                                                                        false,
		"freeze guest filesystem\nunable to freeze guest fs - child process has failed to execute fsfreeze hook: exit status 1\nsnapshotting 'drive-scsi0' (lab-thin:vm-101-disk-0)\nthaw guest filesystem\nTASK OK\n":            false,
		"freeze guest filesystem\nunable to freeze guest fs - Command guest-fsfreeze-freeze has been disabled: the command is not allowed\nsnapshotting 'drive-scsi0' (lab-thin:vm-101-disk-0)\nthaw guest filesystem\nTASK OK\n": false,
	} {
		if got := frozen(output); got != want {
			t.Errorf("%q: %t", output, got)
		}
	}
}

func TestRecordedSnapshots(t *testing.T) {
	d := recorded(t)
	snap := hypervisor.Snapshot{Name: "patchmon-20261225T1700-0a1b2c3d", RunID: "0a1b2c3d-0000-4000-8000-000000000001"}
	for _, c := range []struct {
		guest  hypervisor.Identity
		taken  string
		output string
	}{
		{hypervisor.Identity{ExternalID: "101", Kind: "vm", HardwareUUID: "a7efd547-ae8c-4690-b032-a759a03d515d"}, "2026-12-25T17:16:46Z", "snapshot-create-qemu-101.stdout"},
		{hypervisor.Identity{ExternalID: "102", Kind: "container", MACs: []string{"bc:24:11:19:d9:34"}}, "2026-12-25T17:16:49Z", "snapshot-create-lxc-102.stdout"},
	} {
		if r, err := d.Check(context.Background(), c.guest); err != nil || !r.Ready || r.Storage[0].UsedPercent != 26 || *r.Storage[0].MetadataPercent != 11 {
			t.Errorf("%s: %+v %v", c.guest.ExternalID, r, err)
		}
		st, err := d.SnapshotStatus(context.Background(), c.guest, snap)
		if err != nil || st.State != hypervisor.SnapshotReady || *st.TakenAt != c.taken {
			t.Errorf("%s: %+v %v", c.guest.ExternalID, st, err)
		}
		if !frozen(testdata(t, filepath.Join("recorded", c.output))) {
			t.Errorf("%s: the recorded task froze the guest", c.guest.ExternalID)
		}
	}
}

// The recorded output of these lists leaves out the description, which is added back here.
func TestRecordedInterruptedTasks(t *testing.T) {
	const (
		create  = `{"name":"patchmon-20261225T1700-0a1b2c3d","snapstate":"prepare","snaptime":1798220846,"vmstate":0},`
		remove  = `{"name":"patchmon-20261225T1700-0a1b2c3d","snapstate":"delete","snaptime":1798220846,"vmstate":0},`
		current = `{"digest":"0ae205d35fb0b0eba9c0562568c9256f500453ef","name":"current","running":1}`
	)
	snap := hypervisor.Snapshot{Name: "patchmon-20261225T1700-0a1b2c3d", RunID: "0a1b2c3d-0000-4000-8000-000000000001"}
	vm := hypervisor.Identity{ExternalID: "101", Kind: "vm", HardwareUUID: "a7efd547-ae8c-4690-b032-a759a03d515d"}
	ct := hypervisor.Identity{ExternalID: "102", Kind: "container", MACs: []string{"bc:24:11:19:d9:34"}}
	for _, c := range []struct {
		name            string
		guest           hypervisor.Identity
		lock, list, qmp string
		state, problem  string
	}{
		{"VM, create killed", vm, "snapshot", create, "save-vm", "failed", "guest_paused"},
		{"then unlocked only", vm, "", create, "save-vm", "failed", "guest_paused"},
		{"then removal failed", vm, "snapshot-delete", remove, "running", "failed", "guest_locked"},
		{"then removed with force", vm, "", "", "running", "absent", ""},
		{"VM on ZFS that runs with frozen file systems", vm, "snapshot", create, "running", "failed", "guest_locked"},
		{"container, create killed", ct, "snapshot", create, "", "failed", "guest_locked"},
		{"container, removal killed", ct, "snapshot-delete", remove, "", "failed", "guest_locked"},
	} {
		d := recorded(t)
		run := d.run
		d.run = func(ctx context.Context, limit int, argv ...string) ([]byte, error) {
			out, err := run(ctx, limit, argv...)
			switch {
			case err != nil:
			case strings.HasSuffix(argv[2], "/config") && c.lock != "":
				out = []byte(strings.Replace(string(out), "{", `{"lock":"`+c.lock+`",`, 1))
			case strings.HasSuffix(argv[2], "/snapshot"):
				out = []byte("[" + strings.Replace(c.list, "{", `{"description":"patchmon-run: `+snap.RunID+`",`, 1) + current + "]")
			case strings.HasSuffix(argv[2], "/status/current"):
				out = []byte(strings.Replace(string(out), `"qmpstatus": "running"`, `"qmpstatus": "`+c.qmp+`"`, 1))
			}
			return out, err
		}
		st, err := d.SnapshotStatus(context.Background(), c.guest, snap)
		if err != nil || st.State != c.state || problem(st) != c.problem {
			t.Errorf("%s: %+v %v", c.name, st, err)
		}
	}
}
