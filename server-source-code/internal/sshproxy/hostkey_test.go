package sshproxy

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func testPublicKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("new signer: %v", err)
	}
	return signer.PublicKey()
}

const testHostID = "6f1c2d3e-0000-4000-8000-000000000001"

func check(t *testing.T, path, hostID, addr string, port int, key ssh.PublicKey) error {
	t.Helper()
	cb, err := HostKeyCallback(path, hostID, port, nil)
	if err != nil {
		t.Fatalf("build callback: %v", err)
	}
	return cb(net.JoinHostPort(addr, strconv.Itoa(port)), &net.TCPAddr{IP: net.ParseIP(addr), Port: port}, key)
}

func legacyFile(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "known_hosts")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPinFollowsTheHost(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "sub", "known_hosts")
	first, second := testPublicKey(t), testPublicKey(t)

	if err := check(t, path, testHostID, "192.0.2.10", 22, first); err != nil {
		t.Fatalf("first use: %v", err)
	}
	if err := check(t, path, testHostID, "192.0.2.99", 22, first); err != nil {
		t.Fatalf("same key at a new address: %v", err)
	}
	err := check(t, path, testHostID, "192.0.2.99", 22, second)
	var changed *HostKeyChangedError
	if !errors.As(err, &changed) {
		t.Fatalf("another key at a new address: got %v, want HostKeyChangedError", err)
	}
	for _, want := range []string{ssh.FingerprintSHA256(first), ssh.FingerprintSHA256(second), testHostID} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the message does not name %s: %s", want, err)
		}
	}
	if err := check(t, path, "another-host", "192.0.2.10", 22, second); err != nil {
		t.Fatalf("another host at a reused address: %v", err)
	}
	if err := check(t, path, testHostID, "192.0.2.10", 2222, second); err != nil {
		t.Fatalf("another port has its own pin: %v", err)
	}
	if err := check(t, path, testHostID, "192.0.2.10", 2222, first); err == nil {
		t.Fatal("a changed key on another port was accepted")
	}
}

func TestPinIgnoresTheAddress(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "known_hosts")
	cb, err := HostKeyCallback(path, testHostID, 22, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := cb("evil,*.example\n* ssh-ed25519 AAAA:22", &net.TCPAddr{}, testPublicKey(t)); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "evil") || strings.Count(string(b), "\n") != 2 {
		t.Fatalf("the address reached the file: %q", b)
	}
	for _, id := range []string{"", "a b", "a,b", "a\nb", "*", "a.b"} {
		if _, err := HostKeyCallback(path, id, 22, nil); err == nil {
			t.Errorf("host ID %q was accepted", id)
		}
	}
}

func TestConcurrentFirstUsePinsOneKey(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "known_hosts")
	var accepted atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		key := testPublicKey(t)
		cb, err := HostKeyCallback(path, testHostID, 22, nil)
		if err != nil {
			t.Fatal(err)
		}
		wg.Go(func() {
			if cb("192.0.2.10:22", &net.TCPAddr{}, key) == nil {
				accepted.Add(1)
			}
		})
	}
	wg.Wait()
	if n := accepted.Load(); n != 1 {
		t.Fatalf("%d different keys were accepted on first use, want 1", n)
	}
}

func TestCarryOver(t *testing.T) {
	t.Parallel()
	web, alt, name := testPublicKey(t), testPublicKey(t), testPublicKey(t)
	path := legacyFile(t,
		knownhosts.Line([]string{"192.0.2.10"}, web),
		knownhosts.Line([]string{"[192.0.2.10]:2222"}, alt),
		knownhosts.Line([]string{knownhosts.HashHostname("db.example")}, name),
	)
	if _, err := HostKeyCallback(path, "web", 22, nil); !errors.Is(err, ErrPinsNotCarriedOver) {
		t.Fatalf("got %v, want ErrPinsNotCarriedOver", err)
	}
	hosts := []HostAddress{{ID: "web", Address: "192.0.2.10"}, {ID: "db", Address: "db.example"}, {ID: "none", Address: ""}, {ID: "new", Address: "192.0.2.77"}}
	if err := CarryOver(path, hosts); err != nil {
		t.Fatal(err)
	}
	other := testPublicKey(t)
	for _, tc := range []struct {
		id   string
		port int
		key  ssh.PublicKey
	}{{"web", 22, web}, {"web", 2222, alt}, {"db", 22, name}} {
		if err := check(t, path, tc.id, "198.51.100.1", tc.port, other); err == nil {
			t.Errorf("%s:%d: another key was accepted after the upgrade", tc.id, tc.port)
		}
		if err := check(t, path, tc.id, "198.51.100.1", tc.port, tc.key); err != nil {
			t.Errorf("%s:%d: the carried key was refused: %v", tc.id, tc.port, err)
		}
	}

	before, _ := os.ReadFile(path)
	if err := CarryOver(path, []HostAddress{{ID: "later", Address: "192.0.2.10"}}); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatal("the carry-over ran twice")
	}
	if err := check(t, path, "later", "192.0.2.10", 22, other); err != nil {
		t.Fatalf("a new host at a reused address got the old pin: %v", err)
	}
}

func TestCarryOverIsAllOrNothing(t *testing.T) {
	key := testPublicKey(t)
	line := knownhosts.Line([]string{"192.0.2.10"}, key)
	hosts := []HostAddress{{ID: "web", Address: "192.0.2.10"}}
	path := legacyFile(t, line)
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	untouched := func(what string) {
		t.Helper()
		if b, _ := os.ReadFile(path); string(b) != line+"\n" || !NeedsCarryOver(path) {
			t.Fatalf("%s: the file changed: %q", what, b)
		}
		if _, err := HostKeyCallback(path, "web", 22, nil); !errors.Is(err, ErrPinsNotCarriedOver) {
			t.Fatalf("%s: got %v, want ErrPinsNotCarriedOver", what, err)
		}
	}

	prev := writePins
	defer func() { writePins = prev }()
	writePins = func(f *os.File, b []byte) error {
		_, _ = f.Write(b[:strings.Index(string(b), pinsMarker)+len(pinsMarker)+1])
		return errors.New("no space left on device")
	}
	if err := CarryOver(path, hosts); err == nil {
		t.Fatal("a short write was reported as done")
	}
	untouched("short write")
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".known_hosts-*")); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
	writePins = prev

	if os.Geteuid() != 0 {
		if err := os.Chmod(filepath.Dir(path), 0o500); err != nil {
			t.Fatal(err)
		}
		err := CarryOver(path, hosts)
		_ = os.Chmod(filepath.Dir(path), 0o700)
		if err == nil || !strings.Contains(err.Error(), "must be writable") {
			t.Fatalf("folder not writable: %v", err)
		}
		untouched("folder not writable")
	}

	if err := CarryOver(path, hosts); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o640 {
		t.Fatalf("mode %v, %v", st.Mode(), err)
	}
	if err := check(t, path, "web", "192.0.2.10", 22, testPublicKey(t)); err == nil {
		t.Fatal("another key was accepted")
	}
}

func TestCertificateStillNeedsAnAuthority(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "known_hosts")
	cert := &ssh.Certificate{Key: testPublicKey(t), CertType: ssh.HostCert, SignatureKey: testPublicKey(t), ValidBefore: ssh.CertTimeInfinity}
	if err := check(t, path, testHostID, "192.0.2.10", 22, cert); err == nil {
		t.Fatal("a certificate from an unknown authority was accepted")
	}
}

func TestDefaultKnownHostsPathHonoursOverride(t *testing.T) {
	want := filepath.Join(t.TempDir(), "custom_known_hosts")
	t.Setenv("PATCHMON_SSH_KNOWN_HOSTS", want)
	if got := DefaultKnownHostsPath(); got != want {
		t.Fatalf("DefaultKnownHostsPath() = %q, want %q", got, want)
	}
}

func TestKnownHostsPathPerContext(t *testing.T) {
	base := filepath.Join(t.TempDir(), "known_hosts")
	t.Setenv("PATCHMON_SSH_KNOWN_HOSTS", base)

	if got := KnownHostsPath(""); got != base {
		t.Fatalf("KnownHostsPath(\"\") = %q, want base %q", got, base)
	}

	a := KnownHostsPath("ctx1.patchmon.cloud")
	b := KnownHostsPath("ctx2.patchmon.cloud")
	if a == b {
		t.Fatalf("expected distinct per-context paths, both = %q", a)
	}
	if a == base || b == base {
		t.Fatalf("per-context path collided with base: a=%q b=%q base=%q", a, b, base)
	}
	if filepath.Dir(a) != filepath.Dir(base) {
		t.Fatalf("per-context file should sit beside base: dir(a)=%q dir(base)=%q", filepath.Dir(a), filepath.Dir(base))
	}

	// A traversal attempt in the context key must not escape the base directory.
	evil := KnownHostsPath("../../etc/evil")
	if filepath.Dir(evil) != filepath.Dir(base) {
		t.Fatalf("sanitised context key escaped base dir: %q", evil)
	}
}
