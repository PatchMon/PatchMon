package packages

import (
	"encoding/json"
	"os"
	"testing"
)

// The server tests its own rule against the same file, so that it counts what Patch all installs.
func TestPatchAllLeavesOutWhatTheServerSays(t *testing.T) {
	raw, err := os.ReadFile("testdata/patch_all_left_out.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		wuaUpdate
		Name         string `json:"name"`
		ReportedType string `json:"reported_type"`
		LeftOut      string `json:"left_out"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil || len(cases) == 0 {
		t.Fatalf("%d cases, %v", len(cases), err)
	}
	for _, c := range cases {
		if got := patchAllEligible(c.wuaUpdate); got != (c.LeftOut == "") {
			t.Errorf("%s: Patch all takes it: %v, the file says left out as %q", c.Name, got, c.LeftOut)
		}
		if got := wuaUpdateType(c.Type, c.CategoryIDs); got != c.ReportedType {
			t.Errorf("%s: reported as %s, the file says %s", c.Name, got, c.ReportedType)
		}
	}
}
