package pve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"patchmon-agent/internal/hypervisor"
	"patchmon-agent/internal/logutil"
)

const (
	pctPath        = "/usr/sbin/pct"
	systemdRunPath = "/usr/bin/systemd-run"
	systemctlPath  = "/usr/bin/systemctl"

	proofPath        = "/etc/patchmon/guest-proof"
	windowsProofPath = `C:\ProgramData\PatchMon\guest-proof`
	maxSystemdOutput = 4096
	maxProofOutput   = 256
	proofTimeout     = 10 * time.Second

	runMarker = "patchmon-run: "

	// snapshotsOnClusters is turned off if the two-node test has not passed.
	snapshotsOnClusters = true

	// minSnapshotRelease is the oldest Proxmox VE on which snapshots have been tested.
	minSnapshotRelease = "9.1"
)

// taskUnit holds the pvesh that creates or deletes a snapshot. Outside the helper's own cgroup it
// survives a helper that is stopped or killed, which would otherwise leave the guest locked or frozen,
// and its fixed name admits one task per node.
const taskUnit = "patchmon-guest-snapshot.scope"

// taskLimit is how long a task may run before it counts as hanging. Nothing stops it then either: that would leave
// the guest locked or frozen.
const taskLimit = 10 * time.Minute

// startLimit is how old a request may be when its task starts. The server asks for the outcome after 11 minutes.
const startLimit = 10 * time.Minute

var taskDescription = regexp.MustCompile(`^PatchMon snapshot task for guest ([1-9][0-9]{2,8}) started ([0-9TZ:-]{20})$`)

var (
	storageNamePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]{0,99}$`)
	vmDiskPattern      = regexp.MustCompile(`^(?:(?:ide|sata|scsi|virtio)[0-9]{1,2}|efidisk[0-9]|tpmstate[0-9])$`)
	mountPattern       = regexp.MustCompile(`^mp[0-9]{1,3}$`)
	// countUnknownPattern is the answer of qemu-server before 9.1.5, which always reads a whole file.
	countUnknownPattern = regexp.MustCompile(`count: property is not defined in schema`)
)

func hypervisorError(code, format string, args ...any) error {
	return hypervisor.Errorf(code, format, args...)
}

type guest struct {
	node      string
	clustered bool
	path      string
	kind      string
	id        string
	conf      guestConfig
	rawMounts int
	want      hypervisor.Identity
}

// guest finds the requested guest on this node and requires its live identity to match the request.
func (d *Driver) guest(ctx context.Context, want hypervisor.Identity) (*guest, error) {
	if !externalIDPattern.MatchString(want.ExternalID) {
		return nil, hypervisorError(hypervisor.CodeIdentityChanged, "invalid guest ID")
	}
	apiType := "qemu"
	if want.Kind == hypervisor.KindContainer {
		apiType = "lxc"
	}
	node, cluster, err := d.node(ctx)
	if err != nil {
		return nil, err
	}
	g := &guest{want: want, node: node, clustered: cluster != "", kind: want.Kind, id: want.ExternalID, path: "/nodes/" + node + "/" + apiType + "/" + want.ExternalID}
	file := filepath.Join(d.root, "nodes", node, guestTypes[apiType].dir, want.ExternalID+".conf")
	if _, err := onConfig(ctx, func() (os.FileInfo, error) { return os.Lstat(file) }); errors.Is(err, fs.ErrNotExist) {
		return nil, hypervisorError(hypervisor.CodeGuestGone, "guest %s is not on this node", want.ExternalID)
	} else if err != nil {
		return nil, err
	}
	if err := d.loadConfig(ctx, g); err != nil {
		return nil, err
	}
	return g, g.confirmIdentity()
}

func (g *guest) canFreeze() bool { return g.kind != hypervisor.KindVM || !g.conf.agentOff() }

func (g *guest) confirmIdentity() error {
	if why := identityMismatch(g.conf, g.want); why != "" {
		return hypervisorError(hypervisor.CodeIdentityChanged, "guest %s is not the expected one: %s", g.id, why)
	}
	return nil
}

// snapshotGuest is guest for work on an existing snapshot. A guest that is not here may have taken its
// snapshot to another node, which is not the same as a snapshot that is gone.
func (d *Driver) snapshotGuest(ctx context.Context, want hypervisor.Identity) (*guest, error) {
	g, err := d.guest(ctx, want)
	if hypervisor.CodeOf(err, "") == hypervisor.CodeGuestGone {
		return nil, hypervisorError(hypervisor.CodeGuestNotHere, "guest %s is not on this node", want.ExternalID)
	}
	return g, err
}

// loadConfig reads the running configuration; without --current pvesh shows changes that are only pending.
func (d *Driver) loadConfig(ctx context.Context, g *guest) error {
	var raw map[string]json.RawMessage
	if err := d.get(ctx, &raw, g.path+"/config", "--current", "1"); err != nil {
		return err
	}
	if len(raw) == 0 {
		return errors.New("proxmox returned an empty configuration")
	}
	g.conf = guestConfig{}
	g.rawMounts = 0
	for k, v := range raw {
		if k == "lxc" {
			var entries [][]string
			if err := json.Unmarshal(v, &entries); err != nil {
				return fmt.Errorf("decoding the container's raw settings: %w", err)
			}
			for _, e := range entries {
				if len(e) == 2 && e[0] == "lxc.mount.entry" && hostDirectory(e[1]) {
					g.rawMounts++
				}
			}
			continue
		}
		if !wantedKeyPattern.MatchString(k) {
			continue
		}
		var s scalar
		if err := json.Unmarshal(v, &s); err != nil {
			return fmt.Errorf("decoding setting %s: %w", k, err)
		}
		g.conf[k] = string(s)
	}
	return nil
}

func hostDirectory(entry string) bool {
	source, _, _ := strings.Cut(strings.TrimSpace(entry), " ")
	if !strings.HasPrefix(source, "/") {
		return false
	}
	for _, p := range []string{"/dev/", "/proc/", "/sys/"} {
		if strings.HasPrefix(source+"/", p) {
			return false
		}
	}
	return true
}

// identity is want with what the live guest says of itself.
func (c guestConfig) identity(want hypervisor.Identity) hypervisor.Identity {
	want.PlatformUID, want.HardwareUUID, want.MACs = "", "", c.macs(false)
	if uid := c.platformUID(); uid != nil {
		want.PlatformUID = *uid
	}
	if uuid := c.hardwareUUID(); uuid != nil {
		want.HardwareUUID = *uuid
	}
	return want
}

func identityMismatch(c guestConfig, want hypervisor.Identity) string {
	if uid := c.platformUID(); uid != nil && want.PlatformUID != "" && *uid != want.PlatformUID {
		return "its Proxmox uid differs"
	}
	if want.Kind == hypervisor.KindVM {
		if uuid := c.hardwareUUID(); uuid == nil || *uuid != want.HardwareUUID {
			return "its UUID differs"
		}
		return ""
	}
	for _, m := range c.macs(false) {
		if slices.Contains(want.MACs, m) {
			return ""
		}
	}
	return "it has none of the expected MAC addresses"
}

// disks returns the storages that hold the guest's disks, whether a disk is on no storage at all, and
// the number of host directories mounted into a container. Proxmox refuses to snapshot a container with a
// bind mount point, but not one with a raw lxc.mount.entry.
func disks(kind string, c guestConfig, rawMounts int) (storages []string, outside bool, mounts int) {
	mounts = rawMounts
	for k, v := range c {
		volume, _, _ := strings.Cut(v, ",")
		if kind == hypervisor.KindVM {
			if !vmDiskPattern.MatchString(k) || property(v, "media") == "cdrom" || volume == "none" {
				continue
			}
			volume = strings.TrimPrefix(volume, "file=")
		} else {
			if k != "rootfs" && !mountPattern.MatchString(k) {
				continue
			}
			volume = strings.TrimPrefix(volume, "volume=")
			if k != "rootfs" && strings.HasPrefix(volume, "/") {
				mounts++
				outside = true
				continue
			}
		}
		name, _, ok := strings.Cut(volume, ":")
		if !ok || !storageNamePattern.MatchString(name) {
			outside = true
			continue
		}
		if !slices.Contains(storages, name) {
			storages = append(storages, name)
		}
	}
	slices.Sort(storages)
	return storages, outside, mounts
}

type storageConfig struct {
	Storage  scalar `json:"storage"`
	Type     scalar `json:"type"`
	VG       scalar `json:"vgname"`
	ThinPool scalar `json:"thinpool"`
	Shared   scalar `json:"shared"`
}

type storageState struct {
	hypervisor.Storage
	usable bool
}

// storages reads the type and use of every storage on this node, with the metadata use of thin pools.
func (d *Driver) storages(ctx context.Context, node string) (map[string]storageState, error) {
	var configs []storageConfig
	if err := d.get(ctx, &configs, "/storage"); err != nil {
		return nil, err
	}
	var status []struct {
		Storage scalar  `json:"storage"`
		Active  scalar  `json:"active"`
		Total   float64 `json:"total"`
		Used    float64 `json:"used"`
	}
	if err := d.get(ctx, &status, "/nodes/"+node+"/storage"); err != nil {
		return nil, err
	}
	thin := map[string]int{}
	if slices.ContainsFunc(configs, func(c storageConfig) bool { return c.Type == "lvmthin" }) {
		var pools []struct {
			LV   scalar  `json:"lv"`
			VG   scalar  `json:"vg"`
			Size float64 `json:"metadata_size"`
			Used float64 `json:"metadata_used"`
		}
		if err := d.get(ctx, &pools, "/nodes/"+node+"/disks/lvmthin"); err != nil {
			return nil, err
		}
		for _, p := range pools {
			if p.Size > 0 {
				thin[string(p.VG+"/"+p.LV)] = percent(p.Used, p.Size)
			}
		}
	}
	out := map[string]storageState{}
	for _, c := range configs {
		s := storageState{Storage: hypervisor.Storage{Name: string(c.Storage), Type: string(c.Type)}}
		measured := false
		for _, st := range status {
			if st.Storage == c.Storage && st.Active == "1" && st.Total > 0 {
				s.UsedPercent, measured = percent(st.Used, st.Total), true
			}
		}
		switch c.Type {
		case "lvmthin":
			meta, ok := thin[string(c.VG+"/"+c.ThinPool)]
			if ok {
				s.MetadataPercent = &meta
			}
			s.usable = measured && ok && c.Shared != "1"
		case "zfspool":
			s.usable = measured && c.Shared != "1"
		}
		out[s.Name] = s
	}
	return out, nil
}

func percent(used, total float64) int {
	return int(min(max(used/total*100, 0), 100))
}

func support(kind string, c guestConfig, rawMounts int, all map[string]storageState) hypervisor.SnapshotSupport {
	names, outside, mounts := disks(kind, c, rawMounts)
	s := hypervisor.SnapshotSupport{UncoveredMounts: mounts, Storage: []hypervisor.Storage{}, Supported: !outside && len(names) > 0}
	for _, n := range names {
		st, ok := all[n]
		if !ok {
			st.Name = n
		}
		s.Storage = append(s.Storage, st.Storage)
		s.Supported = s.Supported && ok && st.usable
	}
	if !s.Supported {
		code := hypervisor.CodeStorageUnsupported
		s.Reason = &code
	}
	return s
}

func (d *Driver) tooFull(storage []hypervisor.Storage) bool {
	for _, s := range storage {
		if s.UsedPercent >= d.maxUsedPercent || s.MetadataPercent != nil && *s.MetadataPercent >= d.maxUsedPercent {
			return true
		}
	}
	return false
}

// protected returns the IDs of guests under high availability or replication.
func (d *Driver) protected(ctx context.Context) (map[string]bool, error) {
	var ha []struct {
		SID scalar `json:"sid"`
	}
	if err := d.get(ctx, &ha, "/cluster/ha/resources"); err != nil {
		return nil, err
	}
	var jobs []struct {
		Guest scalar `json:"guest"`
	}
	if err := d.get(ctx, &jobs, "/cluster/replication"); err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, r := range ha {
		_, id, _ := strings.Cut(string(r.SID), ":")
		out[id] = true
	}
	for _, j := range jobs {
		out[string(j.Guest)] = true
	}
	return out, nil
}

func (d *Driver) tooOldForSnapshots(ctx context.Context) (bool, error) {
	var version struct {
		Version scalar `json:"version"`
	}
	if err := d.get(ctx, &version, "/version"); err != nil {
		return false, err
	}
	return olderRelease(string(version.Version), minSnapshotRelease), nil
}

// olderRelease compares the first two numbers. A version it cannot read counts as older.
func olderRelease(version, than string) bool {
	numbers := func(v string) []int {
		var major, minor int
		if n, _ := fmt.Sscanf(v, "%d.%d", &major, &minor); n != 2 {
			return nil
		}
		return []int{major, minor}
	}
	return slices.Compare(numbers(version), numbers(than)) < 0
}

func (d *Driver) readiness(ctx context.Context, g *guest) (hypervisor.Readiness, error) {
	r := hypervisor.Readiness{Locked: g.conf["lock"] != "", Storage: []hypervisor.Storage{}, CanFreeze: g.canFreeze()}
	refuse := func(code string) (hypervisor.Readiness, error) {
		r.Code = &code
		return r, nil
	}
	tooOld, err := d.tooOldForSnapshots(ctx)
	if err != nil {
		return r, err
	}
	if tooOld {
		return refuse(hypervisor.CodeHypervisorTooOld)
	}
	if g.conf.template() || g.clustered && !snapshotsOnClusters {
		return refuse(hypervisor.CodeNotSupported)
	}
	if g.kind == hypervisor.KindContainer {
		// Without this answer nobody could tell after the snapshot whether the container was thawed.
		live, err := d.withFreezeState(ctx, g, "")
		if err != nil {
			return r, err
		}
		if live.freeze == freezeUnknown {
			return refuse(hypervisor.CodeNotSupported)
		}
	}
	all, err := d.storages(ctx, g.node)
	if err != nil {
		return r, err
	}
	s := support(g.kind, g.conf, g.rawMounts, all)
	r.Storage, r.UncoveredMounts = s.Storage, s.UncoveredMounts
	protected, err := d.protected(ctx)
	if err != nil {
		return r, err
	}
	if protected[g.id] {
		return refuse(hypervisor.CodeGuestProtected)
	}
	if !s.Supported {
		return refuse(*s.Reason)
	}
	var feature struct {
		Has scalar `json:"hasFeature"`
	}
	if err := d.get(ctx, &feature, g.path+"/feature", "--feature", "snapshot"); err != nil {
		return r, err
	}
	switch {
	case feature.Has != "1":
		return refuse(hypervisor.CodeStorageUnsupported)
	case d.tooFull(r.Storage):
		return refuse(hypervisor.CodeStorageTooFull)
	case r.Locked:
		return refuse(hypervisor.CodeGuestLocked)
	}
	r.Ready = true
	return r, nil
}

// Check implements hypervisor.Provider.
func (d *Driver) Check(ctx context.Context, want hypervisor.Identity) (hypervisor.Readiness, error) {
	g, err := d.guest(ctx, want)
	if err != nil {
		return hypervisor.Readiness{}, err
	}
	return d.readiness(ctx, g)
}

// ReadProof implements hypervisor.Provider.
func (d *Driver) ReadProof(ctx context.Context, want hypervisor.Identity) (string, error) {
	g, err := d.guest(ctx, want)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, proofTimeout)
	defer cancel()
	var content string
	if g.kind == hypervisor.KindContainer {
		out, err := d.run(ctx, maxProofOutput, pctPath, "exec", g.id, "--keep-env", "0", "--", "/bin/cat", proofPath)
		if err != nil {
			return "", hypervisorError(hypervisor.CodeProofFailed, "reading the proof from container %s: %v", g.id, err)
		}
		content = string(out)
	} else {
		file := proofPath
		if strings.HasPrefix(g.conf["ostype"], "w") {
			file = windowsProofPath
		}
		var res struct {
			Content string `json:"content"`
		}
		err := d.get(ctx, &res, g.path+"/agent/file-read", "--file", file, "--count", "256")
		if err != nil && countUnknownPattern.MatchString(err.Error()) {
			err = d.get(ctx, &res, g.path+"/agent/file-read", "--file", file)
		}
		if err != nil {
			return "", hypervisorError(hypervisor.CodeProofFailed, "reading the proof from VM %s: %v", g.id, err)
		}
		content = res.Content
	}
	content = strings.TrimSpace(content)
	if !hypervisor.ProofPattern.MatchString(content) {
		return "", hypervisorError(hypervisor.CodeProofFailed, "guest %s did not return a proof", g.id)
	}
	return content, nil
}

type snapshotEntry struct {
	Name        scalar `json:"name"`
	Description scalar `json:"description"`
	State       scalar `json:"snapstate"`
	Time        int64  `json:"snaptime"`
}

func (e *snapshotEntry) ofRun(runID string) bool {
	for line := range strings.Lines(string(e.Description)) {
		if strings.TrimRight(line, "\r\n") == runMarker+runID {
			return true
		}
	}
	return false
}

func (e *snapshotEntry) unfinished() bool {
	return e != nil && e.State != ""
}

func (e *snapshotEntry) takenAt() string {
	return time.Unix(e.Time, 0).UTC().Format(time.RFC3339)
}

func (d *Driver) snapshots(ctx context.Context, g *guest) ([]snapshotEntry, error) {
	var list []snapshotEntry
	if err := d.get(ctx, &list, g.path+"/snapshot"); err != nil {
		return nil, err
	}
	// Proxmox always lists the running state as "current", so an empty answer is not "no snapshots".
	if !slices.ContainsFunc(list, func(e snapshotEntry) bool { return e.Name == "current" }) {
		return nil, errors.New("proxmox returned an incomplete snapshot list")
	}
	return list, nil
}

func find(list []snapshotEntry, name string) *snapshotEntry {
	for i := range list {
		if string(list[i].Name) == name {
			return &list[i]
		}
	}
	return nil
}

// runState returns QEMU's own state, because Proxmox's "status" says running for a paused VM.
func (d *Driver) runState(ctx context.Context, g *guest) (string, error) {
	if g.kind != hypervisor.KindVM {
		return "", nil
	}
	var status struct {
		QMP scalar `json:"qmpstatus"`
	}
	if err := d.get(ctx, &status, g.path+"/status/current"); err != nil {
		return "", err
	}
	if status.QMP == "" {
		return "", errors.New("proxmox did not report the state of the VM")
	}
	return string(status.QMP), nil
}

// snapshotTask is the task that takes or removes a snapshot on this node. guest is empty when its scope does not say.
type snapshotTask struct {
	guest string
	since time.Time
}

// runs reports whether the task works on guest id. One that does not say whose it is counts for every guest.
func (t *snapshotTask) runs(id string) bool { return t != nil && (t.guest == id || t.guest == "") }

func (t *snapshotTask) hangs(now time.Time) bool {
	return t.guest != "" && now.Sub(t.since) > taskLimit
}

// TaskRunning reports whether a task that takes or removes a snapshot is running on this node.
func (d *Driver) TaskRunning(ctx context.Context) (bool, error) {
	t, err := d.runningTask(ctx)
	return t != nil, err
}

func (d *Driver) runningTask(ctx context.Context) (*snapshotTask, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	out, err := d.run(ctx, maxSystemdOutput, systemctlPath, "show", "--property=ActiveState,Description", taskUnit)
	if err != nil {
		return nil, err
	}
	unit := map[string]string{}
	for line := range strings.Lines(string(out)) {
		k, v, _ := strings.Cut(strings.TrimRight(line, "\n"), "=")
		unit[k] = v
	}
	switch unit["ActiveState"] {
	case "inactive", "failed":
		return nil, nil
	case "active", "activating", "deactivating", "reloading":
	default:
		return nil, errors.New("systemd did not report whether a snapshot task is running")
	}
	if m := taskDescription.FindStringSubmatch(unit["Description"]); m != nil {
		if since, err := time.Parse(time.RFC3339, m[2]); err == nil {
			return &snapshotTask{guest: m[1], since: since}, nil
		}
	}
	return &snapshotTask{}, nil
}

func (d *Driver) refuseWhileBusy(ctx context.Context) error {
	busy, err := d.TaskRunning(ctx)
	if err != nil {
		return err
	}
	if busy {
		return hypervisorError(hypervisor.CodeProviderBusy, "another snapshot task is running on this node")
	}
	return nil
}

type taskResult struct {
	output string
	err    error
}

// startTask runs pvesh in its own scope, which says for whom and since when, and never kills it. The returned channel
// gets its result.
func (d *Driver) startTask(id string, args ...string) <-chan taskResult {
	description := "PatchMon snapshot task for guest " + id + " started " + d.now().UTC().Format(time.RFC3339)
	argv := append([]string{systemdRunPath, "--scope", "--quiet", "--collect", "--unit=" + taskUnit, "--description=" + description, "--", pveshPath}, args...)
	done := make(chan taskResult, 1)
	go func() {
		out, err := d.task(append(argv, "--output-format", "json")...)
		done <- taskResult{output: out, err: err}
	}()
	return done
}

// settle waits until the task has ended and done is true of the guest, whatever pvesh's exit code was. It returns the
// task's output also when the task ended without success, or ended and Proxmox could not be read afterwards, and nil otherwise.
func (d *Driver) settle(ctx context.Context, g *guest, task <-chan taskResult, what, name string, done func(list []snapshotEntry) bool) (*string, error) {
	var res taskResult
	select {
	case <-ctx.Done():
		return nil, hypervisorError(hypervisor.CodeSnapshotTimeout, "%s did not finish in time and may still be running", what)
	case res = <-task:
	}
	var last error
	ended := false
	for {
		list, err := d.snapshots(ctx, g)
		if err == nil {
			err = d.loadConfig(ctx, g)
		}
		if err == nil && g.confirmIdentity() != nil {
			return nil, hypervisorError(hypervisor.CodeSnapshotFailed, "guest %s was replaced by another one during %s", g.id, what)
		}
		last = err
		if err == nil && g.conf["lock"] == "" {
			if done(list) {
				return &res.output, nil
			}
			why := strings.TrimSpace(logutil.Sanitize(res.output))
			if res.err != nil {
				why = res.err.Error() + ": " + why
			}
			return &res.output, hypervisorError(hypervisor.CodeSnapshotFailed, "%s failed: %s", what, why)
		}
		// Not guest_locked: the server takes that as a refusal before anything was done.
		if err == nil && ended && lockIsOurs(find(list, name), g.conf["lock"]) {
			return nil, hypervisorError(hypervisor.CodeSnapshotFailed, "%s was interrupted and left guest %s locked", what, g.id)
		}
		if !ended {
			t, err := d.runningTask(ctx)
			ended = err == nil && !t.runs(g.id)
		}
		select {
		case <-ctx.Done():
			var unread *string
			if last == nil {
				last = errors.New("the guest is still locked")
			} else if ended {
				unread = &res.output
			}
			return unread, hypervisorError(hypervisor.CodeSnapshotTimeout, "%s could not be confirmed: %v", what, last)
		case <-time.After(d.poll):
		}
	}
}

// CreateSnapshot implements hypervisor.Provider.
func (d *Driver) CreateSnapshot(ctx context.Context, want hypervisor.Identity, s hypervisor.Snapshot) (hypervisor.Ref, error) {
	began := d.now().Round(0)
	if err := s.Validate(true, false); err != nil {
		return hypervisor.Ref{}, hypervisorError(hypervisor.CodeSnapshotFailed, "%v", err)
	}
	if err := d.refuseWhileBusy(ctx); err != nil {
		return hypervisor.Ref{}, err
	}
	g, err := d.guest(ctx, want)
	if err != nil {
		return hypervisor.Ref{}, err
	}
	r, err := d.readiness(ctx, g)
	if err != nil {
		return hypervisor.Ref{}, err
	}
	if !r.Ready {
		return hypervisor.Ref{}, hypervisorError(*r.Code, "guest %s cannot be snapshotted: %s", g.id, *r.Code)
	}
	list, err := d.snapshots(ctx, g)
	if err != nil {
		return hypervisor.Ref{}, err
	}
	for _, e := range list {
		if hypervisor.SnapshotNamePattern.MatchString(string(e.Name)) {
			return hypervisor.Ref{}, hypervisorError(hypervisor.CodeSnapshotExists, "guest %s already has the PatchMon snapshot %s", g.id, e.Name)
		}
	}
	deleteAfter, err := time.Parse(time.RFC3339, s.DeleteAfter)
	if err != nil {
		return hypervisor.Ref{}, err
	}
	description := "Taken by PatchMon before patching.\n" + runMarker + s.RunID + "\nPatchMon removes it after " + deleteAfter.UTC().Format(time.RFC3339) + ". It is safe to delete."
	args := []string{"create", g.path + "/snapshot", "--snapname", s.Name, "--description", description}
	if g.kind == hypervisor.KindVM {
		args = append(args, "--vmstate", "0")
	}
	if err := d.loadConfig(ctx, g); err != nil {
		return hypervisor.Ref{}, err
	}
	if err := g.confirmIdentity(); err != nil {
		return hypervisor.Ref{}, err
	}
	// Wall time, because the clock behind ctx stands still while the node is suspended.
	if ctx.Err() != nil || d.now().Round(0).Sub(began) > startLimit {
		return hypervisor.Ref{}, hypervisorError(hypervisor.CodeSnapshotTimeout, "the time limit passed before the snapshot was started")
	}
	couldFreeze := g.canFreeze()
	var taken *snapshotEntry
	output, err := d.settle(ctx, g, d.startTask(g.id, args...), "the snapshot", s.Name, func(list []snapshotEntry) bool {
		taken = find(list, s.Name)
		return taken != nil && taken.State == "" && taken.Time > 0 && taken.ofRun(s.RunID)
	})
	// Also after a failure: Proxmox freezes and thaws the guest either way.
	if output != nil {
		if frozen := d.confirmThawed(ctx, g, *output, couldFreeze || g.canFreeze()); frozen != nil {
			return hypervisor.Ref{}, frozen
		}
	}
	if err != nil {
		return hypervisor.Ref{}, err
	}
	return hypervisor.Ref{Ref: s.Name, TakenAt: taken.takenAt(), Frozen: frozen(*output), UncoveredMounts: r.UncoveredMounts}, nil
}

// frozen reads Proxmox's task output: a freeze that fails is only a warning there.
func frozen(output string) bool {
	return strings.Contains(output, freezeLine) &&
		!strings.Contains(output, "unable to freeze guest fs") &&
		!strings.Contains(output, "freezing guest fs failed")
}

// SnapshotStatus implements hypervisor.Provider.
func (d *Driver) SnapshotStatus(ctx context.Context, want hypervisor.Identity, s hypervisor.Snapshot) (hypervisor.State, error) {
	if err := s.Validate(false, false); err != nil {
		return hypervisor.State{}, hypervisorError(hypervisor.CodeSnapshotFailed, "%v", err)
	}
	// Read before the list: a task that ends in between must not make a finished snapshot look failed.
	task, err := d.runningTask(ctx)
	if err != nil {
		return hypervisor.State{}, err
	}
	g, err := d.snapshotGuest(ctx, want)
	if err != nil {
		if task.runs(want.ExternalID) || !d.goneFromChangedGuest(ctx, g, err, s.Name) {
			return hypervisor.State{}, err
		}
		return d.statusOfChangedGuest(ctx, g, err)
	}
	var list []snapshotEntry
	var qemu string
	if err := together(
		func() (err error) { qemu, err = d.runState(ctx, g); return err },
		func() (err error) { list, err = d.snapshots(ctx, g); return err }); err != nil {
		return hypervisor.State{}, err
	}
	// A task that started during the reads is not one that was interrupted.
	if !task.runs(g.id) {
		if task, err = d.runningTask(ctx); err != nil {
			return hypervisor.State{}, err
		}
	}
	busy := task.runs(g.id)
	e := find(list, s.Name)
	if e != nil && !e.ofRun(s.RunID) {
		return hypervisor.State{}, hypervisorError(hypervisor.CodeNotOurSnapshot, "snapshot %s was not made by this run", s.Name)
	}
	var st hypervisor.State
	if busy {
		if task.hangs(d.now()) {
			since, problem := task.since.Format(time.RFC3339), hypervisor.CodeTaskHanging
			st.Problem, st.Since = &problem, &since
		}
	} else if err := d.lookAtGuest(ctx, g, e, qemu, &st); err != nil {
		return hypervisor.State{}, err
	}
	if !busy {
		canFreeze := g.canFreeze()
		st.CanFreeze = &canFreeze
	}
	if e == nil {
		st.State = hypervisor.SnapshotAbsent
		if busy {
			st.State = hypervisor.SnapshotCreating
		}
		return st, nil
	}
	taken := e.takenAt()
	st.TakenAt = &taken
	switch {
	case e.State == "" && g.conf["lock"] == "":
		st.State = hypervisor.SnapshotReady
	case e.State == "" || busy && e.State != "delete":
		st.State = hypervisor.SnapshotCreating
	case busy:
		st.State = hypervisor.SnapshotDeleting
	default:
		st.State = hypervisor.SnapshotFailed
	}
	return st, nil
}

func together(a, b func() error) error {
	var wg sync.WaitGroup
	var errA error
	wg.Go(func() { errA = a() })
	errB := b()
	wg.Wait()
	return errors.Join(errA, errB)
}

// lookAtGuest fills in what no task of ours is working on. A guest that another task holds is not even asked, because the
// question would go to the guest agent that may be freezing or thawing for that task.
func (d *Driver) lookAtGuest(ctx context.Context, g *guest, e *snapshotEntry, qemu string, st *hypervisor.State) error {
	if g.heldByAnother(e) {
		return nil
	}
	live, err := d.withFreezeState(ctx, g, qemu)
	if err != nil {
		return err
	}
	if leftBehind(e, g.conf["lock"], live) != "" {
		// A person's own snapshot that starts between two reads looks the same once, not twice.
		if err := d.loadConfig(ctx, g); err != nil {
			return err
		}
		if err := g.confirmIdentity(); err != nil {
			return err
		}
		if g.heldByAnother(e) {
			return nil
		}
		before := live.freeze
		if live.qemu, err = d.runState(ctx, g); err != nil {
			return err
		}
		if before == stateFrozen {
			if live, err = d.liveState(ctx, g); err != nil {
				return err
			}
		}
		if problem := leftBehind(e, g.conf["lock"], live); problem != "" {
			st.Problem = &problem
		}
	}
	if live.freeze != freezeUnknown {
		thawed := live.freeze == stateThawed
		st.Thawed = &thawed
	}
	return nil
}

func (g *guest) heldByAnother(e *snapshotEntry) bool {
	return g.conf["lock"] != "" && !lockIsOurs(e, g.conf["lock"])
}

// statusOfChangedGuest answers for a guest that has no snapshot of ours any more, and still says what is wrong with it.
func (d *Driver) statusOfChangedGuest(ctx context.Context, g *guest, changed error) (hypervisor.State, error) {
	g.want = g.conf.identity(g.want)
	qemu, err := d.runState(ctx, g)
	if err != nil {
		return hypervisor.State{}, err
	}
	task, err := d.runningTask(ctx)
	if err != nil {
		return hypervisor.State{}, err
	}
	if task.runs(g.id) {
		return hypervisor.State{}, changed
	}
	st := hypervisor.State{State: hypervisor.SnapshotAbsent}
	if err := d.lookAtGuest(ctx, g, nil, qemu, &st); err != nil {
		return hypervisor.State{}, err
	}
	if g.conf["lock"] != "" {
		return hypervisor.State{}, changed
	}
	return st, nil
}

// goneFromChangedGuest reports whether the only thing wrong is the identity of an unlocked guest that has no snapshot called name.
func (d *Driver) goneFromChangedGuest(ctx context.Context, g *guest, why error, name string) bool {
	if g == nil || hypervisor.CodeOf(why, "") != hypervisor.CodeIdentityChanged || g.conf["lock"] != "" {
		return false
	}
	list, err := d.snapshots(ctx, g)
	return err == nil && find(list, name) == nil
}

// liveState is what a guest really does. qemu is QEMU's own state of a VM.
type liveState struct {
	qemu   string
	freeze freezeState
}

func (d *Driver) liveState(ctx context.Context, g *guest) (liveState, error) {
	qemu, err := d.runState(ctx, g)
	if err != nil {
		return liveState{}, err
	}
	return d.withFreezeState(ctx, g, qemu)
}

func (d *Driver) withFreezeState(ctx context.Context, g *guest, qemu string) (liveState, error) {
	if g.kind == hypervisor.KindContainer {
		freeze := d.containerFreezeState(g.id)
		if freeze == freezeUnknown {
			var status struct {
				Status scalar `json:"status"`
			}
			if err := d.get(ctx, &status, g.path+"/status/current"); err != nil {
				return liveState{}, err
			}
			if status.Status == "stopped" {
				freeze = stateThawed
			}
		}
		return liveState{freeze: freeze}, nil
	}
	switch qemu {
	case "running":
		return liveState{qemu: qemu, freeze: d.agentFreezeState(ctx, g)}, nil
	case "stopped":
		return liveState{qemu: qemu, freeze: stateThawed}, nil
	}
	return liveState{qemu: qemu}, nil
}

// leftBehind says what a snapshot task that no longer runs left behind. It ignores a lock that is not from our unfinished
// snapshot: that is another task at work, such as a backup.
func leftBehind(e *snapshotEntry, lock string, live liveState) string {
	ours := lockIsOurs(e, lock)
	switch {
	case lock != "" && !ours:
		return ""
	case live.qemu == "save-vm" || e.unfinished() && live.qemu == "paused":
		return hypervisor.CodeGuestPaused
	case live.freeze == stateFrozen:
		return hypervisor.CodeGuestFrozen
	case ours:
		return hypervisor.CodeGuestLocked
	}
	return ""
}

func lockIsOurs(e *snapshotEntry, lock string) bool {
	return e.unfinished() && (lock == "snapshot" || lock == "snapshot-delete")
}

// DeleteSnapshot implements hypervisor.Provider. A snapshot that is gone from its guest
// counts as deleted; one whose guest is on another node does not.
func (d *Driver) DeleteSnapshot(ctx context.Context, want hypervisor.Identity, s hypervisor.Snapshot) error {
	if err := s.Validate(false, true); err != nil {
		return hypervisorError(hypervisor.CodeNotOurSnapshot, "%v", err)
	}
	if s.Ref != s.Name {
		return hypervisorError(hypervisor.CodeNotOurSnapshot, "the snapshot's name and ref differ")
	}
	if err := d.refuseWhileBusy(ctx); err != nil {
		return err
	}
	g, err := d.snapshotGuest(ctx, want)
	if err != nil {
		if d.goneFromChangedGuest(ctx, g, err, s.Name) {
			return nil
		}
		return err
	}
	list, err := d.snapshots(ctx, g)
	if err != nil {
		return err
	}
	e := find(list, s.Name)
	if e == nil {
		return nil
	}
	takenAt, err := time.Parse(time.RFC3339, s.TakenAt)
	if err != nil || takenAt.Unix() != e.Time || !e.ofRun(s.RunID) {
		return hypervisorError(hypervisor.CodeNotOurSnapshot, "snapshot %s is not the one PatchMon took for this run, so it was left alone", s.Name)
	}
	if g.conf["lock"] != "" {
		return hypervisorError(hypervisor.CodeGuestLocked, "guest %s is locked by another task", g.id)
	}
	if ctx.Err() != nil {
		return hypervisorError(hypervisor.CodeSnapshotTimeout, "the time limit passed before the removal was started")
	}
	_, err = d.settle(ctx, g, d.startTask(g.id, "delete", g.path+"/snapshot/"+s.Name), "removing the snapshot", s.Name, func(list []snapshotEntry) bool {
		return find(list, s.Name) == nil
	})
	return err
}
