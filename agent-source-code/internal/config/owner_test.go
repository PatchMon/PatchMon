//go:build !windows

package config

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

const foreignUID, foreignGID = 4242, 4243

func ownerOf(t *testing.T, p string) (int, int) {
	t.Helper()
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	st := info.Sys().(*syscall.Stat_t)
	return int(st.Uid), int(st.Gid)
}

func TestMigrationRewriteKeepsAgentOwnership(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yml")
	if err := os.WriteFile(cfgPath, []byte("patchmon_server: https://pm\nconfig_version: 2.0.0\nhost_id: \"bad id!\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() == 0 {
		if err := os.Chown(cfgPath, foreignUID, foreignGID); err != nil {
			t.Fatal(err)
		}
	}
	wantUID, wantGID := ownerOf(t, cfgPath)

	m := New()
	m.SetConfigFile(cfgPath)
	if err := m.LoadConfig(); err != nil {
		t.Fatal(err)
	}
	if m.GetConfig().HostID != "" {
		t.Fatal("migration did not run")
	}
	if uid, gid := ownerOf(t, cfgPath); uid != wantUID || gid != wantGID {
		t.Fatalf("rewrite changed owner to %d:%d, want %d:%d", uid, gid, wantUID, wantGID)
	}
	if info, _ := os.Stat(cfgPath); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode().Perm())
	}
}

func TestRootIgnoresPathsFromAnAgentOwnedConfig(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to own a file as another user")
	}
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yml")
	evil := filepath.Join(dir, "evil")
	if err := os.WriteFile(cfgPath, []byte("patchmon_server: https://pm\nlog_file: "+evil+"\ncredentials_file: /etc/shadow\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(cfgPath, foreignUID, foreignGID); err != nil {
		t.Fatal(err)
	}
	m := New()
	m.SetConfigFile(cfgPath)
	if err := m.LoadConfig(); err != nil {
		t.Fatal(err)
	}
	_, creds, logFile := getDefaultPaths()
	if m.GetConfig().LogFile != logFile || m.GetConfig().CredentialsFile != creds {
		t.Fatalf("paths not pinned: %q %q", m.GetConfig().LogFile, m.GetConfig().CredentialsFile)
	}
}

func TestPrivsepHostRefusesSymlinkedConfig(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to own the conversion marker")
	}
	dir := t.TempDir()
	marker := filepath.Join(dir, ".privsep")
	if err := os.WriteFile(marker, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	prev := privsepMarker
	privsepMarker = marker
	t.Cleanup(func() { privsepMarker = prev })

	target := filepath.Join(dir, "real.yml")
	if err := os.WriteFile(target, []byte("patchmon_server: https://pm\nlog_file: /tmp/x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "config.yml")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	m := New()
	m.SetConfigFile(link)
	if err := m.LoadConfig(); err == nil {
		t.Fatal("symlinked config loaded on a converted host")
	}
	m = New()
	m.SetConfigFile(target)
	if err := m.LoadConfig(); err != nil {
		t.Fatal(err)
	}
	if _, _, logFile := getDefaultPaths(); m.GetConfig().LogFile != logFile {
		t.Fatal("log_file not pinned on a converted host")
	}
}
