//go:build linux

package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"patchmon-agent/internal/harden"
	"patchmon-agent/internal/privileged"
)

const dockerSocket = "/var/run/docker.sock"

func convertedOnStart() (bool, error) {
	o := hardenOptions(false)
	ok, reason := startedByServiceManager(o)
	if os.Geteuid() != 0 {
		ok = false
	}
	if reason != "" {
		logger.Warn(reason)
	}
	if !ok {
		return false, nil
	}
	marked := harden.Marked(o)
	pol, _ := privileged.LoadPolicy(privileged.PolicyPath)
	res, err := harden.Run(o)
	if stop, refusal := reconversionOutcome(marked, pol.RunAsRoot, res, err); stop {
		return true, refusal
	}
	if err != nil {
		logger.WithError(err).Error("Privilege separation failed; the agent keeps running as root and retries on its next start")
		return false, nil
	}
	if !res.Converted {
		if res.Skipped != "" {
			logger.WithField("reason", res.Skipped).Info("Privilege separation skipped; the agent keeps running as root")
		}
		return false, nil
	}
	logger.Info("Privilege separation complete; waiting for the service manager to restart the agent as patchmon")
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, os.Interrupt)
	select {
	case <-sig:
	case <-time.After(60 * time.Second):
		logger.Warn("The service manager did not restart the agent within 60 seconds; exiting so it restarts on its own")
	}
	return true, nil
}

var privsepMarked = func() bool { return harden.Marked(hardenOptions(true)) }

// reportedPrivsep is whether the host runs the agent as the patchmon user, so a root run by hand reports
// what the service does.
func reportedPrivsep(pol privileged.Policy) bool {
	return useHelper() || (privsepMarked() && !pol.RunAsRoot)
}

func refusedRootError(err error) error {
	return &exitError{code: ExitRefusedRoot, err: err}
}

// reconversionOutcome refuses to run as root on a converted host whose conversion could not be re-applied.
func reconversionOutcome(marked, runAsRoot bool, res harden.Result, err error) (bool, error) {
	if !marked || runAsRoot || (err == nil && res.Converted) {
		return false, nil
	}
	why := res.Skipped
	if err != nil {
		why = err.Error()
	}
	return true, refusedRootError(fmt.Errorf("this host runs the PatchMon agent as the %s user, but the service manager started it as root and privilege separation could not be re-applied (%s). The agent will not run as root; fix the cause and restart the service", privileged.User, why))
}

func ensureDockerAccess() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	noteDockerAccess(checkDockerAccess(ctx))
}

// checkDockerAccess makes the patchmon user's docker group membership match policy.yaml and returns
// the status to report while the Docker integration is on ("none" otherwise).
func checkDockerAccess(ctx context.Context) (string, string) {
	if !useHelper() {
		return dockerAccessNone, ""
	}
	enabled := cfgManager.IsIntegrationEnabled("docker")
	report := func(status, message string) (string, string) {
		if !enabled {
			return dockerAccessNone, ""
		}
		return status, message
	}
	if _, err := os.Stat(dockerSocket); err != nil {
		return dockerAccessNone, ""
	}
	conn, dialErr := net.DialTimeout("unix", dockerSocket, 2*time.Second)
	accessible := dialErr == nil
	if accessible {
		_ = conn.Close()
	}
	pol, _ := loadHostPolicy()
	if refusal := pol.Check(&privileged.Request{Op: privileged.OpDockerGrant}); refusal != nil {
		msg := refusal.Error() + ". Set allow_docker_socket: true in " + privileged.PolicyPath + " (or re-run the installer with PATCHMON_ALLOW_DOCKER=1)"
		if accessible {
			changed, err := runDockerOp(ctx, privileged.OpDockerRevoke)
			switch {
			case err != nil:
				msg += "; removing patchmon from the docker group failed: " + err.Error()
			case changed:
				logger.Info("Removed patchmon from the docker group because policy.yaml refuses the Docker socket; restarting to drop the group")
				if restartWhenIdle() {
					msg += ". Access ends when the agent restarts after the current patch run, reboot or update"
				}
			}
		}
		return report(dockerAccessBlocked, msg)
	}
	if accessible {
		return report(dockerAccessReady, "")
	}
	if !errors.Is(dialErr, syscall.EACCES) {
		return report(dockerAccessUnavailable, "the Docker socket did not answer: "+dialErr.Error())
	}
	changed, err := runDockerOp(ctx, privileged.OpDockerGrant)
	if err != nil {
		return report(dockerAccessUnavailable, "the privileged helper did not grant Docker access: "+err.Error())
	}
	if changed {
		logger.Info("Added patchmon to the docker group; restarting to pick up the new group")
		if restartWhenIdle() {
			return report(dockerAccessUnavailable, "restart pending: patchmon was added to the docker group, and the agent restarts when the current patch run, reboot or update finishes")
		}
		return "", ""
	}
	return report(dockerAccessUnavailable, "patchmon is in the docker group but cannot open the Docker socket; restart the agent")
}

func runDockerOp(ctx context.Context, op string) (bool, error) {
	res, err := privRunner().Run(ctx, &privileged.Request{Op: op}, nil, nil)
	if err != nil {
		return false, err
	}
	var out struct {
		Changed bool `json:"changed"`
	}
	return json.Unmarshal(res, &out) == nil && out.Changed, nil
}

func dockerAccessFingerprint() string {
	_, sockErr := os.Stat(dockerSocket)
	fp := fmt.Sprintf("helper=%t docker=%t socket=%t", useHelper(), cfgManager.IsIntegrationEnabled("docker"), sockErr == nil)
	if info, err := os.Stat(privileged.PolicyPath); err == nil {
		fp += fmt.Sprintf(" policy=%d/%d", info.ModTime().UnixNano(), info.Size())
	}
	return fp
}

func startDockerAccessWatch(done <-chan struct{}) {
	go watchDockerAccess(time.Minute, dockerAccessFingerprint, ensureDockerAccess, done)
}

func startedByServiceManager(o harden.Options) (bool, string) {
	cgroup, _ := os.ReadFile("/proc/self/cgroup")
	return conversionDecision(o.DetectInit(), os.Getenv, string(cgroup), parentProcessName(os.ReadFile, os.Readlink))
}

// conversionDecision converts only an agent its own service manager started, so a
// manual root run never rewrites the units.
func conversionDecision(ini harden.Init, getenv func(string) string, cgroup, parentComm string) (bool, string) {
	switch ini {
	case harden.InitSystemd:
		if getenv("INVOCATION_ID") != "" || inAgentServiceCgroup(cgroup) {
			return true, ""
		}
	case harden.InitOpenRC:
		if parentComm == "supervise-daemon" {
			return true, ""
		}
		return false, "OpenRC is installed but this agent was not started by supervise-daemon (parent " + strconv.Quote(parentComm) + "), so it is not converted on start; run patchmon-agent harden as root"
	}
	return false, ""
}

// inAgentServiceCgroup reads systemd's own cgroup line, so systemd before 232 (no INVOCATION_ID) is still detected.
func inAgentServiceCgroup(cgroup string) bool {
	for _, line := range strings.Split(cgroup, "\n") {
		f := strings.SplitN(line, ":", 3)
		if len(f) != 3 {
			continue
		}
		if f[1] == "name=systemd" || (f[0] == "0" && f[1] == "") {
			if strings.HasSuffix(f[2], "/"+privileged.AgentService+".service") {
				return true
			}
		}
	}
	return false
}

// refuseRootOnConvertedHost stops a root run of commands that would act as the agent on a
// converted host. A service-manager start of serve is let through so it re-applies the conversion.
func refuseRootOnConvertedHost(serviceStartAllowed bool) error {
	if os.Geteuid() != 0 {
		return nil
	}
	o := hardenOptions(true)
	if serviceStartAllowed {
		if ok, _ := startedByServiceManager(o); ok {
			return nil
		}
	}
	pol, _ := privileged.LoadPolicy(privileged.PolicyPath)
	return rootRefusal(harden.Marked(o), pol.RunAsRoot, o.DetectInit())
}

func rootRefusal(marked, runAsRoot bool, ini harden.Init) error {
	if !marked || runAsRoot {
		return nil
	}
	how := "systemctl restart patchmon-agent"
	if ini == harden.InitOpenRC {
		how = "rc-service patchmon-agent restart"
	}
	return fmt.Errorf("this host runs the PatchMon agent as the %s user, so this command is refused as root. Manage the agent with '%s'; to run the agent as root again, re-run the install script with PATCHMON_RUN_AS_ROOT=1", privileged.User, how)
}

// parentProcessName prefers the parent's exe: comm is cut to 15 bytes, so supervise-daemon reads as supervise-daemo there.
func parentProcessName(read func(string) ([]byte, error), readlink func(string) (string, error)) string {
	stat, err := read("/proc/self/stat")
	if err != nil {
		return ""
	}
	end := strings.LastIndexByte(string(stat), ')')
	if end < 0 {
		return ""
	}
	fields := strings.Fields(string(stat)[end+1:])
	if len(fields) < 2 {
		return ""
	}
	ppid, err := strconv.Atoi(fields[1])
	if err != nil || ppid <= 0 {
		return ""
	}
	if exe, err := readlink("/proc/" + strconv.Itoa(ppid) + "/exe"); err == nil && exe != "" {
		return filepath.Base(strings.TrimSuffix(exe, " (deleted)"))
	}
	comm, err := read("/proc/" + strconv.Itoa(ppid) + "/comm")
	if err != nil {
		return ""
	}
	name := strings.TrimSpace(string(comm))
	if name == "supervise-daemo" {
		return "supervise-daemon"
	}
	return name
}
