package commands

import (
	"runtime"
	"strings"

	"patchmon-agent/internal/config"
	"patchmon-agent/internal/logutil"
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
	fix := "make it a regular file without extra links, with valid settings, that only root can write, for example with: chown 0:0 " + file + " && chmod 644 " + file
	if goos == "windows" {
		fix = "correct its settings from an administrator prompt, let only SYSTEM and Administrators open it, and run the PatchMon install command again"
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
