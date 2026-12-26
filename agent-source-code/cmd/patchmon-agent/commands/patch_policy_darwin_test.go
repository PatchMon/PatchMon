//go:build darwin

package commands

import (
	"strings"
	"testing"

	"patchmon-agent/ee/macpackages"
)

func TestMacPatchRunObeysReportOnly(t *testing.T) {
	mu, posts := fakeOutputServer(t)
	rootAgent(t, "mode: report-only\n")
	err := runPatchMacOS(testRunID, "patch_package", []string{"patchmon-test-no-such-package"}, false, macpackages.MacOSPatchScope{})
	if err == nil || !strings.Contains(err.Error(), "report-only") {
		t.Fatalf("runPatchMacOS = %v, want the policy's refusal", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(*posts) != 1 || (*posts)[0].Stage != "failed" || !strings.Contains((*posts)[0].ErrorMessage, "patching was refused") {
		t.Fatalf("posts = %+v, want one failed report with the policy's text", *posts)
	}
}
