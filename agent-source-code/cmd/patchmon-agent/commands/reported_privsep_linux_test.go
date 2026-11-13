//go:build linux

package commands

import (
	"testing"

	"patchmon-agent/internal/privileged"
)

func TestARootRunOnAPrivsepHostReportsTheServicesPermissions(t *testing.T) {
	prevHelper, prevMarked := useHelper, privsepMarked
	t.Cleanup(func() { useHelper, privsepMarked = prevHelper, prevMarked })
	useHelper = func() bool { return false }

	pol, _ := privileged.ParsePolicy([]byte("allow_docker_socket: false\n"))
	privsepMarked = func() bool { return true }
	if p := pol.Effective(reportedPrivsep(pol)); !p.Privsep || p.AllowDockerSocket {
		t.Errorf("a converted host reports privsep and its policy.yaml: privsep %t, docker %t", p.Privsep, p.AllowDockerSocket)
	}

	asRoot, _ := privileged.ParsePolicy([]byte("run_as_root: true\nallow_docker_socket: false\n"))
	if reportedPrivsep(asRoot) {
		t.Error("run_as_root: true keeps the host in root mode")
	}

	privsepMarked = func() bool { return false }
	if reportedPrivsep(pol) {
		t.Error("an unconverted host run as root reports root mode")
	}

	useHelper = func() bool { return true }
	if !reportedPrivsep(pol) {
		t.Error("the service as patchmon reports privsep")
	}
}
