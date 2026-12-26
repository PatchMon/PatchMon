//go:build windows

package commands

import "os/exec"

func inOwnProcessGroup(*exec.Cmd) bool { return false }

func setOwnProcessGroup(*exec.Cmd) {}

func signalProcessGroup(*exec.Cmd, bool) error { return nil }

func processGroupLeft(*exec.Cmd) bool { return false }
