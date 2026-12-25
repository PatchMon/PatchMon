package mscp

import (
	"context"
	"testing"
)

func TestZshExecutorLimitsOutput(t *testing.T) {
	out, code, err := zshExecutor(context.Background(), "/usr/bin/head -c 3000000 /dev/zero | /usr/bin/tr '\\0' a; exit 3", nil)
	if err != nil || code != 3 {
		t.Fatalf("exit %d, %v", code, err)
	}
	if len(out) != maxCheckOutput {
		t.Errorf("kept %d bytes, want %d", len(out), maxCheckOutput)
	}
}
