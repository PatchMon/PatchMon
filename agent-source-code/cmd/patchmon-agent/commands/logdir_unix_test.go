//go:build !windows

package commands

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestLogFileUnsafe(t *testing.T) {
	dir := t.TempDir()
	regular := filepath.Join(dir, "agent.log")
	if err := os.WriteFile(regular, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.log")
	if err := os.Symlink(regular, link); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(dir, "fifo.log")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "other")
	if err := os.WriteFile(other, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	hard := filepath.Join(dir, "hard.log")
	if err := os.Link(other, hard); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{
		filepath.Join(dir, "missing.log"): false,
		link:                              true,
		fifo:                              true,
		hard:                              true,
		dir:                               true,
		regular:                           os.Geteuid() != 0,
	} {
		if got := logFileUnsafe(path); got != want {
			t.Errorf("logFileUnsafe(%s) = %v, want %v", filepath.Base(path), got, want)
		}
	}
}

func TestLogDirForeignOwnedRefusesAWritableDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if !logDirForeignOwned(dir) {
		t.Error("a group and world writable log directory was trusted")
	}
}

func TestRootAgentDoesNotOpenAFIFOAtTheLogPath(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root: only a root agent checks the log file before opening it")
	}
	dir := t.TempDir()
	logs := filepath.Join(dir, "logs")
	if err := os.Mkdir(logs, 0o750); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(logs, "patchmon-agent.log")
	if err := syscall.Mkfifo(logPath, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "config.yml")
	if err := os.WriteFile(cfg, []byte("log_file: "+logPath+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	prevLogger, prevCfg, prevFile := logger, cfgManager, configFile
	t.Cleanup(func() { logger, cfgManager, configFile = prevLogger, prevCfg, prevFile })
	configFile = cfg
	done := make(chan struct{})
	go func() {
		initialiseAgent()
		logger.Info("written while a FIFO sits at the log path")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the root agent blocked opening a FIFO at the log path")
	}
	if logger.Out != os.Stderr {
		t.Errorf("logger output = %T, want stderr", logger.Out)
	}
}
