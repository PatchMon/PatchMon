package macos

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/user"
	"strings"
	"testing"
)

func readAppStoreFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("../../internal/macos/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(data), "\r\n", "\n")
}

func wantVerifyFailure(t *testing.T, label string, err error, contains string) {
	t.Helper()
	var ie *AppStoreInstallError
	if err == nil || !errors.As(err, &ie) || ie.Failed {
		t.Errorf("%s: want a skip, got %v", label, err)
		return
	}
	if !strings.HasPrefix(err.Error(), "App Store package failed verification: ") || !strings.Contains(err.Error(), contains) {
		t.Errorf("%s: %q does not name %q", label, err, contains)
	}
}

func TestAppStorePkgSignature(t *testing.T) {
	realOut := readAppStoreFixture(t, "appstore_pkgutil.txt")
	sig := parsePkgutilChain(realOut)
	if len(sig.Certificates) != 3 || sig.Certificates[0].Name != "Apple Mac OS Installer Package Signing" || sig.Certificates[2].SHA256 != appleRootCAFingerprint || !sig.TrustedTimestamp {
		t.Fatalf("parsed %+v", sig)
	}
	if err := checkAppStorePkgSignature(sig); err != nil {
		t.Fatalf("realOut App Store signature refused: %v", err)
	}
	homebrew := readAppStoreFixture(t, "homebrew_pkgutil.txt")
	cases := map[string]struct{ out, want string }{
		"developer id":   {homebrew, "signed by Apple for the App Store"},
		"no timestamp":   {strings.Replace(realOut, "Signed with a trusted timestamp on", "Signed on", 1), "trusted timestamp"},
		"other root":     {strings.Replace(realOut, "68 C5 BE 91 B5 A1 10 01 F0 24", "68 C5 BE 91 B5 A1 10 01 F0 25", 1), "Apple Root CA"},
		"other leaf":     {strings.Replace(realOut, "1. Apple Mac OS Installer Package Signing", "1. Apple Mac OS Installer Package Signing X", 1), "is signed by"},
		"two statuses":   {realOut + "   Status: signed by Apple for the App Store\n", "signed by Apple for the App Store"},
		"status suffix":  {strings.Replace(realOut, "for the App Store", "for the App Store (expired)", 1), "signed by Apple for the App Store"},
		"no chain":       {"Package \"x.pkg\":\n   Status: signed by Apple for the App Store\n   Signed with a trusted timestamp on: x\n", "incomplete"},
		"empty":          {"", "signed by Apple"},
		"short root hex": {strings.Replace(realOut, "           68 C5 BE 91 B5 A1 10 01 F0 24\n", "", 1), "Apple Root CA"},
	}
	for label, c := range cases {
		wantVerifyFailure(t, label, checkAppStorePkgSignature(parsePkgutilChain(c.out)), c.want)
	}
}

func TestCheckAppStoreSpctl(t *testing.T) {
	realOut := readAppStoreFixture(t, "appstore_spctl.txt")
	if err := checkAppStoreSpctl(realOut); err != nil {
		t.Fatalf("realOut spctl output refused: %v", err)
	}
	for label, out := range map[string]string{
		"developer id": readAppStoreFixture(t, "homebrew_spctl.txt"),
		"rejected":     strings.Replace(realOut, ": accepted", ": rejected", 1),
		"source text":  strings.Replace(realOut, "source=Mac App Store", "source=Mac App Store Beta", 1),
		"empty":        "",
	} {
		if checkAppStoreSpctl(out) == nil {
			t.Errorf("%s: accepted", label)
		}
	}
}

func TestParseAppStoreDistributionSlack(t *testing.T) {
	d, err := parseAppStoreDistribution([]byte(readAppStoreFixture(t, "appstore_slack.dist")))
	if err != nil {
		t.Fatal(err)
	}
	want := appStoreDistribution{BundleID: "com.tinyspeck.slackmacgap", Version: "4.53.287", AppName: "Slack", ComponentPkg: "com.tinyspeck.slackmacgap.pkg"}
	if d != want {
		t.Fatalf("got %+v want %+v", d, want)
	}
}

func TestParseAppStoreDistributionRefusals(t *testing.T) {
	realOut := readAppStoreFixture(t, "appstore_slack.dist")
	end := "</installer-gui-script>"
	cases := map[string]struct{ dist, want string }{
		"script element":      {strings.Replace(realOut, end, "<script>system('id')</script>"+end, 1), "contains a script"},
		"installation-check":  {strings.Replace(realOut, end, `<installation-check script="ok()"/>`+end, 1), "script attribute"},
		"volume-check script": {strings.Replace(realOut, "<volume-check>", `<volume-check script="ok()">`, 1), "script attribute"},
		"require-scripts":     {strings.Replace(realOut, `require-scripts="false"`, `require-scripts="true"`, 1), "require-scripts"},
		"no require-scripts":  {strings.Replace(realOut, `require-scripts="false" `, "", 1), "require-scripts"},
		"other location":      {strings.Replace(realOut, `customLocation="/Applications"`, `customLocation="/Users/Shared"`, 1), `"/Users/Shared"`},
		"no location":         {strings.Replace(realOut, ` customLocation="/Applications"`, "", 1), "does not install to /Applications"},
		"two products":        {strings.Replace(realOut, end, `<product id="com.tinyspeck.slackmacgap" version="9.9"/>`+end, 1), "exactly one product"},
		"bad version":         {strings.Replace(realOut, `<product id="com.tinyspeck.slackmacgap" version="4.53.287"/>`, `<product id="com.tinyspeck.slackmacgap" version="x"/>`, 1), "exactly one product"},
		"two components":      {strings.Replace(realOut, end, `<pkg-ref id="com.tinyspeck.slackmacgap">#other.pkg</pkg-ref>`+end, 1), "exactly one component"},
		"external component":  {strings.Replace(realOut, ">#com.tinyspeck.slackmacgap.pkg<", ">file:///tmp/x.pkg<", 1), "not inside the package"},
		"other pkg-ref": {strings.Replace(realOut, `<choice id="com.tinyspeck.slackmacgap" title="Slack" visible="false" customLocation="/Applications">
        <pkg-ref id="com.tinyspeck.slackmacgap"/>`, `<choice id="com.tinyspeck.slackmacgap" title="Slack" visible="false" customLocation="/Applications">
        <pkg-ref id="com.evil.app"/>`, 1), `"com.evil.app"`},
		"bundle id":        {strings.Replace(realOut, `id="com.tinyspeck.slackmacgap" path="Slack.app"`, `id="com.evil.app" path="Slack.app"`, 1), `"com.evil.app"`},
		"bundle version":   {strings.Replace(realOut, `CFBundleShortVersionString="4.53.287"`, `CFBundleShortVersionString="4.53.288"`, 1), "is not the product version"},
		"bundle path":      {strings.Replace(realOut, `path="Slack.app"`, `path="../Slack.app"`, 1), "exactly one app"},
		"bundle not app":   {strings.Replace(realOut, `path="Slack.app"`, `path="Slack"`, 1), "is not an app"},
		"doctype":          {strings.Replace(realOut, "<installer-gui-script", `<!DOCTYPE x [<!ENTITY e "x">]><installer-gui-script`, 1), "directives"},
		"other root":       {strings.ReplaceAll(realOut, "installer-gui-script", "installer-script"), "root element"},
		"malformed":        {strings.Replace(realOut, end, "", 1), "Distribution"},
		"product id quote": {strings.ReplaceAll(realOut, "com.tinyspeck.slackmacgap", `com.x&quot; or identifier &quot;y`), "exactly one product"},
	}
	for label, c := range cases {
		_, err := parseAppStoreDistribution([]byte(c.dist))
		wantVerifyFailure(t, label, err, c.want)
	}
}

func TestParseAppStorePackageInfoSlack(t *testing.T) {
	realOut := readAppStoreFixture(t, "appstore_slack_packageinfo.xml")
	p, err := parseAppStorePackageInfo([]byte(realOut))
	if err != nil {
		t.Fatal(err)
	}
	want := appStorePackageInfo{Identifier: "com.tinyspeck.slackmacgap", Version: "4.53.287", InstallLocation: "/Applications", BundlePath: "./Slack.app", BundleID: "com.tinyspeck.slackmacgap", BundleVersion: "4.53.287"}
	if p != want {
		t.Fatalf("got %+v want %+v", p, want)
	}
	d, _ := parseAppStoreDistribution([]byte(readAppStoreFixture(t, "appstore_slack.dist")))
	if err := checkAppStorePackageInfo(p, d); err != nil {
		t.Fatalf("realOut PackageInfo with <relocate> refused: %v", err)
	}
}

func TestAppStorePackageInfoRefusals(t *testing.T) {
	realOut := readAppStoreFixture(t, "appstore_slack_packageinfo.xml")
	d, err := parseAppStoreDistribution([]byte(readAppStoreFixture(t, "appstore_slack.dist")))
	if err != nil {
		t.Fatal(err)
	}
	end := "</pkg-info>"
	cases := map[string]struct{ info, want string }{
		"scripts":          {strings.Replace(realOut, end, `<scripts><postinstall file="./postinstall"/></scripts>`+end, 1), "has scripts"},
		"empty scripts":    {strings.Replace(realOut, end, `<scripts/>`+end, 1), "has scripts"},
		"install location": {strings.Replace(realOut, `install-location="/Applications"`, `install-location="/"`, 1), "install-location"},
		"identifier":       {strings.Replace(realOut, `identifier="com.tinyspeck.slackmacgap"`, `identifier="com.evil"`, 1), "identifier"},
		"version":          {strings.Replace(realOut, `version="4.53.287" format-version`, `version="4.53.200" format-version`, 1), "version"},
		"bundle path":      {strings.Replace(realOut, `path="./Slack.app"`, `path="./Other.app"`, 1), "bundle path"},
		"bundle id":        {strings.Replace(realOut, `<bundle path="./Slack.app" id="com.tinyspeck.slackmacgap"`, `<bundle path="./Slack.app" id="com.evil"`, 1), "bundle id"},
		"two bundles":      {strings.Replace(realOut, end, `<bundle path="./Slack.app" id="com.tinyspeck.slackmacgap"/>`+end, 1), "exactly one bundle"},
		"other root":       {strings.ReplaceAll(realOut, "pkg-info", "pkg-inf"), "root element"},
	}
	for label, c := range cases {
		p, err := parseAppStorePackageInfo([]byte(c.info))
		if err == nil {
			err = checkAppStorePackageInfo(p, d)
		}
		wantVerifyFailure(t, label, err, c.want)
	}
}

func TestCheckLsbom(t *testing.T) {
	realOut := readAppStoreFixture(t, "appstore_slack_lsbom.txt")
	total, err := checkLsbom(strings.NewReader(realOut), "Slack")
	if err != nil || total != 431356200 {
		t.Fatalf("real Bom: total %d, %v", total, err)
	}
	cases := map[string]struct{ bom, want string }{
		"other app":     {realOut, "outside"},
		"outside":       {realOut + "./Library/LaunchDaemons/x.plist\t100644\t5\n", "outside"},
		"prefix only":   {realOut + "./Slack.app2/x\t100644\t5\n", "outside"},
		"dotdot":        {realOut + "./Slack.app/../../etc/x\t100644\t5\n", "not a clean path"},
		"setuid":        {realOut + "./Slack.app/Contents/MacOS/x\t104755\t5\n", "setuid"},
		"setgid dir":    {realOut + "./Slack.app/Contents/d\t42755\t\n", "setuid"},
		"char device":   {realOut + "./Slack.app/Contents/dev\t20644\t\n", "special file"},
		"fifo":          {realOut + "./Slack.app/Contents/fifo\t10644\t\n", "special file"},
		"tab in name":   {realOut + "./Slack.app/a\tb\t100644\t5\n", "unexpected line"},
		"two fields":    {realOut + "./Slack.app/x\t100644\n", "unexpected line"},
		"bad mode":      {realOut + "./Slack.app/x\t9z\t5\n", "unreadable mode"},
		"bad size":      {realOut + "./Slack.app/x\t100644\t-5\n", "unreadable size"},
		"huge size":     {realOut + "./Slack.app/x\t100644\t99999999999999999999\n", "unreadable size"},
		"empty":         {"", "no app"},
		"only dot":      {".\t40700\t\n", "no app"},
		"empty segment": {realOut + "./Slack.app//x\t100644\t5\n", "not a clean path"},
		"long line":     {realOut + "./Slack.app/" + strings.Repeat("x", 2<<20) + "\t100644\t5\n", "Bom"},
	}
	for label, c := range cases {
		app := "Slack"
		if label == "other app" {
			app = "Other"
		}
		_, err := checkLsbom(strings.NewReader(c.bom), app)
		wantVerifyFailure(t, label, err, c.want)
	}
}

func TestAppStoreAppRequirement(t *testing.T) {
	req, err := appStoreAppRequirement("com.tinyspeck.slackmacgap")
	if err != nil || req != `anchor apple generic and certificate leaf[field.1.2.840.113635.100.6.1.9] exists and identifier "com.tinyspeck.slackmacgap"` {
		t.Fatalf("got %q %v", req, err)
	}
	for _, bad := range []string{"", `x" or anchor apple`, "a b", "-x", "a\\b", "a..b", strings.Repeat("a", 256), "é.app"} {
		if _, err := appStoreAppRequirement(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestValidAppNameAndTarget(t *testing.T) {
	for _, ok := range []string{"Slack", "Final Cut Pro", "Pixelmator Pro 3", "Café", `Say "Hi"`} {
		if !validAppName(ok) {
			t.Errorf("%q refused", ok)
		}
	}
	for _, bad := range []string{"", ".hidden", "-e", "a/b", "a:b", " lead", "trail ", "a\nb", "a\x00b", "..", strings.Repeat("x", 201), "\xff"} {
		if validAppName(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
	for path, want := range map[string]string{
		"/Applications/Slack.app":         "Slack",
		"/Applications/Final Cut Pro.app": "Final Cut Pro",
	} {
		if got, ok := appStoreTargetName(path); !ok || got != want {
			t.Errorf("%s: got %q %v", path, got, ok)
		}
	}
	for _, bad := range []string{"/Applications/Utilities/X.app", "/Users/x/Applications/Slack.app", "/Applications/Slack", "/Applications/../Slack.app", "/Applications/.app", "Applications/Slack.app", "/Applications/Slack.app/"} {
		if _, ok := appStoreTargetName(bad); ok {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestAppStoreOsascriptArgsKeepValuesOutOfTheProgram(t *testing.T) {
	hostile := `Slack" & (do shell script "id") & "`
	args, err := appStoreAskArgs(hostile, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(args) != 4 || args[0] != "osascript" || args[1] != "-e" || args[2] != appStoreAskScript || args[3] != hostile {
		t.Fatalf("argv %q", args)
	}
	for _, script := range []string{appStoreAskScript, appStoreQuitScript} {
		if !strings.HasPrefix(script, "on run argv\n") || strings.Contains(script, "%") || strings.Contains(script, "do shell script") {
			t.Errorf("script %q", script)
		}
	}
	if !strings.Contains(appStoreAskScript, "giving up after 600") || !strings.Contains(appStoreAskScript, `"Later"`) {
		t.Error("prompt must time out after 10 minutes and offer Later")
	}
	if strings.Contains(appStoreQuitScript, "do shell") || strings.Contains(appStoreQuitScript, "kill") || !strings.Contains(appStoreQuitScript, "is running") {
		t.Error("quit must only ask a running app to quit")
	}
	for _, bad := range []string{"-e", "a\nb", ""} {
		if _, err := appStoreAskArgs(bad, ""); err == nil {
			t.Errorf("ask %q accepted", bad)
		}
	}
	if args, err := appStoreQuitArgs("com.tinyspeck.slackmacgap"); err != nil || args[3] != "com.tinyspeck.slackmacgap" || args[2] != appStoreQuitScript {
		t.Errorf("quit argv %q %v", args, err)
	}
	for _, bad := range []string{`x" to do shell script "id`, "-e", ""} {
		if _, err := appStoreQuitArgs(bad); err == nil {
			t.Errorf("quit %q accepted", bad)
		}
	}
}

func TestParseAskAnswer(t *testing.T) {
	for out, want := range map[string]string{"quit\n": askQuit, "later\n": askLater, "timeout": askTimeout, "": "", "quit later": "", "QUIT": ""} {
		if got := parseAskAnswer(out); got != want {
			t.Errorf("%q: got %q", out, got)
		}
	}
}

func TestAppMainRunning(t *testing.T) {
	exe := "/Applications/Slack.app/Contents/MacOS/Slack"
	if !appMainRunning("/usr/libexec/logd\n"+exe+"\n", exe) {
		t.Error("main executable not seen")
	}
	if !appMainRunning("/applications/slack.app/Contents/MacOS/Slack\n", exe) {
		t.Error("APFS is case-insensitive")
	}
	for _, other := range []string{
		"/Applications/Slack.app/Contents/Frameworks/Slack Helper.app/Contents/MacOS/Slack Helper\n",
		"/Applications/Slack.app/Contents/Library/LoginItems/Helper.app/Contents/MacOS/Helper\n",
		"/Applications/Slack.app/Contents/MacOS/Slack2\n",
		"/Users/x/Applications/Slack.app/Contents/MacOS/Slack\n",
		"",
	} {
		if appMainRunning(other, exe) {
			t.Errorf("%q counted as the app being open", other)
		}
	}
}

func TestParseUserCacheDir(t *testing.T) {
	if got, err := parseUserCacheDir("/var/folders/1h/l4ct4d_d2y79s4qm7pygxs8h0000gn/C/\n"); err != nil || got != "/var/folders/1h/l4ct4d_d2y79s4qm7pygxs8h0000gn/C" {
		t.Fatalf("got %q %v", got, err)
	}
	for _, bad := range []string{"", "/tmp/C/", "/var/folders/x/C", "/var/folders/../../etc/", "relative/C/", "/var/folders//x/C/"} {
		if _, err := parseUserCacheDir(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestParseMasStepArgs(t *testing.T) {
	lookup := func(uid string) (*user.User, error) {
		if uid != "501" {
			return nil, errors.New("unknown")
		}
		return &user.User{Uid: "501", Gid: "20", Username: "alice", HomeDir: "/Users/alice"}, nil
	}
	for _, ok := range [][]string{
		{"501", "20", masStepCollect, "803453959"},
		{"501", "20", masStepAsk, "Final Cut Pro"},
		{"501", "20", masStepQuit, "com.tinyspeck.slackmacgap"},
		{"501", "20", masStepRegister, "/Applications/Slack.app"},
		{"501", "20", masStepOpen, "com.tinyspeck.slackmacgap"},
		{"501", "20", masStepAsk, "Slack", "/Applications/Slack.app/Contents/Resources/electron.icns"},
	} {
		st, err := parseMasStepArgs(ok, lookup)
		if err != nil || st.User.Name != "alice" || st.Step != ok[2] || st.Arg != ok[3] {
			t.Errorf("%q: %+v %v", ok, st, err)
		}
	}
	for _, bad := range [][]string{
		{"501", "20", masStepCollect, "../1"},
		{"501", "20", masStepAsk, "-e"},
		{"501", "20", masStepQuit, `a" & b`},
		{"501", "20", masStepRegister, "/etc/sudoers"},
		{"501", "20", masStepRegister, "/Users/alice/Applications/Slack.app"},
		{"501", "20", "exec", "/bin/sh"},
		{"501", "20", masStepOpen, "-a"},
		{"501", "20", masStepOpen, "/Applications/Calculator.app"},
		{"501", "20", masStepQuit, "com.tinyspeck.slackmacgap", "extra"},
		{"501", "20", masStepAsk, "Slack", "/Applications/Other.app/Contents/Resources/x.icns"},
		{"501", "20", masStepAsk, "Slack", "/Applications/Slack.app/Contents/Resources/../../../../etc/x.icns"},
		{"501", "20", masStepAsk, "Slack", "/Applications/Slack.app/Contents/Resources/x.png"},
		{"0", "0", masStepAsk, "Slack"},
		{"502", "20", masStepAsk, "Slack"},
		{"501", "0", masStepAsk, "Slack"},
		{"501", "20", masStepAsk},
	} {
		if _, err := parseMasStepArgs(bad, lookup); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

type handoverFile struct {
	kind byte
	buf  bytes.Buffer
}

func collectHandover(stream []byte) ([]*handoverFile, error) {
	var files []*handoverFile
	err := readAppStoreHandover(bytes.NewReader(stream), func(kind byte, _ int64) (io.Writer, error) {
		f := &handoverFile{kind: kind}
		files = append(files, f)
		return &f.buf, nil
	})
	return files, err
}

func handoverStream(t *testing.T, frames ...[2]string) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := writeHandoverMagic(&b); err != nil {
		t.Fatal(err)
	}
	for _, f := range frames {
		if err := writeFrame(&b, f[0][0], int64(len(f[1])), strings.NewReader(f[1])); err != nil {
			t.Fatal(err)
		}
	}
	return b.Bytes()
}

func TestAppStoreHandoverFraming(t *testing.T) {
	stream := handoverStream(t, [2]string{"P", "pkg bytes"}, [2]string{"R", "receipt bytes"})
	files, err := collectHandover(stream)
	if err != nil || len(files) != 2 || files[0].kind != 'P' || files[0].buf.String() != "pkg bytes" || files[1].kind != 'R' || files[1].buf.String() != "receipt bytes" {
		t.Fatalf("round trip: %v %+v", err, files)
	}
	if _, err := collectHandover(handoverStream(t, [2]string{"Z", ""})); !errors.Is(err, errNothingCaptured) {
		t.Errorf("none frame: %v", err)
	}
	header := func(kind byte, size uint64) []byte {
		b := append([]byte(appStoreHandoverMagic), kind)
		return binary.BigEndian.AppendUint64(b, size)
	}
	cases := map[string][]byte{
		"no magic":         []byte("hello\n"),
		"stdout noise":     append([]byte("launchctl: x\n"), stream...),
		"short pkg":        stream[:len(appStoreHandoverMagic)+9+3],
		"short receipt":    stream[:len(stream)-2],
		"no receipt":       handoverStream(t, [2]string{"P", "pkg"}),
		"receipt first":    handoverStream(t, [2]string{"R", "r"}, [2]string{"P", "p"}),
		"empty pkg":        handoverStream(t, [2]string{"P", ""}, [2]string{"R", "r"}),
		"pkg over cap":     header('P', uint64(maxAppStorePkgBytes)+1),
		"receipt over cap": append(handoverStream(t, [2]string{"P", "p"}), header('R', uint64(maxAppStoreReceiptBytes)+1)[len(appStoreHandoverMagic):]...),
		"none after pkg":   handoverStream(t, [2]string{"P", "p"}, [2]string{"Z", ""}),
		"unknown kind":     handoverStream(t, [2]string{"X", "p"}),
	}
	for label, s := range cases {
		files, err := collectHandover(s)
		if err == nil || errors.Is(err, errNothingCaptured) {
			t.Errorf("%s: accepted (%d files)", label, len(files))
		}
		if label == "pkg over cap" || label == "receipt over cap" {
			for _, f := range files {
				if (label == "pkg over cap" && f.kind == 'P') || (label == "receipt over cap" && f.kind == 'R') {
					t.Errorf("%s: a sink was opened before the cap was checked", label)
				}
			}
		}
	}
	sinkErr := errors.New("disk full")
	err = readAppStoreHandover(bytes.NewReader(stream), func(byte, int64) (io.Writer, error) { return nil, sinkErr })
	if !errors.Is(err, sinkErr) {
		t.Errorf("sink error lost: %v", err)
	}
}

func TestAppStoreDialogIconAndOpenArgs(t *testing.T) {
	for icon, want := range map[string]string{
		"electron.icns": "/Applications/Slack.app/Contents/Resources/electron.icns",
		"AppIcon":       "/Applications/Slack.app/Contents/Resources/AppIcon.icns",
		"":              "",
		"../x":          "",
		".hidden":       "",
		"a/b.icns":      "",
	} {
		if got := appIconPath("Slack", icon); got != want {
			t.Errorf("%q: got %q want %q", icon, got, want)
		}
	}
	args, err := appStoreAskArgs("Slack", "/Applications/Slack.app/Contents/Resources/electron.icns")
	if err != nil || len(args) != 5 || args[4] != "/Applications/Slack.app/Contents/Resources/electron.icns" {
		t.Fatalf("ask argv %q %v", args, err)
	}
	if !strings.Contains(appStoreAskScript, `with title "PatchMon"`) || !strings.Contains(appStoreAskScript, "with icon (POSIX file (item 2 of argv))") {
		t.Error("the prompt must name PatchMon and take the icon from argv")
	}
	if args, err := appStoreOpenArgs("com.tinyspeck.slackmacgap"); err != nil || strings.Join(args, " ") != "open -b com.tinyspeck.slackmacgap" {
		t.Errorf("open argv %q %v", args, err)
	}
	for _, bad := range []string{"-a", "", "a b", "x;rm"} {
		if _, err := appStoreOpenArgs(bad); err == nil {
			t.Errorf("open %q accepted", bad)
		}
	}
}

func TestUserStepArgvNeverStartsAnOptionAfterTheProgram(t *testing.T) {
	candidates := []string{"Slack", "-e", "--", "-b", "-a", "-help", " -x", "com.tinyspeck.slackmacgap", "-com.x", "Final Cut Pro", "x -e y", "\t-x"}
	check := func(label string, argv []string, from int) {
		for _, a := range argv[from:] {
			if strings.HasPrefix(a, "-") {
				t.Errorf("%s: argv %q passes %q, which starts with -", label, argv, a)
			}
		}
	}
	for _, c := range candidates {
		if argv, err := appStoreAskArgs(c, ""); err == nil {
			check("ask "+c, argv, 3)
		}
		if argv, err := appStoreAskArgs("Slack", "/Applications/Slack.app/Contents/Resources/"+c+".icns"); err == nil {
			check("ask icon "+c, argv, 3)
		}
		if argv, err := appStoreQuitArgs(c); err == nil {
			check("quit "+c, argv, 3)
		}
		if argv, err := appStoreOpenArgs(c); err == nil {
			check("open "+c, argv, 2)
		}
	}
}
