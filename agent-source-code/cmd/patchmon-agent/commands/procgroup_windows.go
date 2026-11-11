//go:build windows

package commands

import "os/exec"

func inOwnProcessGroup(*exec.Cmd) bool { return false }

func signalProcessGroup(*exec.Cmd, bool) error { return nil }
