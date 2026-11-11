//go:build !windows

package commands

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"patchmon-agent/internal/release"
)

func fakeAgent(t *testing.T, reports string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "patchmon-agent.new")
	script := "#!/bin/sh\ncase \"$1\" in check-version) exit 0 ;; --version) echo 'PatchMon Agent v" + reports + "' ;; esac\n"
	if err := os.WriteFile(p, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestValidateNewAgentRequiresTheSignedVersion(t *testing.T) {
	p := fakeAgent(t, "2.2.1")
	if _, err := validateNewAgent(p, "2.2.0", true); err == nil || !strings.Contains(err.Error(), "update refused") {
		t.Fatalf("err = %v, want a refusal", err)
	}
	if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the refused binary was left in place: %v", err)
	}

	p = fakeAgent(t, "2.2.0")
	if got, err := validateNewAgent(p, "2.2.0", true); err != nil || got != "2.2.0" {
		t.Fatalf("matching signed version: got %q err %v", got, err)
	}

	p = fakeAgent(t, "2.2.1")
	if got, err := validateNewAgent(p, "2.2.0", false); err != nil || got != "2.2.1" {
		t.Fatalf("unsigned path: got %q err %v, want the reported version", got, err)
	}
}

func plantKeyState(t *testing.T, c *inProcessCase) string {
	t.Helper()
	if err := os.MkdirAll(c.f.store.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(map[string]any{
		"format":   1,
		"revoked":  []string{},
		"endorsed": []map[string]string{{"track": release.TrackRelease, "key": c.key, "root": release.EncodePublicKey(c.f.rootPub)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(c.f.store.Dir, "keys.state")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPlantedKeyStateInAnOpenDirIsRefused(t *testing.T) {
	c := newInProcessCase(t, "2.1.7")
	plantKeyState(t, c)
	if err := os.Chmod(c.f.store.Dir, 0o770); err != nil {
		t.Fatal(err)
	}
	_, err := verifyUpdateInProcess(c.data, c.sign(t, runtime.GOOS, runtime.GOARCH, "99.0.0", c.data), "")
	if err == nil || !strings.Contains(err.Error(), "key state cannot be trusted") {
		t.Fatalf("err = %v, want the planted endorsement refused", err)
	}
}

func TestPlantedKeyStateOwnedByAnotherUserIsRefused(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("needs root to give the planted files another owner")
	}
	for _, target := range []string{"file", "dir"} {
		t.Run(target, func(t *testing.T) {
			c := newInProcessCase(t, "2.1.7")
			p := plantKeyState(t, c)
			if target == "dir" {
				p = c.f.store.Dir
			}
			if err := os.Lchown(p, 65534, 65534); err != nil {
				t.Fatal(err)
			}
			_, err := verifyUpdateInProcess(c.data, c.sign(t, runtime.GOOS, runtime.GOARCH, "99.0.0", c.data), "")
			if err == nil || !strings.Contains(err.Error(), "key state cannot be trusted") {
				t.Fatalf("err = %v, want the planted endorsement refused", err)
			}
		})
	}
}
