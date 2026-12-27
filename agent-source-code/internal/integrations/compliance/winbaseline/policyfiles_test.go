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

const heldRights = "SeBackupPrivilege = *S-1-5-32-544\r\nSeChangeNotifyPrivilege = *S-1-1-0\r\nSeAuditPrivilege = *S-1-5-19\r\n" +
	"SeAssignPrimaryTokenPrivilege = *S-1-5-19\r\nSeImpersonatePrivilege = *S-1-5-6\r\nSeCreateGlobalPrivilege = *S-1-5-6\r\n" +
	"SeIncreaseWorkingSetPrivilege = *S-1-5-32-545\r\n"

func TestParseSecurityPolicy(t *testing.T) {
	const access = "[Unicode]\r\nUnicode=yes\r\n[System Access]\r\nMaximumPasswordAge = -1\r\nLockoutBadCount = 0\r\nNewAdministratorName = \"Administrateur\"\r\nNewGuestName = \"1234\"\r\n[Event Audit]\r\nMaximumPasswordAge = 9\r\n[Version]\r\nRevision=1\r\n"
	p, err := parseSecurityPolicy(utf16File(access + "[Privilege Rights]\r\nSeNetworkLogonRight = *S-1-1-0,*S-1-5-32-544,svc-backup\r\nSeTcbPrivilege = \r\n" + heldRights))
	if err != nil {
		t.Fatal(err)
	}
	if v, err := p.account("MaximumPasswordAge"); err != nil || v.Int == nil || *v.Int != -1 {
		t.Errorf("password age: %+v %v", v, err)
	}
	for name, want := range map[string]string{"NewAdministratorName": "Administrateur", "NewGuestName": "1234"} {
		if v, err := p.account(name); err != nil || v.Int != nil || v.Text != want {
			t.Errorf("%s: %+v %v", name, v, err)
		}
	}
	if v, err := p.account("LockoutDuration"); err != nil || !v.Missing {
		t.Errorf("lockout duration while lockout is off: %+v %v", v, err)
	}
	if v, err := p.account("PasswordComplexity"); err == nil {
		t.Errorf("a setting that was not exported: %+v", v)
	}
	if got := p.rights["SeNetworkLogonRight"]; !reflect.DeepEqual(got, []string{"*S-1-1-0", "*S-1-5-32-544", "svc-backup"}) {
		t.Errorf("rights: %v", got)
	}
	if got := p.rights["SeTcbPrivilege"]; len(got) != 0 {
		t.Errorf("a right nobody holds: %v", got)
	}
	on, err := parseSecurityPolicy([]byte("[System Access]\r\nLockoutBadCount = 3\r\n[Privilege Rights]\r\n" + heldRights))
	if err != nil {
		t.Fatal(err)
	}
	if v, err := on.account("LockoutDuration"); err == nil {
		t.Errorf("lockout duration missing while lockout is on: %+v", v)
	}
	full := access + "[Privilege Rights]\r\n" + heldRights
	for name, data := range map[string]string{
		"no user rights section": access,
		"empty user rights":      access + "[Privilege Rights]\r\n",
		"cut in the last line":   full[:len(full)-4],
		"last right missing":     full[:len(full)-len("SeIncreaseWorkingSetPrivilege = *S-1-5-32-545\r\n")],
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
