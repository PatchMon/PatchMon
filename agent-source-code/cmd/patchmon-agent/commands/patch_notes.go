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

	"patchmon-agent/internal/client"
	"patchmon-agent/internal/logutil"
	"patchmon-agent/internal/privileged"
)

var (
	leftRunsMu sync.Mutex
	leftRuns   []client.PatchNote // started by an earlier agent process and never ended

	leftRunsReport sync.Mutex
	leftRunsEvery  = 30 * time.Second
	leftRunsBoot   = currentBootTime
)

const leftRunsChecks = 20

var startPatch = func(msg wsMsg) error {
	switch runtime.GOOS {
	case "windows":
		return runPatchWindows(msg.patchRunID, msg.windowsPatch, msg.patchParseError)
	case "darwin":
		return runPatchMacOS(msg.patchRunID, msg.patchType, msg.packageNames, msg.dryRun, msg.macosScope)
	default:
		return runPatch(msg.patchRunID, msg.patchType, msg.packageNames, msg.dryRun, msg.runOptions, msg.packageVersions)
	}
}

// runNotedPatch keeps a note on disk for as long as the run lasts, so that the next agent process can report a run
// that was cut off. A dry run changes nothing and gets none.
func runNotedPatch(msg wsMsg) error {
	if msg.dryRun {
		return startPatch(msg)
	}
	leftRunsMu.Lock()
	dropLeftRun(msg.patchRunID)
	leftRunsMu.Unlock()
	c := client.New(cfgManager, logger)
	if err := c.NotePatchRun(msg.patchRunID, time.Now()); err != nil {
		logger.WithError(err).Warn("No note was written about the patch run; if the agent stops during it, the server waits up to 6 hours for its end")
	}
	err := startPatch(msg)
	// Not deferred: after a panic the note must stay.
	c.ForgetPatchRun(msg.patchRunID)
	return err
}

// dropLeftRun expects leftRunsMu to be held.
func dropLeftRun(runID string) {
	leftRuns = slices.DeleteFunc(leftRuns, func(n client.PatchNote) bool { return n.RunID == runID })
}

// loadLeftRuns must run before this process starts a patch run or replays a result.
func loadLeftRuns(c *client.Client) {
	left, err := c.LeftPatchRuns()
	if err != nil {
		logger.WithError(err).Warn("The notes about patch runs could not be read")
	}
	leftRunsMu.Lock()
	leftRuns = left
	leftRunsMu.Unlock()
}

// reportLeftRuns reports the runs that were cut off, each once per connection and only when nothing they started can
// still be at work: after a restart of the host, or when systemd has ended it all.
func reportLeftRuns(done <-chan struct{}) {
	leftRunsReport.Lock()
	defer leftRunsReport.Unlock()
	select {
	case <-done:
		return
	default:
	}
	tried := map[string]bool{}
	for range leftRunsChecks {
		leftRunsMu.Lock()
		left := slices.DeleteFunc(slices.Clone(leftRuns), func(n client.PatchNote) bool { return tried[n.RunID] })
		leftRunsMu.Unlock()
		if len(left) == 0 {
			return
		}
		boot := leftRunsBoot()
		ended, later := patchProcessesEnded()
		waiting := false
		for _, n := range left {
			if !ended && (boot == nil || !boot.After(n.StartedAt)) {
				waiting = true
				continue
			}
			tried[n.RunID] = true
			reportLeftRun(n.RunID)
		}
		if !waiting || !later {
			return
		}
		select {
		case <-done:
			return
		case <-time.After(leftRunsEvery):
		}
	}
}

func reportLeftRun(runID string) {
	leftRunsMu.Lock()
	left := slices.ContainsFunc(leftRuns, func(n client.PatchNote) bool { return n.RunID == runID })
	leftRunsMu.Unlock()
	if !left {
		return
	}
	log := logger.WithField("patch_run_id", logutil.Sanitize(runID))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := client.New(cfgManager, logger).SendPatchCutOff(ctx, runID); err != nil {
		log.WithError(err).Warn("A patch run that was cut off could not be reported; trying again at the next connection")
		return
	}
	log.Warn("Reported a patch run that was cut off when the agent or the host stopped")
	leftRunsMu.Lock()
	dropLeftRun(runID)
	leftRunsMu.Unlock()
}

// patchProcessesEnded reports whether everything an earlier agent process had started is gone, and if not, whether
// asking again later can help. Only systemd can tell.
var patchProcessesEnded = func() (ended, later bool) {
	if runtime.GOOS != "linux" {
		return false, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", "show", "--property=MainPID,ActiveState,ExecMainStartTimestampMonotonic,KillMode,SendSIGKILL",
		privileged.AgentService+".service", privileged.HelperService+".service").Output()
	if err != nil {
		return false, false
	}
	return endedWithServices(string(out), os.Getpid())
}

// endedWithServices reads systemctl show for the agent and then the helper. Before systemd starts a service again it
// kills what is left of the last start, so nothing is left once this process is the agent service's own and the helper
// is not running or was started after it.
func endedWithServices(show string, pid int) (ended, later bool) {
	units := strings.Split(strings.TrimSpace(show), "\n\n")
	if len(units) != 2 {
		return false, false
	}
	agent, helper := unitProperties(units[0]), unitProperties(units[1])
	for _, u := range []map[string]string{agent, helper} {
		if u["KillMode"] != "control-group" || u["SendSIGKILL"] != "yes" {
			return false, false
		}
	}
	if agent["MainPID"] != strconv.Itoa(pid) {
		return false, false
	}
	if s := helper["ActiveState"]; s == "inactive" || s == "failed" {
		return true, false
	}
	agentStart, errA := strconv.ParseUint(agent["ExecMainStartTimestampMonotonic"], 10, 64)
	helperStart, errH := strconv.ParseUint(helper["ExecMainStartTimestampMonotonic"], 10, 64)
	if errA != nil || errH != nil {
		return false, false
	}
	return helperStart > agentStart, helperStart <= agentStart
}

func unitProperties(show string) map[string]string {
	props := map[string]string{}
	for line := range strings.Lines(show) {
		k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
		props[k] = v
	}
	return props
}
