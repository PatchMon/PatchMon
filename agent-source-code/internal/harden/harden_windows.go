//go:build windows

package harden

import "github.com/sirupsen/logrus"

// Init is the service manager that runs the agent.
type Init string

// InitNone means no supported service manager.
const InitNone Init = ""

// Options configures a conversion.
type Options struct {
	Root         string
	NoRestart    bool
	Version      string
	GOOS         string
	RunAsRootEnv bool
	Logger       *logrus.Logger
	MachineID    func() string
}

// Result reports what Run did.
type Result struct {
	Converted bool
	Skipped   string
	Init      Init
	// ReducedSandbox is never set on Windows.
	ReducedSandbox bool
}

// Run does nothing on Windows.
func Run(Options) (Result, error) {
	return Result{Skipped: "privilege separation is only available on Linux"}, nil
}

// Status describes the privilege separation state.
func Status(Options) string {
	return "Privilege separation is only available on Linux.\n"
}

// Sandbox is always empty on Windows.
func Sandbox(Options) string { return "" }

// Marked is always false on Windows.
func Marked(Options) bool { return false }

// GrantDocker does nothing on Windows.
func GrantDocker(Options) (bool, error) { return false, nil }

// RevokeDocker is not used on Windows.
func RevokeDocker(Options) (bool, error) { return false, nil }
