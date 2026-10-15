package handler

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"golang.org/x/text/unicode/norm"
)

func loadPackageMetadataFixture(t *testing.T) ([]store.ReportPackage, string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "package_metadata_fixture.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Input        []store.ReportPackage `json:"input"`
		ExpectedHash string                `json:"expected_hash"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	return f.Input, f.ExpectedHash
}

func TestPackageMetadataFixtureMatchesAgent(t *testing.T) {
	pkgs, want := loadPackageMetadataFixture(t)
	if got, err := CanonicalPackagesHash(pkgs); err != nil || got != want {
		t.Fatalf("hash = %s (%v), want %s", got, err, want)
	}
}

func TestPackageMetadataHashIsNFCInvariant(t *testing.T) {
	pkgs, want := loadPackageMetadataFixture(t)
	for i := range pkgs {
		pkgs[i].DeprecationReason = norm.NFC.String(pkgs[i].DeprecationReason)
	}
	if got, _ := CanonicalPackagesHash(pkgs); got != want {
		t.Errorf("NFC deprecationReason changed the hash: %s", got)
	}
}

func TestPackageMetadataChangesHash(t *testing.T) {
	pkgs, want := loadPackageMetadataFixture(t)
	for i := range pkgs {
		pkgs[i].Homepage, pkgs[i].Deprecated, pkgs[i].Disabled = "", false, false
		pkgs[i].DeprecationReason, pkgs[i].AutoUpdates, pkgs[i].InstalledOnRequest = "", false, nil
	}
	if got, _ := CanonicalPackagesHash(pkgs); got == want {
		t.Error("stripping metadata did not change the hash")
	}
}

func TestBarePackageHashRowHasNoMetadataKeys(t *testing.T) {
	b, err := json.Marshal(PackageHashRow{Name: "curl"})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"homepage", "deprecated", "disabled", "deprecationReason", "autoUpdates", "installedOnRequest"} {
		if strings.Contains(string(b), `"`+k+`"`) {
			t.Errorf("bare row encodes %q: %s", k, b)
		}
	}
}
