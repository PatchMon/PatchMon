package convert

import (
	"reflect"
	"strings"
	"testing"

	"patchmon-agent/internal/integrations/compliance/winbaseline"
)

const head = "|Name|Description|Severity|Expected Value|\n|---|---|---|---|\n"

func one2025(t *testing.T, row string) winbaseline.Rule {
	t.Helper()
	b, err := Server2025(head+row, "test", map[string]winbaseline.Check{"Act as part of the operating system": {Kind: winbaseline.KindRight, Key: "SeTcbPrivilege"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Rules) != 1 {
		t.Fatalf("got %d rules", len(b.Rules))
	}
	return b.Rules[0]
}

func TestServer2025(t *testing.T) {
	r := one2025(t, `|Smb<br />(CCE-1-2)|Control Name: Ensure 'SMB signing' is set to 'Enabled'<br />Registry Key: HKLM:\SYSTEM\Services\LanmanServer\Parameters<br />Registry Value: Sign<br />Registry Value Type: REG_DWORD|Critical|Domain Controller = "OneOf(Equals(1), Equals(null))"<br />Member Server = "Range(1, )"|`)
	if r.ID != "CCE-1-2" || r.Title != "SMB signing" || r.Severity != "high" || r.Check.Key != `SYSTEM\Services\LanmanServer\Parameters` {
		t.Errorf("got %+v", r)
	}
	if len(r.Expect) != 2 || r.Expect["dc"].Op != winbaseline.OpAny || *r.Expect["member"].Min != 1 || r.Expect["member"].Max != nil {
		t.Errorf("got %+v", r.Expect)
	}
	r = one2025(t, `|Tcb|Control Name: Act as part of the operating system<br />CSP Path: Config/UserRights/ActAsPartOfTheOperatingSystem|Warning|Member Server = "Equals('')"|`)
	if ok, err := r.Expect["member"].Match(winbaseline.ListValue()); !ok || err != nil {
		t.Errorf("nobody should pass: %v %v", ok, err)
	}
}

func TestServer2025RefusesWhatItDoesNotKnow(t *testing.T) {
	reg := `Control Name: X<br />Registry Key: HKLM:\A<br />Registry Value: B<br />Registry Value Type: REG_DWORD`
	for name, row := range map[string]string{
		"comparison":  `|X|` + reg + `|Critical|Member Server = "Near(1)"|`,
		"severity":    `|X|` + reg + `|Severe|Member Server = "Equals(1)"|`,
		"role":        `|X|` + reg + `|Critical|Member Server = "Equals(1)"<br />Edge Server = "Equals(1)"|`,
		"hive":        `|X|` + strings.Replace(reg, "HKLM", "HKCU", 1) + `|Critical|Member Server = "Equals(1)"|`,
		"trailing":    `|X|` + reg + `|Critical|Member Server = "Equals(1) Equals(2)"|`,
		"policy path": `|X|Control Name: X<br />CSP Path: Config/Other/X|Critical|Member Server = "Equals(1)"|`,
		"columns":     `|X|` + reg + `|Critical|`,
	} {
		if _, err := Server2025(head+row, "test", nil); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func olderManifest(value string) map[string][]byte {
	m := []byte("resources:\n  - name: Audit Logon\n    type: Microsoft.Windows/AuditPolicy\n    properties:\n      subcategory: \"{0CCE9215-69AE-11D9-BED3-505054503030}\"\n      value: " + value + "\n")
	return map[string][]byte{"dc": m, "member": m, "workgroup": m}
}

func TestOlder(t *testing.T) {
	table := `|Audit Logon<br /><sub>(CCE-3-4)</sub> |text |\>\= Success<br /><sub>(Audit)</sub> |Critical |`
	b, err := Older(2022, table, "test", olderManifest("3"))
	if err != nil {
		t.Fatal(err)
	}
	r := b.Rules[0]
	var pass []int64
	for v := int64(0); v <= 3; v++ {
		if ok, _ := r.Expect["member"].Match(winbaseline.IntValue(v)); ok {
			pass = append(pass, v)
		}
	}
	if r.ID != "CCE-3-4" || !reflect.DeepEqual(pass, []int64{1, 3}) {
		t.Errorf("got %s, passing values %v", r.ID, pass)
	}
	if _, err := Older(2022, table, "test", olderManifest("2")); err == nil {
		t.Error("a manifest that contradicts the table was accepted")
	}
	if _, err := Older(2022, strings.Replace(table, "Audit Logon", "Audit Logoff", 1), "test", olderManifest("3")); err == nil {
		t.Error("a setting missing from the table was accepted")
	}
}
