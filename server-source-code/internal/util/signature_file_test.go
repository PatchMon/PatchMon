package util

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadSignatureFile(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "patchmon-agent-linux-amd64")
	if got := ReadSignatureFile(bin); got != "" {
		t.Fatalf("missing signature gave %q", got)
	}
	if err := os.WriteFile(bin+".sig", []byte("patchmon-agent-signature-v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ReadSignatureFile(bin); got != "patchmon-agent-signature-v1\n" {
		t.Fatalf("got %q", got)
	}
	if err := os.WriteFile(bin+".sig", []byte(strings.Repeat("x", MaxSignatureFileBytes+1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ReadSignatureFile(bin); got != "" {
		t.Fatal("oversized signature served")
	}
}

func TestReadKeyBundle(t *testing.T) {
	dir := t.TempDir()
	if got := ReadKeyBundle(dir); got != "" {
		t.Fatalf("missing bundle gave %q", got)
	}
	p := filepath.Join(dir, "keys.bundle")
	if err := os.WriteFile(p, []byte("patchmon-keys-v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ReadKeyBundle(dir); got != "patchmon-keys-v1\n" {
		t.Fatalf("got %q", got)
	}
	if err := os.WriteFile(p, []byte(strings.Repeat("x", MaxKeyBundleBytes+1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ReadKeyBundle(dir); got != "" {
		t.Fatal("oversized bundle served")
	}
	_ = os.Remove(p)
	if err := os.Symlink("/etc/hostname", p); err != nil {
		t.Fatal(err)
	}
	if got := ReadKeyBundle(dir); got != "" {
		t.Fatal("symlinked bundle served")
	}
}
