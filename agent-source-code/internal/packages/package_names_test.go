package packages

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"patchmon-agent/internal/macos"
	"patchmon-agent/pkg/models"

	"github.com/sirupsen/logrus"
	"github.com/sirupsen/logrus/hooks/test"
)

// Captured from apt 2.6.2 and 3.0.4 with a local repository whose Release fields span lines.
const aptMultilineRelease = `Inst pmtest [1.0] (2.0 Evil
 Inst -oPM::Marker=1 [1] (2 x [all]):9
 Inst -oPM::Ver=1 [1] (2 x [all])/st
 Inst looks-valid [1] (2 x [all]) [all])
Conf pmtest (2.0 Evil
 Inst -oPM::Marker=1 [1] (2 x [all]):9
`

func updateNames(pkgs []models.Package) []string {
	out := []string{}
	for _, p := range pkgs {
		out = append(out, p.Name)
	}
	return out
}

func TestParseAPTUpgradeReadsOnlyRowsAtColumnZero(t *testing.T) {
	m := NewAPTManager(logrus.New(), CacheRefreshConfig{})
	if got := updateNames(m.parseAPTUpgrade(aptMultilineRelease)); !slices.Equal(got, []string{"pmtest"}) {
		t.Errorf("got %q, want only pmtest", got)
	}
}

func TestParseAPTUpgradeNames(t *testing.T) {
	m := NewAPTManager(logrus.New(), CacheRefreshConfig{})
	for name, want := range map[string]bool{
		"libc6:i386": true, "g++": true, "libstdc++6": true, "python3.11": true, "0ad": true, "ttf-mscorefonts-installer": true, "Vendor_Agent": true,
		"-oPM::Marker=1": false, "--option": false, "-": false, "a/b": false, "../x.deb": false, "a=1": false, "libc6:-x": false,
	} {
		out := m.parseAPTUpgrade("Inst " + name + " [1:1.0~rc1+b1] (1:1.0+b2 Debian:12/stable [amd64])\n")
		if got := len(out) == 1 && out[0].Name == name && out[0].AvailableVersion == "1:1.0+b2"; got != want {
			t.Errorf("%q accepted = %v, want %v (%+v)", name, got, want, out)
		}
	}
}

func TestParseAPTUpgradeWarnsOncePerRefusedName(t *testing.T) {
	logger, hook := test.NewNullLogger()
	m := NewAPTManager(logger, CacheRefreshConfig{})
	const row = " [1.0] (2.0 Debian:12/stable [amd64])\n"
	out := strings.Repeat("Inst -oPM::Marker=1"+row, 2) + "Inst jq" + row + "Inst a/b" + row
	for run := 1; run <= 2; run++ {
		hook.Reset()
		if got := updateNames(m.parseAPTUpgrade(out)); !slices.Equal(got, []string{"jq"}) {
			t.Errorf("run %d reported %q, want only jq", run, got)
		}
		var warned []string
		for _, e := range hook.AllEntries() {
			if e.Level == logrus.WarnLevel {
				warned = append(warned, fmt.Sprint(e.Data["package"]))
			}
		}
		if want := []string{"-oPM::Marker=1", "a/b"}; !slices.Equal(warned, want) {
			t.Errorf("run %d warned about %q, want %q", run, warned, want)
		}
	}
}

// Captured from yum 3.4.3 on CentOS 7, dnf 4.14 on Rocky 9 and dnf5 5.2.18 on Fedora 43.
var checkUpdateObsoletes = map[string]string{
	"yum": `Loaded plugins: fastestmirror, ovl
Loading mirror speeds from cached hostfile

Pm_Cap+x.y.noarch                      1:2.0~rc1-1                     evil     
pmboth.noarch                          2.0-1                           evil     
Obsoleting Packages
--pmmarker=1.noarch                    1.0-1                           evil     
    pmold.noarch                       1.0-1                           installed
pmboth.noarch                          2.0-1                           evil     
    pmold2.noarch                      1.0-1                           installed
`,
	"dnf": `evil                                            633 kB/s | 1.1 kB     00:00    

Pm_Cap+x.y.noarch                       1:2.0~rc1-1                      evil   
pmboth.noarch                           2.0-1                            evil   
Obsoleting Packages
--pmmarker=1.noarch                     1.0-1                            evil   
    pmold.noarch                        1.0-1                            @System
pmboth.noarch                           2.0-1                            evil   
    pmold2.noarch                       1.0-1                            @System
`,
	"dnf5": `Pm_Cap+x.y.noarch 1:2.0~rc1-1 avail
pmboth.noarch     2.0-1       avail

Obsoleting packages
pmboth.noarch     2.0-1       avail
    pmold2.noarch 1.0-1       <unknown>
`,
}

func TestParseUpgradablePackagesStopsAtObsoletes(t *testing.T) {
	installed := map[string]models.Package{}
	for name, v := range map[string]string{"Pm_Cap+x.y": "1:1.0-1", "pmboth": "1.0-1", "pmold": "1.0-1", "pmold2": "1.0-1"} {
		installed[name] = models.Package{Name: name, CurrentVersion: v}
	}
	for tool, out := range checkUpdateObsoletes {
		t.Run(tool, func(t *testing.T) {
			m := NewDNFManager(logrus.New())
			got := updateNames(m.parseUpgradablePackages(out, "patchmon-no-such-command", installed, nil))
			if want := []string{"Pm_Cap+x.y", "pmboth"}; !slices.Equal(got, want) {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}

func TestPlanMacOSPatchSkipsNamesThatReadAsOptions(t *testing.T) {
	inv := MacOSInventory{
		Brew: BrewInventory{Items: map[string]BrewItem{
			"formula:--x": {Name: "--x", ShortName: "--x", Kind: BrewKindFormula, Outdated: true},
			"formula:jq":  {Name: "jq", ShortName: "jq", Kind: BrewKindFormula, Outdated: true},
		}},
		SoftwareUpdates: []macos.SoftwareUpdate{{Label: "--all"}, {Label: "Safari 27.1-1"}},
	}
	plan := PlanMacOSPatch(inv, true, nil)
	if len(plan.Formulae) != 1 || plan.Formulae[0].Name != "jq" {
		t.Errorf("formulae: %+v", plan.Formulae)
	}
	if len(plan.SoftwareUpdates) != 1 || plan.SoftwareUpdates[0].Name != "Safari 27.1-1" {
		t.Errorf("software updates: %+v", plan.SoftwareUpdates)
	}
	var skipped []string
	for _, s := range plan.Skipped {
		skipped = append(skipped, s.Name)
	}
	if !reflect.DeepEqual(skipped, []string{"--x", "--all"}) {
		t.Errorf("skipped: %q", skipped)
	}
}
