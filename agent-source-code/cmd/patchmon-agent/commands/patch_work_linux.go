package commands

import (
	"os"
	"path/filepath"
	"strings"
)

// packageWork returns the package managers at work on this host by process ID and start, with their names. A process
// in a container on this host does not count.
func packageWork() map[string]string {
	work := map[string]string{}
	stats, _ := filepath.Glob("/proc/[0-9]*/stat")
	own := pidNamespaces("self")
	for _, path := range stats {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		pid := filepath.Base(filepath.Dir(path))
		name, start, ok := packageProcess(string(raw))
		if ok && pidNamespaces(pid) == own {
			work[pid+" "+start] = name
		}
	}
	return work
}

// packageProcess parses /proc/<pid>/stat and reports whether it is a package manager that has not ended.
func packageProcess(stat string) (name, start string, ok bool) {
	open, end := strings.Index(stat, "("), strings.LastIndex(stat, ")")
	if open < 0 || end < open {
		return "", "", false
	}
	name = stat[open+1 : end]
	fields := strings.Fields(stat[end+1:])
	if len(fields) < 20 || fields[0] == "Z" || fields[0] == "X" {
		return "", "", false
	}
	switch name {
	case "apt-get", "apt", "dpkg", "rpm", "dnf", "dnf-3", "dnf5", "yum", "zypper", "pacman", "apk", "univention-upgr":
		return name, fields[19], true
	}
	return "", "", false
}

// pidNamespaces is how many nested PID namespaces the process is in, 0 where the kernel does not say.
func pidNamespaces(pid string) int {
	status, _ := os.ReadFile("/proc/" + pid + "/status")
	for line := range strings.Lines(string(status)) {
		if ids, ok := strings.CutPrefix(line, "NSpid:"); ok {
			return len(strings.Fields(ids))
		}
	}
	return 0
}
