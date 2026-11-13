package vulninv

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"patchmon-agent/internal/macos"
)

func decodePlist(t *testing.T, s string) any {
	t.Helper()
	v, err := macos.ParsePlistXML([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

const infoPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
	<key>CFBundleIdentifier</key><string>org.mozilla.firefox</string>
	<key>CFBundleName</key><string>Firefox</string>
	<key>CFBundleShortVersionString</key><string>154.0.1</string>
	<key>CFBundleVersion</key><string>15426.9.1</string>
	<key>LSMinimumSystemVersion</key><string>10.15.0</string>
	<key>CFBundleURLTypes</key><array><dict><key>CFBundleURLSchemes</key><array><string>http</string></array></dict></array>
</dict></plist>`

func TestParseAppInfo(t *testing.T) {
	a, ok := ParseAppInfo(decodePlist(t, infoPlist), "Firefox")
	if !ok || a != (AppBundle{ID: "org.mozilla.firefox", Name: "Firefox", Version: "154.0.1"}) {
		t.Fatalf("got %+v %v", a, ok)
	}
	noShort := strings.Replace(infoPlist, "<key>CFBundleShortVersionString</key><string>154.0.1</string>", "", 1)
	if a, ok := ParseAppInfo(decodePlist(t, noShort), ""); !ok || a.Version != "15426.9.1" || a.Name != "Firefox" {
		t.Fatalf("fallback: %+v %v", a, ok)
	}
	if _, ok := ParseAppInfo([]any{}, "x"); ok {
		t.Fatal("array root accepted")
	}
}

const lsofOut = `p690
crapportd
f10
tIPv4
PTCP
n*:49164
f11
tIPv6
PTCP
n*:49164
f20
tIPv4
PUDP
n*:3722
p712
cidentityservicesd
f7
tIPv4
PUDP
n*:*
p801
cmDNSResponder
f9
tIPv4
PUDP
n192.168.1.20:55001->17.253.1.1:443
p902
cpostgres
f7
tIPv6
PTCP
n[::1]:5432
f8
tIPv4
PTCP
n127.0.0.1:5432
`

func TestParseLsof(t *testing.T) {
	got := ParseLsof(lsofOut)
	want := []Listener{
		{Proto: "tcp", Address: "0.0.0.0", Port: 49164, Process: "rapportd", PID: 690, Public: true},
		{Proto: "tcp", Address: "::", Port: 49164, Process: "rapportd", PID: 690, Public: true},
		{Proto: "udp", Address: "0.0.0.0", Port: 3722, Process: "rapportd", PID: 690, Public: true},
		{Proto: "tcp", Address: "::1", Port: 5432, Process: "postgres", PID: 902},
		{Proto: "tcp", Address: "127.0.0.1", Port: 5432, Process: "postgres", PID: 902},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestParsePsComm(t *testing.T) {
	got := ParsePsComm("    1 /sbin/launchd\n  4242 /Applications/Visual Studio Code.app/Contents/MacOS/Electron\nbad line\n")
	if got[1] != "/sbin/launchd" || got[4242] != "/Applications/Visual Studio Code.app/Contents/MacOS/Electron" || len(got) != 2 {
		t.Fatalf("got %v", got)
	}
}

const alfGlobal = `Firewall is enabled. (State = 1)
Firewall has block all state set to disabled.
Firewall stealth mode is on
Automatically allow built-in signed software ENABLED.
Automatically allow downloaded signed software DISABLED.
`

const alfApps = `Total number of apps = 2
1 : /opt/homebrew/Cellar/node/26.5.0/bin/node
             (Allow incoming connections)
2 : /Applications/Some App.app
             (Block incoming connections)
`

func TestParseSocketFilterFW(t *testing.T) {
	fw := ParseSocketFilterFW(alfGlobal, alfApps)
	if !fw.Active || fw.Backend != "socketfilterfw" || fw.DefaultInbound != "prompt" {
		t.Fatalf("got %+v", fw)
	}
	want := []FirewallRule{
		{Raw: "stealth mode: on"},
		{Raw: "block all incoming connections: off"},
		{Raw: "automatically allow built-in signed software: on"},
		{Raw: "automatically allow downloaded signed software: off"},
		{Raw: "/opt/homebrew/Cellar/node/26.5.0/bin/node", Action: "allow"},
		{Raw: "/Applications/Some App.app", Action: "block"},
	}
	if !reflect.DeepEqual(fw.Rules, want) {
		t.Fatalf("rules %+v", fw.Rules)
	}
	signed := strings.Replace(alfGlobal, "downloaded signed software DISABLED", "downloaded signed software ENABLED", 1)
	if fw := ParseSocketFilterFW(signed, ""); fw.DefaultInbound != "prompt" {
		t.Fatalf("signed: %+v", fw)
	}
	blockAll := strings.Replace(signed, "block all state set to disabled", "block all state set to enabled", 1)
	if fw := ParseSocketFilterFW(blockAll, ""); fw.DefaultInbound != "deny" {
		t.Fatalf("block all: %+v", fw)
	}
	if fw := ParseSocketFilterFW("Firewall is disabled. (State = 0)\n", ""); fw.Active || fw.DefaultInbound != "unknown" {
		t.Fatalf("off: %+v", fw)
	}
}

func TestParsePfInfo(t *testing.T) {
	if on, ok := ParsePfInfo("Status: Enabled for 0 days 00:10:12           Debug: Urgent\n"); !on || !ok {
		t.Fatal("enabled")
	}
	if on, ok := ParsePfInfo("Status: Disabled                              Debug: Urgent\n"); on || !ok {
		t.Fatal("disabled")
	}
	if _, ok := ParsePfInfo("pfctl: /dev/pf: Permission denied\n"); ok {
		t.Fatal("error output parsed")
	}
}

const dsclUsers = `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><array>
	<dict>
		<key>dsAttrTypeStandard:RecordName</key><array><string>_amavisd</string><string>amavisd</string></array>
		<key>dsAttrTypeStandard:UniqueID</key><array><string>83</string></array>
		<key>dsAttrTypeStandard:UserShell</key><array><string>/usr/bin/false</string></array>
	</dict>
	<dict>
		<key>dsAttrTypeStandard:RecordName</key><array><string>alice</string></array>
		<key>dsAttrTypeStandard:UniqueID</key><array><string>501</string></array>
		<key>dsAttrTypeStandard:PrimaryGroupID</key><array><string>20</string></array>
		<key>dsAttrTypeStandard:UserShell</key><array><string>/bin/zsh</string></array>
		<key>dsAttrTypeStandard:NFSHomeDirectory</key><array><string>/Users/alice</string></array>
		<key>dsAttrTypeStandard:AuthenticationAuthority</key><array><string>;ShadowHash;HASHLIST:&lt;SALTED-SHA512-PBKDF2&gt;</string><string>;SecureToken;</string></array>
	</dict>
	<dict>
		<key>dsAttrTypeStandard:RecordName</key><array><string>nobody</string></array>
		<key>dsAttrTypeStandard:UniqueID</key><array><string>-2</string></array>
	</dict>
</array></plist>`

func TestParseDsclUsers(t *testing.T) {
	got := ParseDsclUsers(decodePlist(t, dsclUsers))
	if len(got) != 3 {
		t.Fatalf("got %+v", got)
	}
	a := got[1]
	if a.Name != "alice" || a.UID != 501 || a.GID != 20 || a.Shell != "/bin/zsh" || a.Home != "/Users/alice" || MacPasswordState(a.Auth) != "set" {
		t.Fatalf("alice %+v", a)
	}
	if got[0].Name != "_amavisd" || got[2].UID != -2 {
		t.Fatalf("others %+v", got)
	}
}

func TestParseDsclGroupMembers(t *testing.T) {
	v := decodePlist(t, `<plist version="1.0"><dict><key>dsAttrTypeStandard:GroupMembership</key><array><string>root</string><string>alice</string></array></dict></plist>`)
	if got := ParseDsclGroupMembers(v); !reflect.DeepEqual(got, []string{"root", "alice"}) {
		t.Fatalf("got %v", got)
	}
}

func TestMacPasswordState(t *testing.T) {
	cases := map[string][]string{
		"none":    nil,
		"set":     {";ShadowHash;HASHLIST:<SALTED-SHA512-PBKDF2>"},
		"locked":  {";DisabledUser;", ";ShadowHash;"},
		"unknown": {";Kerberosv5;;alice@LKDC:SHA1.X;LKDC:SHA1.X;"},
	}
	for want, auth := range cases {
		if got := MacPasswordState(auth); got != want {
			t.Errorf("%v: got %s want %s", auth, got, want)
		}
	}
}

func TestParseMacLast(t *testing.T) {
	out := `alice      ttys004                         Wed Nov 11 2026 10:42   still logged in
alice      console                         Tue Nov  3 2026 09:36 - 18:01  (08:25)
bob        ttys001    10.0.0.5             Mon Oct  5 2026 08:00 - 08:30  (00:30)
reboot time                                Sat Jul 18 2026 03:22

wtmp begins Sat Jul 18 2026 03:22:31 BST
`
	got := ParseMacLast(out, time.UTC)
	want := map[string]string{"alice": "2026-11-11T10:42:00Z", "bob": "2026-10-05T08:00:00Z"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestBrewVersion(t *testing.T) {
	for in, want := range map[string]string{"8.4.26_1": "8.4.26", "3.4.0": "3.4.0", "9.9p1": "9.9p1", "20190702_1": "20190702", "1.52.1-0": "1.52.1-0"} {
		if got := BrewVersion(in); got != want {
			t.Errorf("%s: got %s want %s", in, got, want)
		}
	}
}

func TestFirefoxESR(t *testing.T) {
	esr := "[Build]\nBuildID=20261103151912\nMilestone=153.7.0\nSourceRepository=https://hg.mozilla.org/releases/mozilla-esr153\n"
	release := "[Build]\nMilestone=154.0.1\nSourceRepository=https://hg.mozilla.org/releases/mozilla-release\n"
	if !FirefoxESR(esr) || FirefoxESR(release) || FirefoxESR("") {
		t.Fatal("ESR detection")
	}
}
