package store

import "testing"

func TestSoftwareUpdateItemsMustBeConfirmedWithAVersion(t *testing.T) {
	for _, c := range []struct {
		item AgentItemReport
		ok   bool
	}{
		{AgentItemReport{Kind: PatchItemKindSoftwareUpdate, ID: "Command Line Tools for Xcode 26.6-26.6", Version: "26.6", Status: PatchItemStatusConfirmed}, true},
		{AgentItemReport{Kind: PatchItemKindSoftwareUpdate, ID: "Command Line Tools for Xcode 26.6-26.6", Version: "26.6", Status: "installed"}, false},
		{AgentItemReport{Kind: PatchItemKindSoftwareUpdate, ID: "Command Line Tools for Xcode 26.6-26.6", Status: PatchItemStatusConfirmed}, false},
		{AgentItemReport{Kind: PatchItemKindSoftwareUpdate, ID: "bad\nlabel", Version: "1", Status: PatchItemStatusConfirmed}, false},
		{AgentItemReport{Kind: PatchItemKindWinget, ID: "7zip.7zip", Status: PatchItemStatusConfirmed}, false},
	} {
		_, err := normaliseAgentItems([]AgentItemReport{c.item})
		if (err == nil) != c.ok {
			t.Errorf("%+v: %v", c.item, err)
		}
	}
}
