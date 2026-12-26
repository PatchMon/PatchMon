package handler

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/netguard"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/sshproxy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/gorilla/websocket"
)

func directConnect(t *testing.T, host *models.Host, port int) (string, string) {
	t.Helper()
	return directConnectIn(context.Background(), t, host, port)
}

func directConnectIn(ctx context.Context, t *testing.T, host *models.Host, port int) (string, string) {
	t.Helper()
	h := &SshTerminalWSHandler{log: slog.New(slog.NewTextHandler(io.Discard, nil)), pongWait: sshTerminalPongWait, pingPeriod: sshTerminalPingPeriod}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		h.handleConnection(ctx, conn, host, &models.User{}, "")
	}))
	defer srv.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.Close() }()
	if err := ws.WriteJSON(map[string]any{"type": "connect", "username": "u", "password": "pw", "port": port}); err != nil {
		t.Fatal(err)
	}
	_ = ws.SetReadDeadline(time.Now().Add(10 * time.Second))
	var m struct{ Type, Message string }
	if err := ws.ReadJSON(&m); err != nil {
		t.Fatal(err)
	}
	return m.Type, m.Message
}

func TestDirectModePinFollowsTheHost(t *testing.T) {
	path := filepath.Join(t.TempDir(), "known_hosts")
	t.Setenv("PATCHMON_SSH_KNOWN_HOSTS", path)
	port := startTestSSHServer(t, make(chan ptySize, 8))
	first, second := "127.0.0.1", "localhost"

	if typ, msg := directConnect(t, &models.Host{ID: "host-1", IP: &first}, port); typ != "connected" {
		t.Fatalf("first use: %s %s", typ, msg)
	}
	if typ, msg := directConnect(t, &models.Host{ID: "host-1", IP: &second}, port); typ != "connected" {
		t.Fatalf("same key at a new address: %s %s", typ, msg)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(b), "ssh-") + strings.Count(string(b), "ecdsa-"); n != 1 {
		t.Fatalf("%d pins after an address change, want 1: %s", n, b)
	}

	other := startTestSSHServer(t, make(chan ptySize, 8))
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(string(b), strconv.Itoa(port), strconv.Itoa(other))), 0o600); err != nil {
		t.Fatal(err)
	}
	if typ, msg := directConnect(t, &models.Host{ID: "host-1", IP: &second}, other); typ != "error" || !strings.Contains(msg, "SSH key has changed") {
		t.Fatalf("another key at a new address: %s %s", typ, msg)
	}
}

func TestDirectModeRefusesPrivateAddressesWhenSet(t *testing.T) {
	t.Setenv("PATCHMON_SSH_KNOWN_HOSTS", filepath.Join(t.TempDir(), "known_hosts"))
	port := startTestSSHServer(t, make(chan ptySize, 8))
	netguard.SetBlockPrivate(true)
	defer netguard.SetBlockPrivate(false)
	ip := "127.0.0.1"
	if typ, msg := directConnect(t, &models.Host{ID: "host-1", IP: &ip}, port); typ != "error" || !strings.Contains(msg, "Use proxy mode") {
		t.Fatalf("got %s %s", typ, msg)
	}
}

func TestDirectModeDoesNotNameTheKeyFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write a read-only file")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "known_hosts")
	t.Setenv("PATCHMON_SSH_KNOWN_HOSTS", path)
	if err := os.WriteFile(path, []byte("# patchmon: pins are stored by host ID\n"), 0o400); err != nil {
		t.Fatal(err)
	}
	ip := "127.0.0.1"
	if typ, msg := directConnect(t, &models.Host{ID: "host-1", IP: &ip}, startTestSSHServer(t, make(chan ptySize, 8))); typ != "error" || msg != sshKeyFileMessage {
		t.Fatalf("got %s %q", typ, msg)
	}
}

func TestCarryOverHostKeysReadsTheHostList(t *testing.T) {
	path := filepath.Join(t.TempDir(), "known_hosts")
	t.Setenv("PATCHMON_SSH_KNOWN_HOSTS", path)
	const line = "192.0.2.10 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8g\n"
	if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	d := pgtest.OpenEmpty(t)
	hosts := store.NewHostsStore(d)
	var id string
	if err := d.RawQueryRow(context.Background(), `INSERT INTO hosts (id, friendly_name, api_id, api_key, ip, os_type, os_version, updated_at) VALUES ('host-9', 'h', 'api-9', 'k', '192.0.2.10', 'linux', '1', now()) RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	CarryOverHostKeys(context.Background(), hosts, "", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if sshproxy.NeedsCarryOver(path) {
		t.Fatal("the saved keys were not carried over")
	}
	b, _ := os.ReadFile(path)
	if !strings.HasPrefix(string(b), line) || !strings.Contains(string(b), "host-9.patchmon-host ssh-ed25519") {
		t.Fatalf("file: %s", b)
	}
}

func TestDirectModeSaysTheSameForAnythingThatIsNotSSH(t *testing.T) {
	t.Setenv("PATCHMON_SSH_KNOWN_HOSTS", filepath.Join(t.TempDir(), "known_hosts"))
	banner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = banner.Close() }()
	go func() {
		for {
			c, err := banner.Accept()
			if err != nil {
				return
			}
			_, _ = c.Write([]byte("220 secret-banner\r\n"))
			_ = c.Close()
		}
	}()
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = closed.Close()
	ip := "127.0.0.1"
	for name, ln := range map[string]net.Listener{"closed": closed, "not ssh": banner} {
		if typ, msg := directConnect(t, &models.Host{ID: "host-1", IP: &ip}, ln.Addr().(*net.TCPAddr).Port); typ != "error" || msg != sshUnreachableMessage {
			t.Errorf("%s: %s %q", name, typ, msg)
		}
	}
	metadata := "169.254.169.254"
	if typ, msg := directConnect(t, &models.Host{ID: "host-1", IP: &metadata}, 80); typ != "error" || msg != sshBlockedMessage {
		t.Errorf("metadata: %s %q", typ, msg)
	}
	if got := directSSHMessage(errors.New("ssh: handshake failed: ssh: unable to authenticate, attempted methods [none password]")); !strings.Contains(got, "unable to authenticate") {
		t.Errorf("a refused sign-in must say so: %q", got)
	}
}
