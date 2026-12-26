package winbaseline

import (
	"encoding/binary"
	"reflect"
	"testing"
	"unicode/utf16"
)

func utf16File(s string) []byte {
	raw := []byte{0xFF, 0xFE}
	for _, u := range utf16.Encode([]rune(s)) {
		raw = binary.LittleEndian.AppendUint16(raw, u)
	}
	return raw
}

func TestParseSecurityPolicy(t *testing.T) {
	p, err := parseSecurityPolicy(utf16File("[Unicode]\r\nUnicode=yes\r\n[System Access]\r\nMaximumPasswordAge = -1\r\nNewAdministratorName = \"Administrateur\"\r\n[Event Audit]\r\nMaximumPasswordAge = 9\r\n[Privilege Rights]\r\nSeNetworkLogonRight = *S-1-1-0,*S-1-5-32-544,svc-backup\r\nSeTcbPrivilege = \r\nSeChangeNotifyPrivilege = *S-1-1-0\r\nSeBackupPrivilege = *S-1-5-32-544\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if v := p.account("MaximumPasswordAge"); v.Int == nil || *v.Int != -1 {
		t.Errorf("password age: %+v", v)
	}
	if v := p.account("NewAdministratorName"); v.Text != "Administrateur" {
		t.Errorf("administrator name: %+v", v)
	}
	if v := p.account("LockoutDuration"); !v.Missing {
		t.Errorf("a setting that was not exported: %+v", v)
	}
	if got := p.rights["SeNetworkLogonRight"]; !reflect.DeepEqual(got, []string{"*S-1-1-0", "*S-1-5-32-544", "svc-backup"}) {
		t.Errorf("rights: %v", got)
	}
	if got := p.rights["SeTcbPrivilege"]; len(got) != 0 {
		t.Errorf("a right nobody holds: %v", got)
	}
	for name, data := range map[string]string{
		"no user rights section": "[System Access]\r\nLockoutDuration = 1\r\n",
		"empty user rights":      "[System Access]\r\nLockoutDuration = 1\r\n[Privilege Rights]\r\n",
		"cut off user rights":    "[System Access]\r\n[Privilege Rights]\r\nSeChangeNotifyPrivilege = *S-1-1-0\r\n",
	} {
		if _, err := parseSecurityPolicy([]byte(data)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestParseAuditPolicy(t *testing.T) {
	const logon, lockout = "{0CCE9215-69AE-11D9-BED3-505054503030}", "{0CCE9217-69AE-11D9-BED3-505054503030}"
	file := "Nom,Cible,Sous-cat\u00e9gorie,GUID,Inclusion,Exclusion,Valeur\r\n" +
		"SRV,Syst\u00e8me,Ouvrir la session," + logon + ",Succ\u00e8s et \u00e9chec,,3\r\n" +
		"SRV,Syst\u00e8me,Verrouillage," + lockout + ",Aucun audit,,0\r\n" +
		"SRV,S-1-5-21-1,Ouvrir la session," + logon + ",Succ\u00e8s,,1\r\n" +
		"SRV,,Option:CrashOnAuditFail,,Disabled,,0\r\n"
	for name, data := range map[string][]byte{"UTF-8": []byte(file), "UTF-16": utf16File(file)} {
		got, err := parseAuditPolicy(data)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !reflect.DeepEqual(got, map[string]int64{logon: 3, lockout: 0}) {
			t.Errorf("%s: %v", name, got)
		}
	}
	for name, data := range map[string]string{
		"empty":         "Machine Name,Policy Target\r\n",
		"unknown value": "SRV,System,Logon," + logon + ",?,,7\r\n",
	} {
		if _, err := parseAuditPolicy([]byte(data)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
