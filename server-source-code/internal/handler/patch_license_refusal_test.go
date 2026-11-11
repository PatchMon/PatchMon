package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

func TestRefusePatchByLicence(t *testing.T) {
	SetMacOS(MacOSHooks{})
	darwin := "darwin"
	cases := []struct {
		name string
		host models.Host
		code string
	}{
		{"host whose report the licence refused", models.Host{OSType: "unknown", LicenseRefusedPlatform: &darwin}, "host_license_refused"},
		{"Mac without the macOS module", models.Host{OSType: "macOS"}, "module_not_available"},
		{"Linux host", models.Host{OSType: "Ubuntu"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			refused := refusePatchByLicence(rec, httptest.NewRequest(http.MethodPost, "/", nil), &c.host)
			if refused != (c.code != "") {
				t.Fatalf("refused=%v, want code %q", refused, c.code)
			}
			if c.code != "" && (rec.Code != http.StatusPaymentRequired || !strings.Contains(rec.Body.String(), c.code)) {
				t.Fatalf("%d %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestReportedPlatform(t *testing.T) {
	mac := "macos"
	if got := reportedPlatform(&models.Host{OSType: "Linux", PackageManager: &mac}); got != "darwin" {
		t.Fatalf("package manager macos: %q", got)
	}
	if got := reportedPlatform(&models.Host{OSType: "macOS"}); got != "darwin" {
		t.Fatalf("os macOS: %q", got)
	}
	if got := reportedPlatform(&models.Host{OSType: "Ubuntu"}); got != "linux" {
		t.Fatalf("os Ubuntu: %q", got)
	}
}
