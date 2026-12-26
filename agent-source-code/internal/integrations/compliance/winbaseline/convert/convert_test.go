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

func registryManifest(value string) map[string][]byte {
	m := []byte("resources:\n  - name: Shares\n    type: Microsoft.Windows/Registry\n    properties:\n      keyPath: HKLM:\\\\SOFTWARE\\\\Policies\n      valueName: '\\\\\\\\*\\\\NETLOGON'\n      valueType: REG_MULTI_SZ\n      value:\n        - \"" + value + "\"\n")
	return map[string][]byte{"dc": m, "member": m, "workgroup": m}
}

func TestOlderRegistryNamesAndEmptyLists(t *testing.T) {
	b, err := Older(2022, `|Shares |text |Doesn't exist or \= <br /><sub>(Registry)</sub> |Critical |`, "test", registryManifest(""))
	if err != nil {
		t.Fatal(err)
	}
	r := b.Rules[0]
	if r.Check.Key != `SOFTWARE\Policies` || r.Check.Value != `\\*\NETLOGON` {
		t.Errorf("got key %q, value %q", r.Check.Key, r.Check.Value)
	}
	for name, v := range map[string]winbaseline.Value{"an empty list": winbaseline.ListValue(), "not set": {Missing: true}} {
		if ok, err := r.Expect["member"].Match(v); !ok || err != nil {
			t.Errorf("%s: %v %v", name, ok, err)
		}
	}
	if ok, _ := r.Expect["member"].Match(winbaseline.ListValue("share")); ok {
		t.Error("a share passed")
	}
}

func TestOlderReportsRowsWithoutAManifest(t *testing.T) {
	table := "|Audit Logon |text |\\= Success<br /><sub>(Audit)</sub> |Critical |\n|Audit Logoff |**OS**: WS2019, WS2022<br />x |\\= Success<br /><sub>(Audit)</sub> |Critical |"
	if _, err := Older(2022, table, "test", olderManifest("1")); err == nil {
		t.Error("a table row no manifest has was dropped without a word")
	}
	if _, err := Older(2016, table, "test", olderManifest("1")); err != nil {
		t.Errorf("a row for other versions: %v", err)
	}
}

func TestDefaultAdministratorNamesDoNotCountAsRenamed(t *testing.T) {
	r := one2025(t, `|Admin|Control Name: Accounts: Rename administrator account<br />CSP Path: Config/LocalPoliciesSecurityOptions/Accounts_RenameAdministratorAccount|Warning|Member Server = "Not(Equals('Administrator'))"|`)
	for name, want := range map[string]bool{"Administrator": false, "Administrateur": false, "administrador": false, "srv-local": true} {
		if ok, err := r.Expect["member"].Match(winbaseline.TextValue(name)); ok != want || err != nil {
			t.Errorf("%s: got %v %v, want %v", name, ok, err, want)
		}
	}
}

func TestServer2025UsesTheIDAndTitleOfOlderVersions(t *testing.T) {
	row := `|New<br />(CCE-9-9)|Control Name: New title<br />Registry Key: HKLM:\SOFTWARE\A<br />Registry Value: B<br />Registry Value Type: REG_DWORD|Critical|Member Server = "Equals(1)"|`
	old := &winbaseline.Bundle{Rules: []winbaseline.Rule{{ID: "CCE-1-1", Title: "Old title", Check: winbaseline.Check{Kind: winbaseline.KindRegistry, Key: `software\a`, Value: "b", Type: "REG_DWORD"}}}}
	if _, err := Server2025(head+row, "test", nil, old); err == nil {
		t.Error("a table without the rules we correct was accepted")
	}
	r := one2025(t, row)
	if r.ID != "CCE-9-9" {
		t.Errorf("got %s", r.ID)
	}
}
