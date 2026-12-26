package commands

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"patchmon-agent/internal/privileged"
)

func TestAStoppedStepWaitsForDpkgInASessionOfItsOwn(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("no setsid")
	}
	shortStepWait(t)
	uid := packageWorkUID
	packageWorkUID = os.Getuid()
	t.Cleanup(func() { packageWorkUID = uid })
	dir := t.TempDir()
	fakeTool(t, dir, "dpkg", `: > "$D/started"; sleep 1.5; : > "$D/finished"`)
	tool := fakeTool(t, dir, "apt-get", `setsid "$D/dpkg" </dev/null >/dev/null 2>&1 &
wait`)
	took, err := stopOnceStarted(t, dir, tool, "update")
	if err == nil {
		t.Fatal("a stopped step reported success")
	}
	if _, err := os.Stat(filepath.Join(dir, "finished")); err != nil {
		t.Fatalf("the step ended after %v while dpkg was at work", took)
	}
}

func TestPackageProcess(t *testing.T) {
	const rest = " 1 2 3 0 -1 4 0 0 0 0 0 0 0 0 20 0 1 0 98765 1 2"
	for stat, want := range map[string]bool{
		"12 (dpkg) S" + rest:       true,
		"12 (apt-get) D" + rest:    true,
		"12 (dnf) R" + rest:        true,
		"12 (dpkg) Z" + rest:       false,
		"12 (bash) S" + rest:       false,
		"12 (a) (dpkg) S" + rest:   false,
		"12 (dpkg) S 1":            false,
		"":                         false,
		"12 (dpkg-query) S" + rest: false,
	} {
		name, start, ok := packageProcess(stat)
		if ok != want || ok && (start != "98765" || name == "") {
			t.Errorf("%q: %q %q %v", stat, name, start, ok)
		}
	}
}

func TestOnlyALostHelperLeavesTheWaitToTheAgent(t *testing.T) {
	prev := useHelper
	t.Cleanup(func() { useHelper = prev })
	useHelper = func() bool { return true }
	if !helperGone(privileged.ErrHelperDisconnected) || helperGone(nil) || helperGone(&privileged.RemoteError{Code: 1}) {
		t.Error("with the helper")
	}
	useHelper = func() bool { return false }
	if helperGone(errors.New("exit status 100")) {
		t.Error("an agent without the helper waited itself")
	}
}

func TestOnlyWhatRootStartedForTheAgentIsItsWork(t *testing.T) {
	const (
		root, user, setuid = "Uid:\t0\t0\t0\t0\nNSpid:\t12\n", "Uid:\t1000\t1000\t1000\t1000\nNSpid:\t12\n", "Uid:\t1000\t0\t0\t0\nNSpid:\t12\n"
		container          = "Uid:\t0\t0\t0\t0\nNSpid:\t12\t3\n"
		agent, helper      = "0::/system.slice/patchmon-agent.service\n", "0::/system.slice/patchmon-helper.service\n"
		agentV1            = "4:memory:/x\n1:name=systemd:/system.slice/patchmon-agent.service\n"
		other, session     = "0::/system.slice/apt-daily-upgrade.service\n", "0::/user.slice/user-0.slice/session-3.scope\n"
	)
	for name, tc := range map[string]struct {
		status, group, own string
		want               bool
	}{
		"root agent's dpkg":              {root, agent, agent, true},
		"the same with control groups 1": {root, agentV1, agentV1, true},
		"the helper's, seen by itself":   {root, helper, helper, true},
		"the helper's, seen by an agent": {root, helper, agent, true},
		"a user's process":               {user, session, agent, false},
		"a user's setuid program":        {setuid, session, agent, false},
		"a user's process in the group":  {user, agent, agent, false},
		"unattended upgrades":            {root, other, agent, false},
		"an administrator's apt":         {root, session, agent, false},
		"no service, root's dpkg":        {root, "", "", true},
		"no service, a user's process":   {user, "", "", false},
		"no service, a setuid program":   {setuid, "", "", false},
		"no service, in a container":     {container, "", "", false},
		"status cannot be read":          {"", agent, agent, false},
	} {
		if got := startedByAgent(tc.status, tc.group, root, tc.own); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

func TestAptIsNotInterruptedWhileItsDpkgIsAtWork(t *testing.T) {
	shortStepWait(t)
	dir := t.TempDir()
	fakeTool(t, dir, "dpkg", `: > "$D/started"; sleep 1; : > "$D/finished"`)
	tool := fakeTool(t, dir, "apt-get", `trap '[ -e "$D/finished" ] || : > "$D/early"; exit 130' INT
"$D/dpkg" &
wait
sleep 5 &
wait
: > "$D/end"`)
	took, err := stopOnceStarted(t, dir, tool, "upgrade")
	if err == nil {
		t.Fatal("a stopped step reported success")
	}
	if _, err := os.Stat(filepath.Join(dir, "early")); err == nil {
		t.Fatalf("interrupted after %v, while dpkg was at work", took)
	}
	if _, err := os.Stat(filepath.Join(dir, "end")); err == nil {
		t.Fatal("not interrupted after dpkg had ended without a change")
	}
}
