package sshproxy

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

var pinMu sync.Mutex

// pinsMarker is the first line of a file whose pins are stored by host ID. A file without it
// still holds pins stored by address, which CarryOver converts once.
const pinsMarker = "# patchmon: pins are stored by host ID"

const pinNameSuffix = ".patchmon-host"

// ErrPinsNotCarriedOver means the file still holds only pins stored by address.
var ErrPinsNotCarriedOver = errors.New("saved SSH host keys have not been carried over yet")

var hostIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// HostKeyChangedError reports a host whose key differs from the pinned one.
type HostKeyChangedError struct {
	PinName  string
	Got      string
	Expected []string
}

func (e *HostKeyChangedError) Error() string {
	return fmt.Sprintf("host key verification failed: this host's SSH key has changed (possible man-in-the-middle). "+
		"Saved key: %s. Key offered now: %s. If the host was rebuilt or its SSH keys were replaced, ask the PatchMon "+
		"server administrator to remove the saved key named %s, then connect again. Otherwise do not connect",
		strings.Join(e.Expected, ", "), e.Got, e.PinName)
}

func pinName(hostID string, port int) (string, error) {
	if !hostIDRe.MatchString(hostID) {
		return "", errors.New("host ID cannot name a pinned key")
	}
	return knownhosts.Normalize(net.JoinHostPort(hostID+pinNameSuffix, strconv.Itoa(port))), nil
}

// HostKeyCallback returns a trust-on-first-use callback for one host and port, backed by
// knownHostsPath. The pin belongs to the host's ID, so it follows the host when its address
// changes. An unknown host is pinned and accepted; a key that differs from the pin is rejected.
// Certificates are checked against the file's @cert-authority lines by address.
func HostKeyCallback(knownHostsPath, hostID string, port int, log *slog.Logger) (ssh.HostKeyCallback, error) {
	name, err := pinName(hostID, port)
	if err != nil {
		return nil, err
	}
	if err := ensureKnownHostsFile(knownHostsPath); err != nil {
		return nil, err
	}
	if NeedsCarryOver(knownHostsPath) {
		return nil, ErrPinsNotCarriedOver
	}
	if _, err := knownhosts.New(knownHostsPath); err != nil {
		return nil, fmt.Errorf("load known_hosts %s: %w", knownHostsPath, err)
	}
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		pinMu.Lock()
		defer pinMu.Unlock()
		inner, err := knownhosts.New(knownHostsPath)
		if err != nil {
			return fmt.Errorf("load known_hosts: %w", err)
		}
		if _, ok := key.(*ssh.Certificate); ok {
			return inner(hostname, remote, key)
		}
		err = inner(net.JoinHostPort(hostID+pinNameSuffix, strconv.Itoa(port)), remote, key)
		if err == nil {
			return nil
		}
		var keyErr *knownhosts.KeyError
		if !errors.As(err, &keyErr) {
			return fmt.Errorf("host key verification failed: %w", err)
		}
		if len(keyErr.Want) == 0 {
			if err := appendLines(knownHostsPath, knownhosts.Line([]string{name}, key)); err != nil {
				return fmt.Errorf("pin host key: %w", err)
			}
			if log != nil {
				log.Info("SSH: pinned new host key (trust on first use)", "host_id", hostID, "port", port, "fingerprint", ssh.FingerprintSHA256(key))
			}
			return nil
		}
		changed := &HostKeyChangedError{PinName: name, Got: ssh.FingerprintSHA256(key)}
		for _, k := range keyErr.Want {
			changed.Expected = append(changed.Expected, ssh.FingerprintSHA256(k.Key))
		}
		if log != nil {
			log.Warn("SSH: host key verification failed", "host_id", hostID, "port", port, "expected", changed.Expected, "got", changed.Got)
		}
		return changed
	}, nil
}

// HostAddress is the address a host was dialled at while pins were stored by address.
type HostAddress struct {
	ID      string
	Address string
}

// NeedsCarryOver reports whether path holds pins from before they were stored by host ID.
func NeedsCarryOver(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return !errors.Is(err, os.ErrNotExist)
	}
	return len(bytes.TrimSpace(b)) > 0 && !bytes.Contains(b, []byte(pinsMarker))
}

// CarryOver copies each pin stored by address to the ID of the host at that address. The old lines
// stay, so an earlier release still works with the file. It runs once per file.
func CarryOver(path string, hosts []HostAddress) error {
	pinMu.Lock()
	defer pinMu.Unlock()
	if !NeedsCarryOver(path) {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	inner, err := knownhosts.New(path)
	if err != nil {
		return fmt.Errorf("load known_hosts %s: %w", path, err)
	}
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	probe, err := ssh.NewPublicKey(pub)
	if err != nil {
		return err
	}
	ports := pinnedPorts(b)
	lines := []string{pinsMarker}
	for _, h := range hosts {
		if strings.TrimSpace(h.Address) == "" {
			continue
		}
		for _, port := range ports {
			name, err := pinName(h.ID, port)
			if err != nil {
				break
			}
			var known *knownhosts.KeyError
			if !errors.As(inner(net.JoinHostPort(h.Address, strconv.Itoa(port)), &net.TCPAddr{}, probe), &known) {
				continue
			}
			for _, k := range known.Want {
				lines = append(lines, knownhosts.Line([]string{name}, k.Key))
			}
		}
	}
	if b[len(b)-1] != '\n' {
		b = append(b, '\n')
	}
	return replaceFile(path, append(b, strings.Join(lines, "\n")+"\n"...))
}

// writePins is a var so a test can stop a write half way.
var writePins = func(f *os.File, b []byte) error {
	_, err := f.Write(b)
	return err
}

// replaceFile swaps in the new content in one step: a file that held the marker but not every pin
// would make a changed key look like a first use.
func replaceFile(path string, content []byte) error {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	st, err := os.Stat(real)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(real), ".known_hosts-*")
	if err != nil {
		return fmt.Errorf("the folder of the known_hosts file must be writable: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	err = tmp.Chmod(st.Mode().Perm())
	if err == nil && keepOwner(tmp, st) != nil {
		err = errors.Join(checkWritable(real), tmp.Chmod(st.Mode().Perm()&^0o022|0o600))
	}
	if err == nil {
		err = writePins(tmp, content)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return fmt.Errorf("write known_hosts: %w", err)
	}
	if err := os.Rename(tmp.Name(), real); err != nil {
		return fmt.Errorf("replace known_hosts, which cannot be mounted as a single file: %w", err)
	}
	if d, err := os.Open(filepath.Dir(real)); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

func checkWritable(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	return f.Close()
}

var pinnedPortRe = regexp.MustCompile(`\]:(\d{1,5})\b`)

func pinnedPorts(file []byte) []int {
	ports := []int{22}
	for _, m := range pinnedPortRe.FindAllSubmatch(file, -1) {
		if p, err := strconv.Atoi(string(m[1])); err == nil && p > 0 && p <= 65535 && !slices.Contains(ports, p) {
			ports = append(ports, p)
		}
	}
	return ports
}

func ensureKnownHostsFile(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create known_hosts dir: %w", err)
	}
	pinMu.Lock()
	defer pinMu.Unlock()
	if st, err := os.Stat(path); err == nil && st.Size() > 0 {
		return nil
	}
	if err := appendLines(path, pinsMarker); err != nil {
		return fmt.Errorf("create known_hosts file: %w", err)
	}
	return nil
}

func appendLines(path string, lines ...string) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// DefaultKnownHostsPath resolves the base PatchMon-managed known_hosts path. It
// honours PATCHMON_SSH_KNOWN_HOSTS when set, otherwise it uses the first
// writable location among the working directory and the OS temp directory. The
// stock container mounts no volume for these, so pinned keys do not survive
// container recreation unless the override points at a mounted path.
func DefaultKnownHostsPath() string {
	if p := strings.TrimSpace(os.Getenv("PATCHMON_SSH_KNOWN_HOSTS")); p != "" {
		return p
	}
	bases := []string{}
	if wd, err := os.Getwd(); err == nil && wd != "" {
		bases = append(bases, wd)
	}
	bases = append(bases, os.TempDir())
	for _, base := range bases {
		dir := filepath.Join(base, "patchmon-ssh")
		if err := os.MkdirAll(dir, 0o700); err == nil {
			return filepath.Join(dir, "known_hosts")
		}
	}
	return filepath.Join(os.TempDir(), "patchmon_known_hosts")
}

// KnownHostsPath returns the managed known_hosts path for a context. One shared
// process serves every context, so an empty contextKey (single-context) uses
// the base file while each context gets its own sibling file.
func KnownHostsPath(contextKey string) string {
	base := DefaultKnownHostsPath()
	if contextKey == "" {
		return base
	}
	return filepath.Join(filepath.Dir(base), "known_hosts_"+sanitizeContextKey(contextKey))
}

func sanitizeContextKey(key string) string {
	var b strings.Builder
	for _, r := range key {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.TrimLeft(b.String(), ".")
	if out == "" {
		return "ctx"
	}
	return out
}
