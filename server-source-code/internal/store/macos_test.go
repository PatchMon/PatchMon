package store

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestIsMacOSHost(t *testing.T) {
	pm := func(s string) *string { return &s }
	tests := []struct {
		name string
		pm   *string
		os   string
		want bool
	}{
		{name: "macos package manager", pm: pm("macos"), os: "unknown", want: true},
		{name: "macOS os type before first report", os: "macOS", want: true},
		{name: "darwin os type", os: "Darwin", want: true},
		{name: "debian", pm: pm("apt"), os: "Debian GNU/Linux", want: false},
		{name: "freebsd", pm: pm("pkg"), os: "FreeBSD", want: false},
		{name: "nothing known", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsMacOSHost(tt.pm, tt.os); got != tt.want {
				t.Errorf("IsMacOSHost() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMSCPIsAnOSBenchmarkProfileType(t *testing.T) {
	if !slices.Contains(ValidProfileTypes, "mscp") {
		t.Error("mscp is not a valid profile type")
	}
	for typ, want := range map[string]bool{"openscap": true, "mscp": true, "docker-bench": false, "oscap-docker": false, "": false} {
		if got := IsOSBenchmarkProfileType(typ); got != want {
			t.Errorf("IsOSBenchmarkProfileType(%q) = %v, want %v", typ, got, want)
		}
	}
}

func TestComplianceDashboardHostPlatformJSON(t *testing.T) {
	b, err := json.Marshal(ComplianceDashboardHost{OSType: "macOS", IsMacOS: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"os_type":"macOS"`) || !strings.Contains(string(b), `"is_macos":true`) {
		t.Errorf("json = %s", b)
	}
}
