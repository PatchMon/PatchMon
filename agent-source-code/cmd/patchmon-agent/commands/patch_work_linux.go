package commands

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"patchmon-agent/internal/privileged"
)

// packageWorkUID is the real user ID of the package managers a run can have started. The effective one would let any
// user pass, by starting a setuid program under such a name.
var packageWorkUID = 0

// packageWork returns the package managers at work for the agent by process ID and start, with their names.
func packageWork() map[string]string {
	work := map[string]string{}
	stats, _ := filepath.Glob("/proc/[0-9]*/stat")
	ownStatus, _ := os.ReadFile("/proc/self/status")
	ownGroup, _ := os.ReadFile("/proc/self/cgroup")
	for _, path := range stats {
		stat, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		name, start, ok := packageProcess(string(stat))
		if !ok {
			continue
		}
		dir := filepath.Dir(path)
		status, _ := os.ReadFile(filepath.Join(dir, "status"))
		group, _ := os.ReadFile(filepath.Join(dir, "cgroup"))
		if startedByAgent(string(status), string(group), string(ownStatus), string(ownGroup)) {
			work[filepath.Base(dir)+" "+start] = name
		}
	}
	return work
}

// startedByAgent reports whether root runs the process in the control group of the agent's or the helper's service,
// which no other user can enter. An agent that is in no such group (OpenRC, cron, started by hand) takes every package
// manager root has started outside containers.
func startedByAgent(status, group, ownStatus, ownGroup string) bool {
	if uid := statusField(status, "Uid:"); len(uid) == 0 || uid[0] != strconv.Itoa(packageWorkUID) {
		return false
	}
	services := []string{privileged.AgentService, privileged.HelperService}
	if inServiceCgroup(ownGroup, services...) {
		return inServiceCgroup(group, services...)
	}
	return len(statusField(status, "NSpid:")) == len(statusField(ownStatus, "NSpid:"))
}

func statusField(status, name string) []string {
	for line := range strings.Lines(status) {
		if v, ok := strings.CutPrefix(line, name); ok {
			return strings.Fields(v)
		}
	}
	return nil
}

// packageProcess parses /proc/<pid>/stat and reports whether it is a package manager that has not ended.
func packageProcess(stat string) (name, start string, ok bool) {
	name, fields, ok := parseStat(stat)
	if !ok || fields[0] == "Z" || fields[0] == "X" {
		return "", "", false
	}
	switch name {
	case "apt-get", "apt", "dpkg", "rpm", "dnf", "dnf-3", "dnf5", "yum", "zypper", "pacman", "apk", "univention-upgr":
		return name, fields[19], true
	}
	return "", "", false
}

// parseStat returns the name and the fields after it: state, parent and, at 19, the start.
func parseStat(stat string) (name string, fields []string, ok bool) {
	open, end := strings.Index(stat, "("), strings.LastIndex(stat, ")")
	if open < 0 || end < open {
		return "", nil, false
	}
	fields = strings.Fields(stat[end+1:])
	return stat[open+1 : end], fields, len(fields) >= 20
}

func allProcesses() []processInfo {
	var all []processInfo
	stats, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, path := range stats {
		raw, _ := os.ReadFile(path)
		if name, fields, ok := parseStat(string(raw)); ok {
			all = append(all, processInfo{pid: filepath.Base(filepath.Dir(path)), parent: fields[1], name: name})
		}
	}
	return all
}

func processTree(pid int) []string { return treeOf(strconv.Itoa(pid), allProcesses()) }

// startsPackageWork reports whether apt-get has a dpkg, or a child that has not become another program yet. A dpkg that
// has just ended still counts: apt has not passed on its output.
func startsPackageWork(pid int) bool {
	return slices.ContainsFunc(allProcesses(), func(p processInfo) bool {
		return p.parent == strconv.Itoa(pid) && (p.name == "dpkg" || p.name == "apt-get")
	})
}
