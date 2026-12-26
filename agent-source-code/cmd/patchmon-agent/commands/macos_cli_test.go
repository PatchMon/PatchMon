package commands

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"patchmon-agent/ee/macos"
	"patchmon-agent/ee/mscp"
	"patchmon-agent/pkg/models"
)

func encodeCode(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(data)
}

func TestDecodeEnrollmentCode(t *testing.T) {
	code := encodeCode(t, map[string]any{"url": "https://pm.example.com/", "token": "abc123", "skip_ssl_verify": true})
	got, err := decodeEnrollmentCode("  " + code + "\n")
	if err != nil {
		t.Fatal(err)
	}
	if got.URL != "https://pm.example.com/" || got.Token != "abc123" || !got.SkipSSLVerify {
		t.Fatalf("got %+v", got)
	}

	padded := base64.URLEncoding.EncodeToString([]byte(`{"url":"http://10.0.0.5:3000","token":"t"}`))
	if _, err := decodeEnrollmentCode(padded); err != nil {
		t.Errorf("padded code rejected: %v", err)
	}

	bad := []string{
		"!!!",
		base64.RawURLEncoding.EncodeToString([]byte("not json")),
		encodeCode(t, map[string]any{"url": "https://pm.example.com"}),
		encodeCode(t, map[string]any{"url": "ftp://pm.example.com", "token": "t"}),
		encodeCode(t, map[string]any{"url": "", "token": "t"}),
	}
	for _, c := range bad {
		if _, err := decodeEnrollmentCode(c); err == nil {
			t.Errorf("expected error for %q", c)
		}
	}
}

func TestNormaliseServerURL(t *testing.T) {
	ok := map[string]string{
		"https://pm.example.com/":      "https://pm.example.com",
		" http://10.0.0.5:3000 ":       "http://10.0.0.5:3000",
		"https://example.com/patchmon": "https://example.com/patchmon",
	}
	for in, want := range ok {
		got, err := normaliseServerURL(in)
		if err != nil || got != want {
			t.Errorf("normaliseServerURL(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "pm.example.com", "file:///etc/passwd", "https://", "https://u:p@pm.example.com", "https://pm.example.com/?x=1"} {
		if _, err := normaliseServerURL(in); err == nil {
			t.Errorf("expected error for %q", in)
		}
	}
}

func TestReadSecretLine(t *testing.T) {
	got, err := readSecretLine(strings.NewReader("  tok-en  \nsecond line\n"))
	if err != nil || got != "tok-en" {
		t.Fatalf("got %q, %v", got, err)
	}
	if got, err := readSecretLine(strings.NewReader("no-newline")); err != nil || got != "no-newline" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := readSecretLine(strings.NewReader("\n")); err == nil {
		t.Error("expected error for empty stdin")
	}
}

func TestEnrollOptionsModes(t *testing.T) {
	reset := func() {
		enrollURL, enrollAutoKey = "", ""
		enrollBootstrapIn, enrollAutoSecretIn, enrollCodeIn, enrollManagedPrefs, enrollSkipSSL = false, false, false, false, false
	}
	t.Cleanup(reset)

	reset()
	if _, err := enrollOptionsFromFlags(strings.NewReader("x\n")); err == nil {
		t.Error("no mode must be rejected")
	}

	reset()
	enrollBootstrapIn, enrollCodeIn = true, true
	if _, err := enrollOptionsFromFlags(strings.NewReader("x\n")); err == nil {
		t.Error("two modes must be rejected")
	}

	reset()
	enrollBootstrapIn, enrollURL = true, "https://pm.example.com/"
	opts, err := enrollOptionsFromFlags(strings.NewReader("boot-token\n"))
	if err != nil || opts.BootstrapToken != "boot-token" || opts.ServerURL != "https://pm.example.com" || opts.Method != enrolMethodBootstrap {
		t.Fatalf("bootstrap: %+v, %v", opts, err)
	}

	reset()
	enrollAutoSecretIn = true
	enrollURL = "https://pm.example.com"
	if _, err := enrollOptionsFromFlags(strings.NewReader("secret\n")); err == nil {
		t.Error("auto-enrol without a key must be rejected")
	}
	enrollAutoKey = "patchmon_ae_x"
	opts, err = enrollOptionsFromFlags(strings.NewReader("secret\n"))
	if err != nil || opts.AutoEnrollKey != "patchmon_ae_x" || opts.AutoEnrollSecret != "secret" || opts.Method != enrolMethodAuto {
		t.Fatalf("auto-enrol: %+v, %v", opts, err)
	}

	reset()
	enrollCodeIn = true
	code := encodeCode(t, map[string]any{"url": "https://pm.example.com", "token": "code-token", "skip_ssl_verify": true})
	opts, err = enrollOptionsFromFlags(strings.NewReader(code + "\n"))
	if err != nil || opts.BootstrapToken != "code-token" || !opts.SkipSSLVerify || opts.Method != enrolMethodCode {
		t.Fatalf("code: %+v, %v", opts, err)
	}
}

func TestEnrollHTTPExchanges(t *testing.T) {
	var gotAuto autoEnrollRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/api/v1/hosts/bootstrap/exchange":
			var req struct{ Token string }
			_ = json.Unmarshal(body, &req)
			if req.Token != "good" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"Invalid or expired bootstrap token"}`))
				return
			}
			_, _ = w.Write([]byte(`{"apiId":"patchmon_1","apiKey":"k1"}`))
		case "/api/v1/auto-enrollment/enroll":
			if r.Header.Get("X-Auto-Enrollment-Key") != "key" || r.Header.Get("X-Auto-Enrollment-Secret") != "secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.Unmarshal(body, &gotAuto)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"message":"Host enrolled successfully","host":{"id":"8f14e45f-ceea-467e-a2d5-2f0e2b3c4d5e","friendly_name":"mac","api_id":"patchmon_2","api_key":"k2"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	hc := newEnrollHTTPClient(false)
	ctx := context.Background()

	res, err := exchangeBootstrapToken(ctx, hc, srv.URL, "good")
	if err != nil || res.APIID != "patchmon_1" || res.APIKey != "k1" {
		t.Fatalf("bootstrap: %+v, %v", res, err)
	}
	if _, err := exchangeBootstrapToken(ctx, hc, srv.URL, "bad"); err == nil || !strings.Contains(err.Error(), "Invalid or expired") {
		t.Fatalf("expected server error message, got %v", err)
	}

	res, err = autoEnroll(ctx, hc, srv.URL, "key", "secret", autoEnrollRequest{FriendlyName: "mac", MachineID: "UUID", Metadata: map[string]any{"os_info": "macOS 26.6.2"}})
	if err != nil || res.APIID != "patchmon_2" || res.HostID != "8f14e45f-ceea-467e-a2d5-2f0e2b3c4d5e" {
		t.Fatalf("auto-enrol: %+v, %v", res, err)
	}
	if gotAuto.FriendlyName != "mac" || gotAuto.MachineID != "UUID" || gotAuto.HostID != "" {
		t.Errorf("auto-enrol body: %+v", gotAuto)
	}
	if _, err := autoEnroll(ctx, hc, srv.URL, "key", "wrong", autoEnrollRequest{}); err == nil {
		t.Error("expected auth failure")
	}
}

func TestRenderLaunchdPlist(t *testing.T) {
	v, err := macos.ParsePlistXML([]byte(renderLaunchdPlist(macAgentBinary)))
	if err != nil {
		t.Fatal(err)
	}
	m := v.(map[string]any)
	if m["Label"] != launchdLabel || m["RunAtLoad"] != true || m["KeepAlive"] != true {
		t.Fatalf("plist: %+v", m)
	}
	args := m["ProgramArguments"].([]any)
	if len(args) != 2 || args[0] != macAgentBinary || args[1] != "serve" {
		t.Fatalf("ProgramArguments: %v", args)
	}
	assoc, ok := m["AssociatedBundleIdentifiers"].([]any)
	if !ok || len(assoc) != 1 || assoc[0] != macAppBundleID {
		t.Fatalf("AssociatedBundleIdentifiers: %v", m["AssociatedBundleIdentifiers"])
	}
}

func TestLaunchdAssociatedBundleIsTheApp(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "ee", "packaging", "macos", "app", "Resources", "Info.plist"))
	if err != nil {
		t.Fatal(err)
	}
	v, err := macos.ParsePlistXML(data)
	if err != nil {
		t.Fatal(err)
	}
	if id := v.(map[string]any)["CFBundleIdentifier"]; id != macAppBundleID {
		t.Fatalf("app CFBundleIdentifier is %v, the LaunchDaemon associates %s", id, macAppBundleID)
	}
}

func TestMigrateLaunchdPlist(t *testing.T) {
	current := renderLaunchdPlist(macAgentBinary)
	legacy := strings.Replace(current, launchdAssociatedBlock, "", 1)
	if legacy == current || strings.Contains(legacy, "AssociatedBundleIdentifiers") {
		t.Fatal("legacy plist still has AssociatedBundleIdentifiers")
	}
	got, ok := migrateLaunchdPlist([]byte(legacy), macAgentBinary)
	if !ok || string(got) != current {
		t.Fatalf("legacy plist not migrated: ok=%v\n%s", ok, got)
	}
	for name, in := range map[string]string{
		"already current":    current,
		"other binary":       strings.Replace(legacy, macAgentBinary, "/tmp/patchmon-agent", 1),
		"edited by an admin": strings.Replace(legacy, "<integer>10</integer>", "<integer>30</integer>", 1),
		"empty":              "",
	} {
		if out, ok := migrateLaunchdPlist([]byte(in), macAgentBinary); ok || out != nil {
			t.Errorf("%s: migrated", name)
		}
	}
}

func TestParseLaunchctlPrint(t *testing.T) {
	out := "system/net.patchmon.agent = {\n\tactive count = 1\n\tpath = /Library/LaunchDaemons/net.patchmon.agent.plist\n\ttype = LaunchDaemon\n\tstate = running\n\n\tprogram = /usr/local/libexec/patchmon/patchmon-agent\n\tpid = 4242\n\tlast exit code = 0\n}\n"
	var st serviceStatus
	parseLaunchctlPrint(out, &st)
	if !st.Loaded || !st.Running || st.PID != 4242 || st.LastExitCode == nil || *st.LastExitCode != 0 {
		t.Fatalf("got %+v", st)
	}
	st = serviceStatus{}
	parseLaunchctlPrint("\tstate = not running\n\tlast exit code = (never exited)\n", &st)
	if st.Running || st.LastExitCode != nil {
		t.Fatalf("got %+v", st)
	}
}

func TestCheckTrustedPath(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "patchmon-agent")
	if err := os.WriteFile(bin, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	root := func(os.FileInfo) (uint32, bool) { return 0, true }
	if runtime.GOOS != "windows" {
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := checkTrustedPath(bin, root); err != nil && !strings.Contains(err.Error(), "writable") {
			t.Fatalf("unexpected error: %v", err)
		}
		if err := os.Chmod(bin, 0o775); err != nil {
			t.Fatal(err)
		}
		if err := checkTrustedPath(bin, root); err == nil || !strings.Contains(err.Error(), bin) {
			t.Fatalf("group-writable binary must be refused, got %v", err)
		}
	}
	notRoot := func(os.FileInfo) (uint32, bool) { return 501, true }
	if err := checkTrustedPath(bin, notRoot); err == nil {
		t.Fatal("non-root owner must be refused")
	}
}

func TestStatusCountsAndFile(t *testing.T) {
	counts := statusCountPackages([]models.Package{
		{Name: "a"}, {Name: "b", NeedsUpdate: true}, {Name: "c", NeedsUpdate: true, IsSecurityUpdate: true}, {Name: "d", IsSecurityUpdate: true},
	})
	if counts != (statusPackageCounts{Total: 4, Outdated: 2, Security: 1}) {
		t.Fatalf("counts: %+v", counts)
	}

	path := filepath.Join(t.TempDir(), "PatchMon", "status.json")
	msg := "boom"
	if err := writeStatusFile(path, agentStatus{Version: "1.2.3", Enrolled: true, LastError: &msg, PackageCounts: counts}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"version", "server_url", "hostname", "log_file", "enrolled", "connected", "last_report_at", "last_error", "package_counts", "reboot_required", "enrolment_locked", "docker", "app_store", "compliance", "mac_tools", "updated_at", "connecting_since", "disconnected_since", "connection_error"} {
		if _, ok := m[key]; !ok {
			t.Errorf("status.json missing %q", key)
		}
	}
	if len(m) != 19 {
		t.Errorf("status.json has unexpected keys: %v", m)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o644 {
			t.Errorf("status.json mode %v, want 0644", info.Mode().Perm())
		}
	}
}

func TestValidPatchPackageNamePerPlatform(t *testing.T) {
	label := "Command Line Tools for Xcode 27.0-27.0"
	if got := validPatchPackageName(label); got != (runtime.GOOS == "darwin") {
		t.Errorf("validPatchPackageName(%q) = %v on %s", label, got, runtime.GOOS)
	}
	if !validPatchPackageName("curl") || validPatchPackageName("-y") {
		t.Error("basic names misclassified")
	}
}

func TestParseCodesignTeam(t *testing.T) {
	devID := "Executable=/usr/local/libexec/patchmon/patchmon-agent\nIdentifier=net.patchmon.agent\nAuthority=Developer ID Application: Example Ltd (AB12CD34EF)\nTeamIdentifier=AB12CD34EF\n"
	team, err := parseCodesignTeam(devID)
	if err != nil || team != "AB12CD34EF" {
		t.Fatalf("got %q, %v", team, err)
	}
	want := `identifier "net.patchmon.agent" and anchor apple generic and certificate leaf[subject.OU] = "AB12CD34EF"`
	if got := updateSigningRequirement(team); got != want {
		t.Fatalf("requirement %q", got)
	}

	for _, out := range []string{
		"Identifier=patchmon-agent-darwin-arm64\nSignature=adhoc\nTeamIdentifier=not set\n",
		"/tmp/x: code object is not signed at all\n",
	} {
		if _, err := parseCodesignTeam(out); !errors.Is(err, errNoTeamIdentifier) {
			t.Errorf("expected errNoTeamIdentifier for %q, got %v", out, err)
		}
	}
	if _, err := parseCodesignTeam("TeamIdentifier=\"; anchor apple\n"); err == nil || errors.Is(err, errNoTeamIdentifier) {
		t.Errorf("malformed team must be rejected, got %v", err)
	}
}

func TestEnrollOptionsFromManagedPrefs(t *testing.T) {
	opts, err := enrollOptionsFromManagedPrefs(macos.ManagedPrefs{ServerURL: " https://pm.example.com/ ", AutoEnrollKey: "k", AutoEnrollSecret: "s", SkipSSLVerify: true})
	if err != nil || opts.ServerURL != "https://pm.example.com" || opts.AutoEnrollKey != "k" || opts.AutoEnrollSecret != "s" || !opts.SkipSSLVerify {
		t.Fatalf("got %+v, %v", opts, err)
	}
	bad := []macos.ManagedPrefs{
		{ServerURL: "pm.example.com", AutoEnrollKey: "k", AutoEnrollSecret: "s"},
		{ServerURL: "file:///etc/passwd", AutoEnrollKey: "k", AutoEnrollSecret: "s"},
		{ServerURL: "https://u:p@pm.example.com", AutoEnrollKey: "k", AutoEnrollSecret: "s"},
		{ServerURL: "https://pm.example.com", AutoEnrollKey: "k"},
	}
	for _, p := range bad {
		if _, err := enrollOptionsFromManagedPrefs(p); err == nil {
			t.Errorf("expected error for %+v", p)
		}
	}
}

func TestStatusSummaries(t *testing.T) {
	if c := complianceStatus(mscp.Summary{Score: 50}, false); c.Available || c.LastScanAt != nil || c.Score != 0 {
		t.Fatalf("no scan: %+v", c)
	}
	at := time.Date(2026, 10, 14, 20, 0, 0, 0, time.UTC)
	c := complianceStatus(mscp.Summary{Profile: "CIS Level 1 (via NIST mSCP mapping)", ProfileID: "cis_lvl1", Score: 87.5, Passed: 70, Failed: 8, Warn: 2, NotApplicable: 5, ScannedAt: at}, true)
	if !c.Available || c.Profile != "CIS Level 1 (via NIST mSCP mapping)" || c.Score != 87.5 || c.Passed != 70 || c.Failed != 8 || c.Warn != 2 || c.LastScanAt == nil || !c.LastScanAt.Equal(at) {
		t.Fatalf("summary: %+v", c)
	}

	apps, outdated := statusCountAppStore([]models.Package{
		{Name: "Pages", Category: "app-store"}, {Name: "Slack", Category: "app-store", NeedsUpdate: true}, {Name: "curl", Category: "formula", NeedsUpdate: true},
	})
	if apps != 2 || outdated != 1 {
		t.Fatalf("app store counts %d %d", apps, outdated)
	}
}

func TestEnrolmentLockError(t *testing.T) {
	const pinned = "https://pm.example.com"
	lockedTo := macos.EnrolmentPolicy{Locked: true, ServerURL: pinned + "/"}
	cases := []struct {
		name     string
		policy   macos.EnrolmentPolicy
		enrolled bool
		url      string
		wantErr  string
	}{
		{"unlocked and enrolled", macos.EnrolmentPolicy{ServerURL: pinned}, true, "https://other.example.com", ""},
		{"locked, enrolled, re-enrol to the pinned server", lockedTo, true, pinned, ""},
		{"locked, enrolled, other server", lockedTo, true, "https://other.example.com", "allows enrolment only with"},
		{"locked, not enrolled, same server", lockedTo, false, pinned, ""},
		{"locked, not enrolled, other server", lockedTo, false, "https://other.example.com", "allows enrolment only with"},
		{"locked, not enrolled, other scheme", lockedTo, false, "http://pm.example.com", "allows enrolment only with"},
		{"locked without a server, not enrolled", macos.EnrolmentPolicy{Locked: true}, false, "https://other.example.com", ""},
		{"locked without a server, enrolled", macos.EnrolmentPolicy{Locked: true}, true, pinned, macos.EnrolmentLockedMessage},
		{"locked to an invalid server", macos.EnrolmentPolicy{Locked: true, ServerURL: "pm.example.com"}, false, pinned, "allows enrolment only with"},
	}
	for _, tc := range cases {
		err := enrolmentLockError(tc.policy, tc.enrolled, tc.url)
		switch {
		case tc.wantErr == "" && err != nil:
			t.Errorf("%s: unexpected error %v", tc.name, err)
		case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
			t.Errorf("%s: got %v, want %q", tc.name, err, tc.wantErr)
		case tc.wantErr != "" && !strings.HasPrefix(err.Error(), macos.EnrolmentLockedMessage):
			t.Errorf("%s: message must lead with the lock text, got %v", tc.name, err)
		}
	}
}

func TestCheckEnrolmentPolicy(t *testing.T) {
	orig := loadEnrolmentPolicy
	t.Cleanup(func() { loadEnrolmentPolicy = orig })

	loadEnrolmentPolicy = func() (macos.EnrolmentPolicy, error) {
		return macos.EnrolmentPolicy{Locked: true}, errors.New("not owned by root")
	}
	if err := checkEnrolmentPolicy(true, "https://pm.example.com"); err != nil {
		t.Errorf("untrusted prefs must be ignored, got %v", err)
	}
	loadEnrolmentPolicy = func() (macos.EnrolmentPolicy, error) {
		return macos.EnrolmentPolicy{Locked: true, ServerURL: "https://pm.example.com"}, nil
	}
	if err := checkEnrolmentPolicy(true, "https://other.example.com"); err == nil {
		t.Error("enrolled Mac under a lock must not move to another server")
	}
	if err := checkEnrolmentPolicy(true, "https://pm.example.com"); err != nil {
		t.Errorf("re-enrolment to the pinned server must be allowed, got %v", err)
	}
	if err := checkEnrolmentPolicy(false, "https://pm.example.com"); err != nil {
		t.Errorf("first enrolment to the pinned server must be allowed, got %v", err)
	}
}

func TestSendReenrolmentNotice(t *testing.T) {
	var (
		gotPath, gotID, gotKey string
		gotBody                map[string]any
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotID, gotKey = r.URL.Path, r.Header.Get("X-API-ID"), r.Header.Get("X-API-KEY")
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &gotBody)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	t.Setenv("SUDO_USER", "alice")

	current := reenrolmentTarget{ServerURL: srv.URL + "/", APIID: "patchmon_old", APIKey: "old-key"}
	opts := enrollOptions{ServerURL: "https://new.example.com", BootstrapToken: "boot-secret", AutoEnrollSecret: "ae-secret", Method: enrolMethodCode}
	if err := sendReenrolmentNotice(context.Background(), current, newReenrolmentNotice(current, opts)); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/api/v1/hosts/reenrolment-notice" || gotID != "patchmon_old" || gotKey != "old-key" {
		t.Fatalf("request: path %q id %q key %q", gotPath, gotID, gotKey)
	}
	want := map[string]any{"new_server_url": "https://new.example.com", "same_server": false, "macos_user": "alice", "method": "enrolment-code"}
	for k, v := range want {
		if gotBody[k] != v {
			t.Errorf("%s = %v, want %v", k, gotBody[k], v)
		}
	}
	if _, ok := gotBody["agent_version"].(string); !ok || len(gotBody) != 5 {
		t.Errorf("unexpected body %v", gotBody)
	}
	raw, _ := json.Marshal(gotBody)
	for _, secret := range []string{"boot-secret", "ae-secret", "old-key"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("notice leaks %q", secret)
		}
	}

	redirected := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { redirected = true }))
	defer other.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer redirector.Close()
	moved := reenrolmentTarget{ServerURL: redirector.URL, APIID: "id", APIKey: "key"}
	if err := sendReenrolmentNotice(context.Background(), moved, newReenrolmentNotice(moved, opts)); err == nil || redirected {
		t.Errorf("redirect must not be followed: err %v, redirected %v", err, redirected)
	}

	same := newReenrolmentNotice(reenrolmentTarget{ServerURL: "https://new.example.com/"}, enrollOptions{ServerURL: "https://new.example.com", AutoEnrollKey: "k"})
	if !same.SameServer || same.Method != enrolMethodAuto {
		t.Errorf("same server notice: %+v", same)
	}
}

func TestNotifyReenrolmentFailureDoesNotBlock(t *testing.T) {
	orig := reenrolmentNoticeTimeout
	reenrolmentNoticeTimeout = 200 * time.Millisecond
	t.Cleanup(func() { reenrolmentNoticeTimeout = orig })

	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer slow.Close()
	defer close(release)
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) }))
	defer failing.Close()
	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()

	opts := enrollOptions{ServerURL: "https://new.example.com", Method: enrolMethodBootstrap}
	for _, u := range []string{slow.URL, failing.URL, closedURL, "not a url"} {
		current := reenrolmentTarget{ServerURL: u, APIID: "id", APIKey: "key"}
		if err := sendReenrolmentNotice(context.Background(), current, newReenrolmentNotice(current, opts)); err == nil {
			t.Errorf("%s: expected an error", u)
		}
		start := time.Now()
		notifyReenrolment(context.Background(), current, opts)
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("%s: notify blocked for %v", u, d)
		}
	}
}

func TestStatusRecordComplianceWritesFile(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("status.json is macOS-only")
	}
	orig := statusFilePath
	statusFilePath = filepath.Join(t.TempDir(), "status.json")
	t.Cleanup(func() { statusFilePath = orig })
	statusRecordCompliance()
	data, err := os.ReadFile(statusFilePath)
	if err != nil {
		t.Fatalf("status.json not written: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["compliance"].(map[string]any); !ok {
		t.Fatalf("compliance block missing: %s", data)
	}
}

func TestMacToolsEnrolmentSignals(t *testing.T) {
	t.Cleanup(func() {
		enrollCodeIn, enrollBootstrapIn, enrollMacTools, enrollURL = false, false, false, ""
	})
	enrollCodeIn = true
	code := encodeCode(t, map[string]any{"url": "https://pm.example.com", "token": "t", "mac_tools": true})
	opts, err := enrollOptionsFromFlags(strings.NewReader(code + "\n"))
	if err != nil || !opts.InstallMacTools {
		t.Fatalf("enrolment code mac_tools: %+v, %v", opts, err)
	}
	plain := encodeCode(t, map[string]any{"url": "https://pm.example.com", "token": "t"})
	if opts, _ := enrollOptionsFromFlags(strings.NewReader(plain + "\n")); opts.InstallMacTools {
		t.Error("mac_tools must default to false")
	}

	enrollCodeIn, enrollBootstrapIn, enrollMacTools, enrollURL = false, true, true, "https://pm.example.com"
	if opts, err := enrollOptionsFromFlags(strings.NewReader("tok\n")); err != nil || !opts.InstallMacTools {
		t.Fatalf("--install-mac-tools: %+v, %v", opts, err)
	}

	if err := persistMacToolsRequest(false); err != nil {
		t.Errorf("not requested must be a no-op: %v", err)
	}
}
