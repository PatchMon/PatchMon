// Package pve is the Proxmox VE driver. It uses pvesh and reads /etc/pve, both of which need root.
package pve

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"patchmon-agent/internal/hypervisor"
)

const (
	platform     = "proxmox"
	platformName = "Proxmox VE"
	idLabel      = "VMID"

	configRoot    = "/etc/pve"
	maxConfigFile = 1 << 20

	configTimeout = 10 * time.Second

	maxLabel = 100
	maxName  = 255
)

var errConfigTimeout = errors.New("reading /etc/pve took too long")

var (
	externalIDPattern = regexp.MustCompile(`^[1-9][0-9]{2,8}$`)
	nodeNamePattern   = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
)

// Driver talks to the Proxmox VE installed on this host.
type Driver struct {
	root string
	run  func(ctx context.Context, limit int, argv ...string) ([]byte, error)
	task func(argv ...string) (string, error)
	poll time.Duration
	now  func() time.Time

	cgroups        string
	thawPatience   time.Duration
	maxUsedPercent int
}

var _ hypervisor.Provider = (*Driver)(nil)

// New returns the driver for this host. It takes no snapshot on a storage used to maxUsedPercent or more.
func New(maxUsedPercent int) *Driver {
	return &Driver{root: configRoot, run: run, task: runTask, poll: 2 * time.Second, now: time.Now, cgroups: "/sys/fs/cgroup", thawPatience: thawPatience, maxUsedPercent: maxUsedPercent}
}

// Installed reports whether this host runs Proxmox VE. It needs no privileges and never touches /etc/pve,
// a FUSE mount that can hang.
func Installed() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	bin, err := os.Stat(pveshPath)
	return err == nil && bin.Mode().IsRegular()
}

func (d *Driver) get(ctx context.Context, into any, path string, options ...string) error {
	return d.pvesh(ctx, "get", into, path, options...)
}

func (d *Driver) pvesh(ctx context.Context, verb string, into any, path string, options ...string) error {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	argv := append([]string{pveshPath, verb, path}, options...)
	out, err := d.run(ctx, maxOutput, append(argv, "--output-format", "json")...)
	if err != nil {
		return fmt.Errorf("reading %s from Proxmox: %w", path, err)
	}
	if err := json.Unmarshal(out, into); err != nil {
		return fmt.Errorf("decoding %s from Proxmox: %w", path, err)
	}
	return nil
}

// scalar accepts a JSON string, number or boolean: pvesh prints numbers and flags as either.
type scalar string

func (s *scalar) UnmarshalJSON(b []byte) error {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	switch v := v.(type) {
	case nil:
		*s = ""
	case string:
		*s = scalar(v)
	case bool:
		*s = "0"
		if v {
			*s = "1"
		}
	case float64:
		*s = scalar(strconv.FormatFloat(v, 'f', -1, 64))
	default:
		return errors.New("expected a single value")
	}
	return nil
}

type clusterEntry struct {
	Type  string `json:"type"`
	Name  scalar `json:"name"`
	Local scalar `json:"local"`
	// Quorate is set on the cluster entry only.
	Quorate scalar `json:"quorate"`
}

func (d *Driver) node(ctx context.Context) (name, cluster string, err error) {
	var entries []clusterEntry
	if err := d.get(ctx, &entries, "/cluster/status"); err != nil {
		return "", "", err
	}
	for _, e := range entries {
		switch {
		case e.Type == "cluster":
			if e.Quorate != "1" {
				return "", "", errors.New("the Proxmox cluster has no quorum")
			}
			cluster = label(string(e.Name), maxLabel)
		case e.Type == "node" && e.Local == "1":
			name = string(e.Name)
		}
	}
	if !nodeNamePattern.MatchString(name) {
		return "", "", errors.New("proxmox did not name this node")
	}
	return name, cluster, nil
}

// Describe implements hypervisor.Provider.
func (d *Driver) Describe(ctx context.Context) (hypervisor.Description, error) {
	var version struct {
		Version scalar `json:"version"`
	}
	if err := d.get(ctx, &version, "/version"); err != nil {
		return hypervisor.Description{}, err
	}
	node, cluster, err := d.node(ctx)
	if err != nil {
		return hypervisor.Description{}, err
	}
	key, err := d.clusterKey(ctx)
	if err != nil {
		return hypervisor.Description{}, err
	}
	desc := hypervisor.Description{
		Platform:     platform,
		PlatformName: platformName,
		Version:      label(string(version.Version), maxLabel),
		IDLabel:      idLabel,
		ClusterKey:   key,
		NodeName:     node,
		Clustered:    cluster != "",
		Capabilities: hypervisor.Capabilities{List: true, Identify: true, Snapshot: cluster == "" || snapshotsOnClusters, Delete: true},
	}
	if cluster != "" {
		desc.ClusterName = &cluster
	}
	return desc, nil
}

// clusterKey prefers the CA, because the upgrade to Proxmox VE 9.3 adds a cluster-id and the key must stay the same.
func (d *Driver) clusterKey(ctx context.Context) (string, error) {
	ca, err := d.readFile(ctx, "pve-root-ca.pem")
	if err == nil {
		block, _ := pem.Decode(ca)
		if block == nil || block.Type != "CERTIFICATE" {
			return "", errors.New("pve-root-ca.pem holds no certificate")
		}
		sum := sha256.Sum256(block.Bytes)
		return "ca:" + hex.EncodeToString(sum[:]), nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	id, err := d.readFile(ctx, "cluster-id")
	if err != nil {
		return "", err
	}
	key := "id:" + strings.TrimSpace(string(id))
	if key == "id:" || !identifierPattern.MatchString(key) {
		return "", errors.New("cluster-id holds no usable ID")
	}
	return key, nil
}

// configReads admits one reader of /etc/pve at a time. A read that hangs cannot be cancelled: it keeps its
// place, so later reads fail at their time limit instead of piling up.
var configReads = make(chan struct{}, 1)

func onConfig[T any](ctx context.Context, read func() (T, error)) (T, error) {
	type result struct {
		value T
		err   error
	}
	var none T
	ctx, cancel := context.WithTimeout(ctx, configTimeout)
	defer cancel()
	if ctx.Err() != nil {
		return none, errConfigTimeout
	}
	select {
	case configReads <- struct{}{}:
	case <-ctx.Done():
		return none, errConfigTimeout
	}
	done := make(chan result, 1)
	go func() {
		defer func() { <-configReads }()
		v, err := read()
		done <- result{v, err}
	}()
	select {
	case r := <-done:
		return r.value, r.err
	case <-ctx.Done():
		return none, errConfigTimeout
	}
}

func (d *Driver) readFile(ctx context.Context, elem ...string) ([]byte, error) {
	path := filepath.Join(append([]string{d.root}, elem...)...)
	return onConfig(ctx, func() ([]byte, error) { return readConfigFile(path) })
}

func readConfigFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxConfigFile+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxConfigFile {
		return nil, fmt.Errorf("%s is too large", path)
	}
	return data, nil
}

type resource struct {
	Type   string `json:"type"`
	Node   scalar `json:"node"`
	VMID   scalar `json:"vmid"`
	Name   scalar `json:"name"`
	Status scalar `json:"status"`
}

var guestTypes = map[string]struct{ kind, dir, nameKey, fallback string }{
	"qemu": {hypervisor.KindVM, "qemu-server", "name", "VM "},
	"lxc":  {hypervisor.KindContainer, "lxc", "hostname", "CT "},
}

// List implements hypervisor.Provider.
func (d *Driver) List(ctx context.Context, withStorage bool) ([]hypervisor.Guest, error) {
	node, _, err := d.node(ctx)
	if err != nil {
		return nil, err
	}
	var storages map[string]storageState
	var protected map[string]bool
	tooOld := false
	if withStorage {
		if tooOld, err = d.tooOldForSnapshots(ctx); err != nil {
			return nil, err
		}
		if storages, err = d.storages(ctx, node); err != nil {
			return nil, err
		}
		if protected, err = d.protected(ctx); err != nil {
			return nil, err
		}
	}
	var resources []resource
	if err := d.get(ctx, &resources, "/cluster/resources", "--type", "vm"); err != nil {
		return nil, err
	}
	guests := []hypervisor.Guest{}
	for _, r := range resources {
		t, known := guestTypes[r.Type]
		id := string(r.VMID)
		if !known || string(r.Node) != node || !externalIDPattern.MatchString(id) {
			continue
		}
		data, err := d.readFile(ctx, "nodes", node, t.dir, id+".conf")
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("reading the configuration of guest %s: %w", id, err)
		}
		conf := parseConfig(data)
		if conf.template() {
			continue
		}
		g := hypervisor.Guest{
			ExternalID:  id,
			Kind:        t.kind,
			State:       guestState(string(r.Status)),
			PlatformUID: conf.platformUID(),
			MACs:        conf.macs(t.kind == hypervisor.KindVM),
		}
		for _, name := range []string{conf[t.nameKey], string(r.Name), t.fallback + id} {
			if g.Name = label(name, maxName); g.Name != "" {
				break
			}
		}
		if t.kind == hypervisor.KindVM {
			g.HardwareUUID = conf.hardwareUUID()
		}
		if withStorage {
			s := support(t.kind, conf, rawMounts(data), storages)
			if protected[id] {
				code := hypervisor.CodeGuestProtected
				s.Supported, s.Reason = false, &code
			}
			if tooOld {
				code := hypervisor.CodeHypervisorTooOld
				s.Supported, s.Reason = false, &code
			}
			g.Snapshot = &s
		}
		guests = append(guests, g)
	}
	// Without this check a /etc/pve that is not mounted would read as a node with no guests left.
	info, err := onConfig(ctx, func() (os.FileInfo, error) { return os.Stat(filepath.Join(d.root, "nodes", node)) })
	if err != nil || !info.IsDir() {
		return nil, errors.New("the Proxmox configuration in /etc/pve is not available")
	}
	slices.SortFunc(guests, func(a, b hypervisor.Guest) int {
		x, _ := strconv.Atoi(a.ExternalID)
		y, _ := strconv.Atoi(b.ExternalID)
		return x - y
	})
	return guests, nil
}

func guestState(status string) string {
	switch status {
	case "running":
		return hypervisor.StateRunning
	case "stopped":
		return hypervisor.StateStopped
	case "paused", "suspended", "prelaunch":
		return hypervisor.StatePaused
	}
	return hypervisor.StateUnknown
}

// label drops unprintable characters and invalid UTF-8, and cuts s to limit characters.
func label(s string, limit int) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == utf8.RuneError || !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s))
	if r := []rune(s); len(r) > limit {
		s = string(r[:limit])
	}
	return s
}
