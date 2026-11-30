package system

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Bounds for a requested restart. There is no immediate restart: logged-in users
// get a warning and the agent has time to confirm the request.
const (
	MinRebootDelayMinutes = 1
	MaxRebootDelayMinutes = 60

	maxRebootReason = 200
	rebootExitWait  = 3 * time.Second
)

// rebootMessage is what logged-in users see. The fixed prefix also keeps the text
// from being read as a command-line option.
func rebootMessage(reason string) string {
	reason = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(reason, ""))
	reason = strings.Join(strings.Fields(reason), " ")
	if r := []rune(reason); len(r) > maxRebootReason {
		reason = strings.TrimSpace(string(r[:maxRebootReason]))
	}
	if reason == "" {
		reason = "restart requested"
	}
	return "PatchMon: " + reason
}

func shutdownArgs(goos string, delayMinutes int, reason string) []string {
	if goos == "windows" {
		return []string{"/r", "/t", strconv.Itoa(delayMinutes * 60), "/c", rebootMessage(reason)}
	}
	return []string{"-r", "+" + strconv.Itoa(delayMinutes), rebootMessage(reason)}
}

// ExecuteReboot schedules a restart of this host. Systems without shutdown(8),
// such as a base Alpine install, are restarted by the agent itself when the delay
// ends, without a warning to logged-in users.
func (d *Detector) ExecuteReboot(delayMinutes int, reason string) error {
	if delayMinutes < MinRebootDelayMinutes || delayMinutes > MaxRebootDelayMinutes {
		return fmt.Errorf("restart delay must be between %d and %d minutes", MinRebootDelayMinutes, MaxRebootDelayMinutes)
	}
	path, err := exec.LookPath("shutdown")
	if err == nil {
		return startReboot(exec.Command(path, shutdownArgs(runtime.GOOS, delayMinutes, reason)...), rebootExitWait)
	}
	if runtime.GOOS == "windows" {
		return fmt.Errorf("shutdown command not found: %w", err)
	}
	path, err = exec.LookPath("reboot")
	if err != nil {
		return errors.New("neither shutdown nor reboot was found on this host")
	}
	time.AfterFunc(time.Duration(delayMinutes)*time.Minute, func() {
		if out, err := exec.Command(path).CombinedOutput(); err != nil {
			d.logger.WithError(err).WithField("output", strings.TrimSpace(string(out))).Error("Restart failed")
		}
	})
	return nil
}

// startReboot runs cmd and reports its failure. systemd's and Windows' shutdown
// return at once; sysvinit's counts down in the foreground, so one that is still
// running after wait has accepted the request.
func startReboot(cmd *exec.Cmd, wait time.Duration) error {
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to run shutdown: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err == nil || errors.Is(err, exec.ErrWaitDelay) {
			return nil
		}
		msg := strings.Join(strings.Fields(out.String()), " ")
		if r := []rune(msg); len(r) > maxRebootReason {
			msg = string(r[:maxRebootReason])
		}
		if msg == "" {
			return fmt.Errorf("shutdown failed: %w", err)
		}
		return fmt.Errorf("shutdown failed: %s", msg)
	case <-time.After(wait):
		return nil
	}
}
