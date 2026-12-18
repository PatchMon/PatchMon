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
	if body["state"] != "active" || licence == nil || licence["licence_id"] != "lic_x" {
		t.Fatalf("status body %s", raw)
	}
}
