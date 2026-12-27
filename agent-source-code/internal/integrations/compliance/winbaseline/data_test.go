package winbaseline

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestData(t *testing.T) {
	sums, err := os.ReadFile("data/SHA256SUMS")
	if err != nil {
		t.Fatal(err)
	}
	least := map[int]int{2016: 200, 2019: 200, 2022: 200, 2025: 340}
	for year, minRules := range least {
		name := fmt.Sprintf("windows-%d.json", year)
		data, err := os.ReadFile("data/" + name)
		if err != nil {
			t.Fatal(err)
		}
		data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
		sum := sha256.Sum256(data)
		if !strings.Contains(string(sums), hex.EncodeToString(sum[:])+"  "+name) {
			t.Errorf("%s does not match SHA256SUMS", name)
		}
		b, err := DecodeBundle(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if b.OS != year {
			t.Errorf("%s is for %d", name, b.OS)
		}
		for _, role := range []string{RoleDomainController, RoleMember, RoleWorkgroup} {
			if got := len(b.ForRole(role)); got < minRules {
				t.Errorf("%s: %d rules for %s, want at least %d", name, got, role, minRules)
			}
		}
		admin := 0
		for _, r := range b.Rules {
			checkRule(t, name, r)
			if r.Check.Key != AccountAdminName {
				continue
			}
			admin++
			for role, e := range r.Expect {
				for account, want := range map[string]bool{"Administrator": false, "Administrateur": false, "Administrador": false, "srv-local": true} {
					if ok, err := e.Match(TextValue(account)); ok != want || err != nil {
						t.Errorf("%s %s, administrator called %s: got %v %v", name, role, account, ok, err)
					}
				}
			}
		}
		if admin != 1 {
			t.Errorf("%s: %d rules on the administrator name, want 1", name, admin)
		}
	}
}

func checkRule(t *testing.T, file string, r Rule) {
	t.Helper()
	if err := r.Check.Validate(); err != nil {
		t.Errorf("%s %s: %v", file, r.ID, err)
	}
	if r.ID == "" || r.Title == "" || r.Section == "" || strings.HasPrefix(r.Title, "Ensure") {
		t.Errorf("%s: bad id, title or section in %+v", file, r)
	}
	if r.Severity != "high" && r.Severity != "medium" && r.Severity != "low" {
		t.Errorf("%s %s: severity %q", file, r.ID, r.Severity)
	}
	sample := IntValue(1)
	switch {
	case r.Check.Kind == KindRight || r.Check.Type == "REG_MULTI_SZ":
		sample = ListValue("S-1-1-0")
	case r.Check.Type == "REG_SZ":
		sample = TextValue("x")
	}
	for role, e := range r.Expect {
		for _, v := range []Value{sample, {Missing: true}} {
			if _, err := e.Match(v); err != nil {
				t.Errorf("%s %s %s: %v", file, r.ID, role, err)
			}
		}
		if e.Describe(r.Check) == "" {
			t.Errorf("%s %s %s: no expected text", file, r.ID, role)
		}
	}
}
