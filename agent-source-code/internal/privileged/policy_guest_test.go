package privileged

import (
	"strings"
	"testing"
)

func TestGuestInventoryPolicy(t *testing.T) {
	cases := []struct {
		yaml string
		ok   bool
	}{
		{"mode: full\n", true},
		{"allow_guest_inventory: false\n", false},
		{"mode: security-only\n", false},
		{"mode: security-only\nallow_guest_inventory: true\n", true},
		{"mode: report-only\n", false},
		{"mode: report-only\nallow_guest_inventory: true\n", true},
		{"allow_guest_inventory: \"true\"\n", false},
		{"allow_guest_inventory: 1\n", false},
		{"mode: [\n", false},
		{string(DefaultPolicyYAML(false, false)), true},
	}
	for _, c := range cases {
		p, _ := ParsePolicy([]byte(c.yaml))
		if err := p.CheckGuestInventory(); (err == nil) != c.ok {
			t.Errorf("%q: %v, want ok %t", c.yaml, err, c.ok)
		}
		if got := p.Effective(true).AllowGuestInventory; got != c.ok {
			t.Errorf("%q: reported %t, want %t", c.yaml, got, c.ok)
		}
	}
	if DefaultPolicy().CheckGuestInventory() != nil {
		t.Error("a host without policy.yaml lists its guests")
	}
}

func TestGuestListTakesNoFields(t *testing.T) {
	if _, err := ReadRequest(strings.NewReader(`{"op":"guest.list"}` + "\n")); err != nil {
		t.Fatal(err)
	}
	for _, extra := range []string{`"packages":["x"]`, `"version":"1"`, `"dry_run":true`, `"guest":{"external_id":"104"}`, `"node":"pve2"`} {
		if _, err := ReadRequest(strings.NewReader(`{"op":"guest.list",` + extra + "}\n")); err == nil {
			t.Errorf("guest.list accepted %s", extra)
		}
	}
	if (&Request{Op: OpGuestList}).Mutating() {
		t.Error("guest.list only reads")
	}
}
