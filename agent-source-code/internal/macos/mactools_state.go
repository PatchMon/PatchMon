package macos

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// Install states reported for Homebrew and mas.
const (
	ToolInstalled  = "installed"
	ToolInstalling = "installing"
	ToolFailed     = "failed"
	ToolMissing    = "missing"
)

const macToolsRetryAfter = 24 * time.Hour

// MacToolsStatus is the Homebrew and mas install state shown in status.json.
type MacToolsStatus struct {
	Requested bool
	Homebrew  string
	Mas       string
	LastError string
}

// MacToolsInstaller installs Homebrew and mas when requested. Its dependencies
// are fields so the state machine can be tested without touching the system.
type MacToolsInstaller struct {
	BrewPresent     func() bool
	MasPresent      func() bool
	ConsoleUser     func() (ConsoleUser, error)
	InstallHomebrew func(context.Context) error
	InstallMas      func(context.Context) error
	Now             func() time.Time
	FailurePath     string
	OnStatus        func(MacToolsStatus)
}

type macToolsFailure struct {
	At    time.Time `json:"at"`
	Error string    `json:"error"`
}

// Snapshot reports the current state without installing anything.
func (m *MacToolsInstaller) Snapshot(requested bool) MacToolsStatus {
	st := MacToolsStatus{Requested: requested, Homebrew: ToolMissing, Mas: ToolMissing}
	if m.BrewPresent() {
		st.Homebrew = ToolInstalled
	}
	if m.MasPresent() {
		st.Mas = ToolInstalled
	}
	if f, ok := m.readFailure(); ok && requested {
		st.LastError = f.Error
		if st.Homebrew != ToolInstalled {
			st.Homebrew = ToolFailed
		} else if st.Mas != ToolInstalled {
			st.Mas = ToolFailed
		}
	}
	return st
}

// Run installs whatever is missing. It does nothing within 24 h of a failure,
// and defers Homebrew until someone is logged in, because the pkg installs for
// the console user.
func (m *MacToolsInstaller) Run(ctx context.Context) MacToolsStatus {
	st := m.Snapshot(true)
	if st.Homebrew == ToolInstalled && st.Mas == ToolInstalled {
		m.clearFailure()
		st.LastError = ""
		m.emit(st)
		return st
	}
	if f, ok := m.readFailure(); ok && m.Now().Sub(f.At) < macToolsRetryAfter {
		m.emit(st)
		return st
	}
	st.LastError = ""

	if st.Homebrew != ToolInstalled {
		if _, err := m.ConsoleUser(); err != nil {
			st.Homebrew, st.Mas = ToolMissing, ToolMissing
			st.LastError = "waiting for a user to log in to install Homebrew"
			m.emit(st)
			return st
		}
		st.Homebrew = ToolInstalling
		m.emit(st)
		if err := m.InstallHomebrew(ctx); err != nil || !m.BrewPresent() {
			if err == nil {
				err = errors.New("the Homebrew installer finished but brew is not present")
			}
			st.Homebrew = ToolFailed
			return m.fail(st, err)
		}
		st.Homebrew = ToolInstalled
	}

	if st.Mas != ToolInstalled {
		st.Mas = ToolInstalling
		m.emit(st)
		if err := m.InstallMas(ctx); err != nil || !m.MasPresent() {
			if err == nil {
				err = errors.New("brew install mas finished but mas is not present")
			}
			st.Mas = ToolFailed
			return m.fail(st, err)
		}
		st.Mas = ToolInstalled
	}
	m.clearFailure()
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

// MasPresent reports whether mas exists at a trusted location.
func MasPresent() bool {
	for _, p := range masCandidates {
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
			return true
		}
	}
	return false
}

// CommandLineToolsInstalled reports whether Xcode or the Command Line Tools are
// installed, without triggering the install prompt.
func CommandLineToolsInstalled() bool {
	out, err := runOutput(quickTimeout, "/usr/bin/xcode-select", "-p")
	return err == nil && len(out) > 0
}
