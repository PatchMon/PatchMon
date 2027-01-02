package macos

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// Install states reported for Homebrew.
const (
	ToolInstalled  = "installed"
	ToolInstalling = "installing"
	ToolFailed     = "failed"
	ToolMissing    = "missing"
)

const (
	macToolsRetryAfter    = 24 * time.Hour
	macToolsRateLimitWait = time.Hour
)

// MacToolsStatus is the Homebrew install state shown in status.json.
type MacToolsStatus struct {
	Requested bool
	Homebrew  string
	LastError string
}

// MacToolsInstaller installs Homebrew when requested. Its dependencies are
// fields so the state machine can be tested without touching the system.
type MacToolsInstaller struct {
	BrewPresent     func() bool
	ConsoleUser     func() (ConsoleUser, error)
	IsAdmin         func(ConsoleUser) bool
	InstallHomebrew func(context.Context) error
	Now             func() time.Time
	FailurePath     string
	OnStatus        func(MacToolsStatus)
}

type macToolsFailure struct {
	At      time.Time `json:"at"`
	RetryAt time.Time `json:"retry_at"`
	Error   string    `json:"error"`
}

func (f macToolsFailure) blocks(now time.Time) bool {
	if !f.RetryAt.IsZero() {
		return now.Before(f.RetryAt)
	}
	return now.Sub(f.At) < macToolsRetryAfter
}

// Snapshot reports the current state without installing anything.
func (m *MacToolsInstaller) Snapshot(requested bool) MacToolsStatus {
	st := MacToolsStatus{Requested: requested, Homebrew: ToolMissing}
	if m.BrewPresent() {
		st.Homebrew = ToolInstalled
	}
	if f, ok := m.readFailure(); ok && requested && st.Homebrew != ToolInstalled {
		st.LastError = f.Error
		if f.RetryAt.IsZero() {
			st.Homebrew = ToolFailed
		}
	}
	return st
}

// Run installs Homebrew when it is missing. It does nothing within 24 h of a failure,
// and defers Homebrew until someone is logged in, because the pkg installs for
// the console user.
func (m *MacToolsInstaller) Run(ctx context.Context) MacToolsStatus {
	st := m.Snapshot(true)
	if m.BrewPresent() {
		m.clearFailure()
		st = m.Snapshot(true)
		m.emit(st)
		return st
	}
	if f, ok := m.readFailure(); ok && f.blocks(m.Now()) {
		m.emit(st)
		return st
	}
	st.LastError = ""

	cu, err := m.ConsoleUser()
	if err != nil {
		return m.deferred(st, "waiting for a user to log in to install Homebrew")
	}
	if !m.IsAdmin(cu) {
		return m.deferred(st, "waiting for an administrator to log in to install Homebrew")
	}
	st.Homebrew = ToolInstalling
	m.emit(st)
	err = m.InstallHomebrew(ctx)
	switch {
	case errors.Is(err, ErrInstallDeferred):
		return m.deferred(st, err.Error())
	case errors.Is(err, ErrRateLimited):
		st.Homebrew = ToolMissing
		st.LastError = err.Error() + "; retrying in an hour"
		m.writeFailure(macToolsFailure{At: m.Now(), RetryAt: m.Now().Add(macToolsRateLimitWait), Error: st.LastError})
		m.emit(st)
		return st
	case err == nil && !m.BrewPresent():
		err = errors.New("the Homebrew installer finished but brew is not present")
	}
	if err != nil {
		st.Homebrew = ToolFailed
		return m.fail(st, err)
	}
	st.Homebrew = ToolInstalled
	m.clearFailure()
	m.emit(st)
	return st
}

func (m *MacToolsInstaller) deferred(st MacToolsStatus, reason string) MacToolsStatus {
	st.Homebrew = ToolMissing
	st.LastError = reason
	m.emit(st)
	return st
}

func (m *MacToolsInstaller) fail(st MacToolsStatus, err error) MacToolsStatus {
	st.LastError = err.Error()
	m.writeFailure(macToolsFailure{At: m.Now(), Error: st.LastError})
	m.emit(st)
	return st
}

func (m *MacToolsInstaller) emit(st MacToolsStatus) {
	if m.OnStatus != nil {
		m.OnStatus(st)
	}
}

func (m *MacToolsInstaller) readFailure() (macToolsFailure, bool) {
	data, err := readCapped(m.FailurePath, 64<<10)
	if err != nil {
		return macToolsFailure{}, false
	}
	var f macToolsFailure
	if json.Unmarshal(data, &f) != nil || f.At.IsZero() {
		return macToolsFailure{}, false
	}
	return f, true
}

func (m *MacToolsInstaller) writeFailure(f macToolsFailure) {
	data, err := json.Marshal(f)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(m.FailurePath), 0o750); err != nil {
		return
	}
	_ = os.WriteFile(m.FailurePath, data, 0o600)
}

func (m *MacToolsInstaller) clearFailure() {
	_ = os.Remove(m.FailurePath)
}

// HomebrewPresent reports whether brew exists at a trusted location.
func HomebrewPresent() bool {
	for _, p := range []string{"/opt/homebrew/bin/brew", "/usr/local/bin/brew"} {
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
			return true
		}
	}
	return false
}
