package commands

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"patchmon-agent/internal/privileged"
)

// The server stops waiting for the end of every patch run this header does not name.
const (
	activeRunsHeader = "X-Agent-Active-Runs"
	noActiveRuns     = "none"
)

var activeRunIDs sync.Map

// childrenDieWithAgent reports whether systemd kills everything this service started once the agent dies, so that
// no package manager can outlive it. Elsewhere the agent cannot vouch for runs of an earlier process.
var childrenDieWithAgent = sync.OnceValue(func() bool {
	if runtime.GOOS != "linux" || useHelper() {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", "show", "--property=MainPID,KillMode,SendSIGKILL", privileged.AgentService+".service").Output()
	return err == nil && diesWithService(string(out), os.Getpid())
})

func diesWithService(show string, pid int) bool {
	props := map[string]string{}
	for line := range strings.Lines(show) {
		k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
		props[k] = v
	}
	return props["MainPID"] == strconv.Itoa(pid) && props["KillMode"] == "control-group" && props["SendSIGKILL"] == "yes"
}

// activeRunsValue is the header's value, or empty when the agent must not send it.
func activeRunsValue() string {
	if !childrenDieWithAgent() {
		return ""
	}
	var ids []string
	activeRunIDs.Range(func(id, _ any) bool {
		ids = append(ids, id.(string))
		return true
	})
	if len(ids) == 0 {
		return noActiveRuns
	}
	slices.Sort(ids)
	return strings.Join(ids, ",")
}
