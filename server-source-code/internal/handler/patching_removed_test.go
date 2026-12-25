package handler

import (
	"slices"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

func TestPatchRunResponseNamesRemovedPackages(t *testing.T) {
	m := patchRunToResponse(&db.GetPatchRunByIDRow{ShellOutput: "[patchmon] Packages to be removed: oldlib, libold\n"})
	if got, _ := m["packages_removed"].([]string); !slices.Equal(got, []string{"oldlib", "libold"}) {
		t.Errorf("packages_removed = %v", m["packages_removed"])
	}
	if _, ok := patchRunToResponse(&db.GetPatchRunByIDRow{ShellOutput: "Setting up app (2) ...\n"})["packages_removed"]; ok {
		t.Error("packages_removed is present on a run that removed nothing")
	}
}
