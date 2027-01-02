package packages

import (
	"io"
	"testing"

	"patchmon-agent/ee/macpackages"
	"patchmon-agent/pkg/models"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
)

func TestCombinePackageData(t *testing.T) {
	tests := []struct {
		name               string
		installedPackages  map[string]models.Package
		upgradablePackages []models.Package
		expectedCount      int
		expectedUpgradable int
	}{
		{
			name: "merge installed and upgradable",
			installedPackages: map[string]models.Package{
				"vim":  {Name: "vim", CurrentVersion: "2:8.2.3995-1ubuntu2.16", Description: "Vi IMproved"},
				"bash": {Name: "bash", CurrentVersion: "5.1-6ubuntu1"},
				"curl": {Name: "curl", CurrentVersion: "7.81.0-1ubuntu1.15"},
			},
			upgradablePackages: []models.Package{
				{
					Name:             "vim",
					CurrentVersion:   "2:8.2.3995-1ubuntu2.16",
					AvailableVersion: "2:8.2.3995-1ubuntu2.17",
					NeedsUpdate:      true,
				},
			},
			expectedCount:      3,
			expectedUpgradable: 1,
		},
		{
			name:               "empty inputs",
			installedPackages:  map[string]models.Package{},
			upgradablePackages: []models.Package{},
			expectedCount:      0,
			expectedUpgradable: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := CombinePackageData(tt.installedPackages, tt.upgradablePackages)
			assert.Equal(t, tt.expectedCount, len(result))

			upgradable := 0
			for _, pkg := range result {
				if pkg.NeedsUpdate {
					upgradable++
				}
			}
			assert.Equal(t, tt.expectedUpgradable, upgradable)

			// Verify description is preserved for upgradable packages (vim has Description from installed)
			if tt.name == "merge installed and upgradable" {
				for _, pkg := range result {
					if pkg.Name == "vim" {
						assert.Equal(t, "Vi IMproved", pkg.Description, "upgradable package should inherit description from installed")
						break
					}
				}
			}
		})
	}
}

func TestDedupePackageNames(t *testing.T) {
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	in := []models.Package{
		{Name: "curl", Category: macpackages.BrewKindFormula},
		{Name: "Safari", Category: macpackages.MacOSCategoryUpdate},
		{Name: "curl", Category: macpackages.BrewKindCask},
		{Name: "wget"},
	}
	got := dedupePackageNames(logger, in)
	if len(got) != 3 || got[0].Category != macpackages.BrewKindFormula || got[2].Name != "wget" {
		t.Fatalf("got %+v", got)
	}
}
