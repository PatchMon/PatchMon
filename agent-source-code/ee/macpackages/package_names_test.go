package macpackages

import (
	"reflect"
	"testing"

	"patchmon-agent/ee/macos"
)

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
