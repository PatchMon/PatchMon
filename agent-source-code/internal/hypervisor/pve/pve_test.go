package pve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"patchmon-agent/internal/hypervisor"
)

// testCAKey holds what `openssl x509 -fingerprint -sha256` prints for testdata/pve-root-ca.txt.
const testCAKey = "ca:4be46c8e7d03988aee801e6b47c1fdc0cb9781b25016dd9bdf6071c4af29673b"

type node struct {
	*Driver
	out   map[string]string
	fail  string
	calls [][]string
}

func testdata(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func newNode(t *testing.T) *node {
	t.Helper()
	n := &node{out: map[string]string{
		"/version":           testdata(t, "version.json"),
		"/cluster/status":    testdata(t, "status-standalone.json"),
		"/cluster/resources": testdata(t, "resources.json"),
	}}
	n.Driver = &Driver{root: t.TempDir(), run: func(_ context.Context, limit int, argv ...string) ([]byte, error) {
		n.calls = append(n.calls, argv)
		if limit != maxOutput {
			t.Errorf("limit %d", limit)
		}
		if argv[2] == n.fail {
			return nil, errors.New("ipcc_send_rec failed: Connection refused")
		}
		return []byte(n.out[argv[2]]), nil
	}}
	n.write(t, "cluster-id", "w5qczgiem26qnwzwsoil\n")
	n.write(t, "pve-root-ca.pem", testdata(t, "pve-root-ca.txt"))
	for id, dir := range map[string]string{"104": "qemu-server", "131": "qemu-server", "9000": "qemu-server", "112": "lxc"} {
		n.write(t, "nodes/pve1/"+dir+"/"+id+".conf", testdata(t, id+".conf"))
	}
	n.write(t, "nodes/pve1/qemu-server/140.conf", "memory: 512\n")
	return n
}

func (n *node) write(t *testing.T, name, content string) {
	t.Helper()
	path := filepath.Join(n.root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDescribe(t *testing.T) {
	n := newNode(t)
	d, err := n.Describe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := hypervisor.Description{
		Platform: "proxmox", PlatformName: "Proxmox VE", Version: "9.2.41", IDLabel: "VMID",
		ClusterKey: testCAKey, NodeName: "pve1", Capabilities: hypervisor.Capabilities{List: true, Identify: true, Snapshot: true, Delete: true},
	}
	if !reflect.DeepEqual(d, want) {
		t.Errorf("standalone: %+v", d)
	}
	n.out["/cluster/status"] = testdata(t, "status-cluster.json")
	d, err = n.Describe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !d.Clustered || d.ClusterName == nil || *d.ClusterName != "office" || d.NodeName != "pve1" {
		t.Errorf("cluster: %+v", d)
	}
}

func TestClusterKey(t *testing.T) {
	ca := testdata(t, "pve-root-ca.txt")
	const id = "w5qczgiem26qnwzwsoil\n"
	for name, c := range map[string]struct{ ca, id, want string }{
		"before 9.3":           {ca, "", testCAKey},
		"after the upgrade":    {ca, id, testCAKey},
		"rewritten line ends":  {strings.ReplaceAll(ca, "\n", "\r\n") + "\n\n", id, testCAKey},
		"no CA":                {"", id, "id:w5qczgiem26qnwzwsoil"},
		"neither":              {"", "", ""},
		"a CA file cut short":  {ca[:len(ca)/2], id, ""},
		"no CA, unusable ID":   {"", "a b\n", ""},
		"no CA, empty ID file": {"", "\n", ""},
		"not a certificate":    {strings.ReplaceAll(ca, "CERTIFICATE", "PUBLIC KEY"), id, ""},
	} {
		n := &node{Driver: &Driver{root: t.TempDir()}}
		for file, content := range map[string]string{"pve-root-ca.pem": c.ca, "cluster-id": c.id} {
			if content != "" {
				n.write(t, file, content)
			}
		}
		if got, err := n.clusterKey(context.Background()); got != c.want || (err == nil) != (c.want != "") {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
}

func TestList(t *testing.T) {
	n := newNode(t)
	guests, err := n.List(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(guests)
	want := `[{"external_id":"104","kind":"vm","name":"db-01","state":"running","hardware_uuid":"5b0c0f5e-0d0b-4f0e-9a55-3f1f4c1f7f10","platform_uid":"k2v9x0q7m4c8b1z6t3ha","macs":["bc:24:11:aa:bb:cc"],"snapshot":null},` +
		`{"external_id":"112","kind":"container","name":"web-02","state":"running","hardware_uuid":null,"platform_uid":null,"macs":["bc:24:11:aa:bb:dd"],"snapshot":null},` +
		`{"external_id":"131","kind":"vm","name":"test-7","state":"stopped","hardware_uuid":"6c1d1a6f-1e1c-4a1f-8b66-4a2a5d2a8a21","platform_uid":null,"macs":["bc:24:11:aa:bb:ee"],"snapshot":null},` +
		`{"external_id":"140","kind":"vm","name":"VM 140","state":"unknown","hardware_uuid":null,"platform_uid":null,"macs":[],"snapshot":null}]`
	if string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestOnlyFixedReadCommandsRun(t *testing.T) {
	n := newNode(t)
	if _, err := hypervisor.Collect(context.Background(), n, true, hypervisor.SnapshotPolicy{}); err != nil {
		t.Fatal(err)
	}
	allowed := []string{
		"/usr/bin/pvesh get /version --output-format json",
		"/usr/bin/pvesh get /cluster/status --output-format json",
		"/usr/bin/pvesh get /cluster/resources --type vm --output-format json",
	}
	for _, c := range n.calls {
		if !slices.Contains(allowed, strings.Join(c, " ")) {
			t.Errorf("ran %q", c)
		}
	}
}

func TestAnyFailureFailsTheList(t *testing.T) {
	for _, path := range []string{"/version", "/cluster/status", "/cluster/resources"} {
		for _, broken := range []string{"fail", "", "null}", `{"x":`, `"text"`} {
			n := newNode(t)
			if broken == "fail" {
				n.fail = path
			} else {
				n.out[path] = broken
			}
			if inv, err := hypervisor.Collect(context.Background(), n, true, hypervisor.SnapshotPolicy{}); err == nil {
				t.Errorf("%s answering %q: got %+v", path, broken, inv)
			}
		}
	}
	n := newNode(t)
	n.out["/cluster/status"] = strings.Replace(testdata(t, "status-cluster.json"), `"quorate": 1`, `"quorate": 0`, 1)
	if inv, err := hypervisor.Collect(context.Background(), n, true, hypervisor.SnapshotPolicy{}); err == nil {
		t.Errorf("without quorum: %+v", inv)
	}
	n = newNode(t)
	if err := os.RemoveAll(filepath.Join(n.root, "nodes")); err != nil {
		t.Fatal(err)
	}
	if g, err := n.List(context.Background(), false); err == nil {
		t.Errorf("/etc/pve not mounted must not read as no guests: %v", g)
	}
	n = newNode(t)
	n.write(t, "nodes/pve1/qemu-server/104.conf", strings.Repeat("#", maxConfigFile+1))
	if _, err := n.List(context.Background(), false); err == nil {
		t.Error("an oversized configuration must fail")
	}
}

func TestHostileNodeAndGuestValues(t *testing.T) {
	for _, name := range []string{"", "../../etc", "pve1/../pve2", "-x", "pve 1", "pve1\n", strings.Repeat("a", 64)} {
		n := newNode(t)
		b, _ := json.Marshal([]map[string]any{{"type": "node", "local": 1, "name": name}})
		n.out["/cluster/status"] = string(b)
		if _, err := n.List(context.Background(), false); err == nil {
			t.Errorf("node name %q accepted", name)
		}
	}
	for _, id := range []any{"../104", "104/../131", "0104", 99, -104, 1.5, "104 --x", "1000000000", nil, true} {
		n := newNode(t)
		b, _ := json.Marshal([]map[string]any{{"type": "qemu", "node": "pve1", "vmid": id}})
		n.out["/cluster/resources"] = string(b)
		if g, err := n.List(context.Background(), false); err != nil || len(g) != 0 {
			t.Errorf("guest ID %v: %v %v", id, g, err)
		}
	}
	n := newNode(t)
	n.write(t, "nodes/pve1/qemu-server/104.conf", "name: \x1b[31m\u202e<b>"+strings.Repeat("é", 400)+"\xff\n"+
		"smbios1: uuid=$(id)\nmeta: uid=a;b\nnet0: virtio=zz:24:11:aa:bb:cc\nnet1: virtio=BC:24:11:AA:BB:CC\nnet2: e1000=bc:24:11:aa:bb:cc\n")
	g, err := n.List(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if r := []rune(g[0].Name); len(r) != 255 || !strings.HasPrefix(g[0].Name, "[31m<b>é") {
		t.Errorf("name %d %q", len(r), g[0].Name)
	}
	if g[0].HardwareUUID != nil || g[0].PlatformUID != nil || !reflect.DeepEqual(g[0].MACs, []string{"bc:24:11:aa:bb:cc"}) {
		t.Errorf("%+v", g[0])
	}
}

func TestMACsAreCapped(t *testing.T) {
	var b strings.Builder
	for i := range 40 {
		fmt.Fprintf(&b, "net%d: virtio=02:00:00:00:00:%02x\n", i, i)
	}
	if got := parseConfig([]byte(b.String())).macs(true); len(got) != maxMACs || got[10] != "02:00:00:00:00:0a" {
		t.Errorf("%v", got)
	}
	if got := parseConfig([]byte("net0: name=02:00:00:00:00:01,bridge=vmbr0\n")).macs(false); len(got) != 0 {
		t.Errorf("a container's MAC is hwaddr only: %v", got)
	}
}

func TestOnlyTheCurrentConfigurationCounts(t *testing.T) {
	const old = "smbios1: uuid=11111111-1111-4111-8111-111111111111\nnet0: virtio=02:00:00:00:00:02\nnet1: virtio=02:00:00:00:00:03\nmeta: uid=aaaaaaaaaaaaaaaaaaaa\ntemplate: 1\n"
	current := testdata(t, "131.conf")
	want := parseConfig([]byte(current))
	for _, section := range []string{"[PENDING]", "[before-upgrade]", "[special:cloudinit]"} {
		if got := parseConfig([]byte(current + "\n" + section + "\n" + old)); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v", section, got)
		}
		if got := parseConfig([]byte(section + "\n" + old)); len(got) != 0 {
			t.Errorf("%s alone: %v", section, got)
		}
	}
}

func TestSecretsAreNeitherKeptNorReported(t *testing.T) {
	const secret = "s3cr3t"
	lines := "#notes " + secret + "\ncipassword: " + secret + "\nargs: -object secret,data=" + secret + "\nciuser: " + secret + "\nsshkeys: " + secret + "\n"
	if c := parseConfig([]byte(lines)); len(c) != 0 {
		t.Errorf("kept %v", c)
	}
	n := newNode(t)
	n.write(t, "nodes/pve1/qemu-server/104.conf", lines+testdata(t, "104.conf"))
	inv, err := hypervisor.Collect(context.Background(), n, true, hypervisor.SnapshotPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(inv); strings.Contains(string(b), secret) {
		t.Errorf("sent %s", b)
	}
	n.write(t, "nodes/pve1/qemu-server/104.conf", strings.Repeat(lines, maxConfigFile/len(lines)+1))
	if _, err := n.List(context.Background(), false); err == nil || strings.Contains(err.Error(), secret) {
		t.Errorf("%v", err)
	}
}

func TestAHungConfigReadLeavesOneReader(t *testing.T) {
	release, started := make(chan struct{}), make(chan struct{}, 1)
	short, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	hung := func() (int, error) { started <- struct{}{}; <-release; return 1, nil }
	if _, err := onConfig(short, hung); !errors.Is(err, errConfigTimeout) {
		t.Fatalf("a hung read: %v", err)
	}
	<-started
	n := newNode(t)
	for range 3 {
		waiting, stop := context.WithTimeout(context.Background(), 20*time.Millisecond)
		if g, err := n.List(waiting, false); !errors.Is(err, errConfigTimeout) || g != nil {
			t.Errorf("a list behind a hung read: %v %v", g, err)
		}
		stop()
	}
	if len(started) != 0 {
		t.Error("a second reader was started")
	}
	close(release)
	if _, err := n.List(context.Background(), false); err != nil {
		t.Errorf("after the mount came back: %v", err)
	}
	ended, end := context.WithCancel(context.Background())
	end()
	if _, err := onConfig(ended, func() (int, error) { t.Error("read after the time limit"); return 0, nil }); err == nil {
		t.Error("the time limit is checked before each file")
	}
}
