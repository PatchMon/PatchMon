package license

import (
	"encoding/json"
	"testing"
)

func TestStatusJSONFieldNamesThePlatformReads(t *testing.T) {
	n := 25
	raw, err := json.Marshal(&Status{State: StateActive, Licence: &StatusLicence{LicenceID: "lic_x"}, Seats: map[string]any{"licence_max_hosts": &n}})
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	licence, _ := body["licence"].(map[string]any)
	seats, _ := body["seats"].(map[string]any)
	if body["state"] != "active" || licence == nil || licence["licence_id"] != "lic_x" || seats == nil || seats["licence_max_hosts"] != float64(25) {
		t.Fatalf("status body %s", raw)
	}
}

func TestStatusJSONCarriesSupportTierAndMacs(t *testing.T) {
	tier := "standard"
	raw, err := json.Marshal(&Status{SupportTier: &tier, Seats: map[string]any{"macos_agents": 2}})
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	seats, _ := body["seats"].(map[string]any)
	if body["support_tier"] != "standard" || seats["macos_agents"] != float64(2) {
		t.Fatalf("status body %s", raw)
	}
	raw, _ = json.Marshal(&Status{})
	if err := json.Unmarshal(raw, &body); err != nil || body["support_tier"] != nil {
		t.Fatalf("empty status support_tier %v", body["support_tier"])
	}
}
