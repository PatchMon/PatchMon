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
