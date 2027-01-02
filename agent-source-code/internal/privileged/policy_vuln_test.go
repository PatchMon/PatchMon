package privileged

import "testing"

func TestVulnInventoryPolicy(t *testing.T) {
	cases := []struct {
		yaml string
		ok   bool
	}{
		{"mode: full\n", true},
		{"mode: full\nallow_vuln_inventory: false\n", false},
		{"mode: security-only\n", false},
		{"mode: security-only\nallow_vuln_inventory: true\n", true},
		{"mode: report-only\n", false},
		{"mode: report-only\nallow_vuln_inventory: true\n", true},
	}
	for _, c := range cases {
		p, _ := ParsePolicy([]byte(c.yaml))
		err := p.Check(&Request{Op: OpVulnCollect})
		if (err == nil) != c.ok {
			t.Errorf("%q: err=%v, want ok=%v", c.yaml, err, c.ok)
		}
	}
	if reportOnlyPolicy().CheckVulnInventory() == nil {
		t.Error("a forced report-only policy must refuse collection")
	}
}
