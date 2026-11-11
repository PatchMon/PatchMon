package handler

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

func TestIsValidMacOSPackageName(t *testing.T) {
	for _, ok := range []string{
		"wget", "python@3.12", "homebrew/cask/firefox", "owner/tap/name", "g++",
		"Command Line Tools for Xcode 27.0-27.0", "Safari27.0TahoeAuto-27.0", "macOS Tahoe 26.7.1-25G241", "4k-video-downloader+", "Pages", "Keynote 14.2", "Microsoft Word", "Pixelmator Pro", "Drafts & Notes", "Magnet (Window Manager)",
	} {
		if !isValidMacOSPackageName(ok) {
			t.Errorf("%q rejected", ok)
		}
	}
	for _, bad := range []string{
		"", "-wget", "--force", " wget", "wget ", "a;b", "a|b", "&b", "a$b", "a`b", "a<b", "a>b",
		`a"b`, "a'b", "a\\b", "a\nb", "a\x00b", "a\tb", "../etc", "a//b", "/abs", strings.Repeat("a", 257),
	} {
		if isValidMacOSPackageName(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestPackageNameValidatorByPackageManager(t *testing.T) {
	pm := func(s string) *string { return &s }
	if !packageNameValidator(&models.Host{PackageManager: pm("macos")})("python@3.12") {
		t.Error("macos host rejected a brew versioned formula")
	}
	if packageNameValidator(&models.Host{PackageManager: pm("apt")})("python@3.12") {
		t.Error("apt host accepted @")
	}
	if packageNameValidator(&models.Host{PackageManager: pm("apt")})("Drafts & Notes") {
		t.Error("apt host accepted &")
	}
	if packageNameValidator(&models.Host{})("a/b") {
		t.Error("host with no package manager accepted /")
	}
}

func TestPatchAllDryRunSupported(t *testing.T) {
	pm := func(s string) *string { return &s }
	tests := []struct {
		name string
		host *models.Host
		want bool
	}{
		{name: "nil host", want: false},
		{name: "macos package manager", host: &models.Host{PackageManager: pm("macos"), OSType: "unknown"}, want: true},
		{name: "macos os type before first report", host: &models.Host{OSType: "macOS"}, want: true},
		{name: "windows", host: &models.Host{OSType: "Windows Server 2022"}, want: true},
		{name: "debian", host: &models.Host{PackageManager: pm("apt"), OSType: "Debian GNU/Linux"}, want: false},
		{name: "freebsd", host: &models.Host{PackageManager: pm("pkg"), OSType: "FreeBSD"}, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := patchAllDryRunSupported(tt.host); got != tt.want {
				t.Errorf("patchAllDryRunSupported() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestIsDirectHostToken(t *testing.T) {
	tests := map[string]bool{
		`{"integration_type":"direct-host"}`: true,
		`{"integration_type":"proxmox-lxc"}`: false,
		`{"integration_type":"api"}`:         false,
		`{"integration_type":"gethomepage"}`: false,
		`{}`:                                 false,
		``:                                   false,
		`not json`:                           false,
	}
	for in, want := range tests {
		if got := isDirectHostToken([]byte(in)); got != want {
			t.Errorf("isDirectHostToken(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestMacOSComplianceRefusal(t *testing.T) {
	pm := func(s string) *string { return &s }
	mac := &models.Host{PackageManager: pm("macos"), OSType: "macOS"}
	linux := &models.Host{PackageManager: pm("apt"), OSType: "Ubuntu"}
	for _, a := range []complianceAction{complianceActionInstallScanner, complianceActionUpgradeSSG, complianceActionRemediate} {
		if macOSComplianceRefusal(mac, a) == "" {
			t.Errorf("action %d allowed on macOS", a)
		}
		if msg := macOSComplianceRefusal(linux, a); msg != "" {
			t.Errorf("action %d refused on Linux: %s", a, msg)
		}
	}
	if got := macOSComplianceRefusal(mac, complianceActionRemediate); !strings.Contains(got, "not supported for macOS in this release") {
		t.Errorf("remediation message = %q", got)
	}
}

func TestMacToolsRequested(t *testing.T) {
	for q, want := range map[string]bool{"mac_tools=1": true, "mac_tools=true": true, "mac_tools=0": false, "mac_tools=yes": false, "": false} {
		if got := macToolsRequested(httptest.NewRequest(http.MethodGet, "/x?"+q, nil)); got != want {
			t.Errorf("%q = %v, want %v", q, got, want)
		}
	}
}

func TestEncodeEnrollmentCode(t *testing.T) {
	code, err := encodeEnrollmentCode(enrollmentCodePayload{URL: "https://pm.example.com", Token: "abc", SkipSSLVerify: true, MacTools: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(code, "+/=") {
		t.Fatalf("code is not unpadded base64url: %q", code)
	}
	raw, err := base64.RawURLEncoding.DecodeString(code)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]interface{}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got["url"] != "https://pm.example.com" || got["token"] != "abc" || got["skip_ssl_verify"] != true || got["mac_tools"] != true {
		t.Fatalf("decoded %v", got)
	}
}

func TestBuildMacOSProfile(t *testing.T) {
	params := macOSProfileParams{
		TokenID:       "8d0b3d4e-1111-2222-3333-444455556666",
		TokenName:     `Fleet <"&'> </string><key>x`,
		ServerURL:     "https://pm.example.com/?a=1&b=2",
		TokenKey:      "patchmon_ae_key",
		TokenSecret:   "s3cr3t",
		SkipSSLVerify: true,
	}
	body, err := buildMacOSProfile(params)
	if err != nil {
		t.Fatal(err)
	}

	dec := xml.NewDecoder(strings.NewReader(string(body)))
	dec.Strict = true
	var strs []string
	var inString bool
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("profile is not well-formed XML: %v", err)
		}
		switch tt := tok.(type) {
		case xml.StartElement:
			inString = tt.Name.Local == "string"
		case xml.EndElement:
			inString = false
		case xml.CharData:
			if inString {
				strs = append(strs, string(tt))
			}
		}
	}
	for _, want := range []string{
		"com.apple.ManagedClient.preferences", "com.apple.servicemanagement", "Label", "net.patchmon.agent",
		"https://pm.example.com/?a=1&b=2", "patchmon_ae_key", "s3cr3t", `PatchMon Agent (Fleet <"&'> </string><key>x)`,
	} {
		found := false
		for _, s := range strs {
			if s == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("profile missing string %q", want)
		}
	}
	if !strings.Contains(string(body), "<key>SkipSSLVerify</key>\n<true/>") {
		t.Error("SkipSSLVerify is not a boolean true")
	}

	if strings.Contains(string(body), "EnrolmentLocked") {
		t.Error("EnrolmentLocked present without lock_enrolment")
	}
	locked := params
	locked.LockEnrolment = true
	lockedBody, err := buildMacOSProfile(locked)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(lockedBody), "<key>EnrolmentLocked</key>\n<true/>") {
		t.Error("EnrolmentLocked is not a boolean true when requested")
	}

	if strings.Contains(string(body), "InstallMacTools") {
		t.Error("InstallMacTools present without install_mac_tools")
	}
	tools := params
	tools.InstallMacTools = true
	toolsBody, err := buildMacOSProfile(tools)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(toolsBody), "<key>InstallMacTools</key>\n<true/>") {
		t.Error("InstallMacTools is not a boolean true when requested")
	}

	again, err := buildMacOSProfile(params)
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != string(body) {
		t.Error("profile is not deterministic for the same token")
	}
	params.TokenID = "other"
	other, err := buildMacOSProfile(params)
	if err != nil {
		t.Fatal(err)
	}
	if macOSProfileUUID("a", "profile") == macOSProfileUUID("b", "profile") || string(other) == string(body) {
		t.Error("different tokens share profile UUIDs")
	}
}

func TestServeMacOSPkgRefusedWithoutLicence(t *testing.T) {
	SetMacOSGate(nil)
	rec := httptest.NewRecorder()
	serveMacOSPkg(rec, httptest.NewRequest(http.MethodGet, "/", nil), t.TempDir())
	if rec.Code != http.StatusPaymentRequired || !strings.Contains(rec.Body.String(), "module_not_available") {
		t.Fatalf("unlicensed pkg: %d %s", rec.Code, rec.Body.String())
	}
}

func TestServeMacOSPkg(t *testing.T) {
	SetMacOSGate(func(context.Context) bool { return true })
	t.Cleanup(func() { SetMacOSGate(nil) })
	dir := t.TempDir()

	rec := httptest.NewRecorder()
	serveMacOSPkg(rec, httptest.NewRequest(http.MethodGet, "/", nil), dir)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), macOSPkgFileName) {
		t.Fatalf("missing pkg: %d %s", rec.Code, rec.Body.String())
	}

	if err := os.WriteFile(filepath.Join(dir, macOSPkgFileName), []byte("xar!"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	serveMacOSPkg(rec, httptest.NewRequest(http.MethodGet, "/", nil), dir)
	if rec.Code != http.StatusOK || rec.Body.String() != "xar!" {
		t.Fatalf("pkg: %d %q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/octet-stream" {
		t.Errorf("Content-Type = %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); cd != `attachment; filename="PatchMonAgent.pkg"` {
		t.Errorf("Content-Disposition = %q", cd)
	}
}
