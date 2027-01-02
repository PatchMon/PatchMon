package handler

import (
	"net/http"
	"net/http/httptest"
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

func TestMacOSComplianceRefusal(t *testing.T) {
	pm := func(s string) *string { return &s }
	mac := &models.Host{PackageManager: pm("macos"), OSType: "macOS"}
	linux := &models.Host{PackageManager: pm("apt"), OSType: "Ubuntu"}
	for _, a := range []complianceAction{complianceActionInstallScanner, complianceActionUpgradeSSG, complianceActionRemediate} {
		if builtInScannerRefusal(mac, a) == "" {
			t.Errorf("action %d allowed on macOS", a)
		}
		if got := builtInScannerRefusal(&models.Host{OSType: "Windows Server 2022"}, a); !strings.Contains(got, "Windows") {
			t.Errorf("action %d on Windows: %q", a, got)
		}
		if msg := builtInScannerRefusal(linux, a); msg != "" {
			t.Errorf("action %d refused on Linux: %s", a, msg)
		}
	}
	if got := builtInScannerRefusal(mac, complianceActionRemediate); !strings.Contains(got, "not supported for macOS in this release") {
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

func TestServeMacOSPkgRefusedWithoutLicence(t *testing.T) {
	SetMacOS(MacOSHooks{})
	rec := httptest.NewRecorder()
	serveMacOSPkg(rec, httptest.NewRequest(http.MethodGet, "/", nil), t.TempDir())
	if rec.Code != http.StatusPaymentRequired || !strings.Contains(rec.Body.String(), "module_not_available") {
		t.Fatalf("unlicensed pkg: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAptHostAcceptsMultiarchPackageNames(t *testing.T) {
	pm := func(s string) *string { return &s }
	apt := packageNameValidator(&models.Host{PackageManager: pm("apt")})
	for _, ok := range []string{"libssl3:i386", "libc6:amd64", "wine32:i386", "libfoo:hurd-i386", "libssl3"} {
		if !apt(ok) {
			t.Errorf("apt host rejected %q", ok)
		}
	}
	for _, bad := range []string{"libssl3:", ":i386", "a:b:c", "libssl3:I386", "libssl3:i386-", "libssl3:-i386", "libssl3:i386=1", "-a:i386", "a/b:i386", "libssl3:../x"} {
		if apt(bad) {
			t.Errorf("apt host accepted %q", bad)
		}
	}
	for _, m := range []string{"dnf", "yum", "pacman", "apk", "zypper", "pkg"} {
		if packageNameValidator(&models.Host{PackageManager: pm(m)})("glibc:i686") {
			t.Errorf("%s host accepted an arch qualifier", m)
		}
	}
}
