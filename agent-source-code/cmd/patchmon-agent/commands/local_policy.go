package commands

import (
	"errors"
	"io/fs"
	"os"
	"runtime"
	"strings"

	"patchmon-agent/internal/config"
	"patchmon-agent/internal/logutil"
	"patchmon-agent/internal/packages"
	"patchmon-agent/internal/privileged"
)

// policyRefusal is a request policy.yaml refused on an agent without the helper.
type policyRefusal struct{ msg string }

func (e *policyRefusal) Error() string { return e.msg }

func (e *policyRefusal) Is(target error) bool { return target == privileged.ErrRefusedByPolicy }

// vetLocalRequest is the helper's policy check for an agent without the helper. Without a policy.yaml it allows everything.
func vetLocalRequest(req *privileged.Request) (privileged.Grant, error) {
	pol, warnings := loadHostPolicy()
	if err := pol.CheckLocal(req); err != nil {
		return privileged.Grant{}, &policyRefusal{localRefusalText(runtime.GOOS, pol, warnings, err)}
	}
	return privileged.Grant{SecurityOnly: pol.FromFile && pol.Mode == privileged.ModeSecurityOnly}, nil
}

// replacePolicyCommand is also in the operator guide. On a converted host the agent's own account can add files to the
// folder, so the copy is made in a private folder and never under a name that account could take first.
const replacePolicyCommand = `sh -c 'cd /etc/patchmon && umask 022 && d=$(mktemp -d .policy.XXXXXX) && cat policy.yaml > "$d/policy.yaml" && mv "$d/policy.yaml" policy.yaml && rmdir "$d"'`

var readHostPolicyFile = func() error {
	f, err := os.Open(hostPolicyFile(runtime.GOOS))
	if err == nil {
		_ = f.Close()
	}
	return err
}

// hostPolicyReport says what policy.yaml means for patch runs on this host, as the agent itself reads it.
func hostPolicyReport() string {
	file := hostPolicyFile(runtime.GOOS)
	if errors.Is(readHostPolicyFile(), fs.ErrPermission) {
		who := "root"
		if runtime.GOOS == "windows" {
			who = "administrator"
		}
		return "Host Policy:\n  File: this user may not read " + file + ". Run this command as " + who + " to see what it allows\n"
	}
	pol, warnings := loadHostPolicy()
	if !pol.FromFile {
		return "Host Policy:\n  File: " + file + " does not exist, so the defaults apply\n  Patch runs: allowed\n"
	}
	manager := packages.New(logger, packages.CacheRefreshConfig{}).DetectPackageManager()
	runs := "allowed"
	if err := pol.CheckLocal(&privileged.Request{Op: privileged.OpPkgPatch, Manager: manager}); err != nil {
		runs = "refused: " + localRefusalText(runtime.GOOS, pol, warnings, err)
	} else if pol.Mode == privileged.ModeSecurityOnly {
		runs = "allowed, security updates only"
	}
	report := "Host Policy:\n  File: " + file + "\n  Mode: " + pol.Mode + "\n  Patch runs: " + runs + "\n"
	if !pol.Forced {
		for _, w := range warnings {
			report += "  Warning: " + w + "\n"
		}
	}
	return report
}

func hostPolicyFile(goos string) string {
	if goos == "windows" {
		return config.WindowsDataDir() + `\policy.yaml`
	}
	return privileged.PolicyPath
}

// localRefusalText names this platform's policy file and, when the agent does not trust it, why and how to fix it.
func localRefusalText(goos string, pol privileged.Policy, warnings []string, refusal error) string {
	file := hostPolicyFile(goos)
	msg := strings.ReplaceAll(refusal.Error(), privileged.PolicyPath, file)
	if !pol.Forced {
		return msg
	}
	reason := "it cannot be checked"
	if len(warnings) > 0 {
		reason, _, _ = strings.Cut(warnings[len(warnings)-1], "; treating")
	}
	fix := "correct its settings, and as root replace it with a copy only root can write: " + replacePolicyCommand
	switch {
	case goos == "windows":
		fix = "correct its settings from an administrator prompt, let only SYSTEM and Administrators open it, save a copy of it, run the PatchMon install command again, and put the file back if it is missing"
	case strings.HasSuffix(reason, " is a symlink"), strings.HasSuffix(reason, " is not a regular file"):
		fix = "remove it as root and create it again as a file of its own with your settings"
	}
	return msg + ". The agent does not trust " + file + ", so it treats it as report-only. Reason: " + reason + ". To fix it, " + fix + ". Then try again"
}

// localPolicyCheck enforces policy.yaml on work an agent without the helper does itself.
func localPolicyCheck(req *privileged.Request) error {
	_, err := vetLocalRequest(req)
	if err != nil {
		logger.WithField("op", req.Op).Warn(logutil.Sanitize(err.Error()))
	}
	return err
}

// refusedPatchRun reports the run failed when policy.yaml refuses it on an agent without the helper.
func refusedPatchRun(patchRunID string, req *privileged.Request) error {
	if useHelper() {
		return nil
	}
	_, err := vetLocalRequest(req)
	if err != nil {
		patchRunStopped.Delete(patchRunID)
		rejectPatchRun(patchRunID, err.Error())
	}
	return err
}
