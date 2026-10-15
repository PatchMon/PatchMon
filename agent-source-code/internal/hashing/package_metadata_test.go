package hashing

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"patchmon-agent/pkg/models"
)

// The server asserts the same expected_hash from its byte-identical copy of
// this fixture; change both sides together.
func TestPackageMetadataFixtureHash(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "package_metadata_fixture.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Input        []models.Package `json:"input"`
		ExpectedHash string           `json:"expected_hash"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	got, err := PackagesHash(f.Input)
	if err != nil {
		t.Fatal(err)
	}
	if got != f.ExpectedHash {
		t.Errorf("package metadata hash drift: agent=%s fixture=%s", got, f.ExpectedHash)
	}

	composed := append([]models.Package(nil), f.Input...)
	composed[0].DeprecationReason = "unsupported, since 2026-10-28 (caf\u00e9)"
	if h, _ := PackagesHash(composed); h != got {
		t.Error("deprecationReason must be NFC-normalised")
	}

	plain := make([]models.Package, 0, len(f.Input))
	for _, p := range f.Input {
		p.Homepage, p.Deprecated, p.Disabled, p.DeprecationReason, p.AutoUpdates, p.InstalledOnRequest = "", false, false, "", false, nil
		plain = append(plain, p)
	}
	stripped, err := PackagesHash(plain)
	if err != nil {
		t.Fatal(err)
	}
	if stripped == got {
		t.Error("metadata must change the packages hash")
	}
}

func TestPackageHashRowOmitsEmptyMetadata(t *testing.T) {
	b, err := json.Marshal(PackageHashRow{Name: "curl"})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"name":"curl","description":"","category":"","currentVersion":"","availableVersion":"","needsUpdate":false,"isSecurityUpdate":false,"sourceRepository":"","wuaGuid":"","wuaKb":"","wuaSeverity":"","wuaCategories":null,"wuaSupportUrl":"","wuaRevisionNumber":0}`
	if string(b) != want {
		t.Errorf("non-macOS row encoding changed:\n got %s\nwant %s", b, want)
	}
}
