//go:build windows

package commands

import (
	"errors"
	"os"
	"os/exec"
)

func inOwnProcessGroup(*exec.Cmd) bool { return false }

func setOwnProcessGroup(*exec.Cmd) {}

func signalProcessGroup(*exec.Cmd, bool) error { return nil }

func processGroupLeft(*exec.Cmd) bool { return false }

func freezeProcess(*os.Process) error { return errors.New("not available on Windows") }

func thawProcess(*os.Process) error { return nil }
