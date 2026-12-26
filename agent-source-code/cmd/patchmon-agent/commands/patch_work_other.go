//go:build !linux

package commands

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// packageWork is empty here: the package managers of these systems do their work, or wait for it, in the process the
// agent itself starts and waits for.
func packageWork() map[string]string { return nil }

func startsPackageWork(int) bool { return false }

func processTree(pid int) []string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-axo", "pid=,ppid=,comm=").Output()
	if err != nil {
		return nil
	}
	var all []processInfo
	for line := range strings.Lines(string(out)) {
		if f := strings.Fields(line); len(f) >= 3 {
			name := strings.Join(f[2:], " ")
			all = append(all, processInfo{pid: f[0], parent: f[1], name: name[strings.LastIndex(name, "/")+1:]})
		}
	}
	return treeOf(strconv.Itoa(pid), all)
}
