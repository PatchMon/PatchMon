package msp

import (
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestTheCeilingCoversWhatTheViewsLetAClientUserHold(t *testing.T) {
	ceiling := store.ClientUserCeiling()
	shown := strings.Fields(clientPermissions)
	for p := range actionPermissions() {
		shown = append(shown, p)
	}
	if len(shown) == 0 {
		t.Fatal("no permissions to compare")
	}
	for _, p := range shown {
		if !middleware.HasPermission(ceiling, p) {
			t.Errorf("client users can hold %s, but acting on them does not need it", p)
		}
	}
}
