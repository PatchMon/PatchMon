package store

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestValidPackageHomepage(t *testing.T) {
	tests := map[string]string{
		"https://brew.sh":                                  "https://brew.sh",
		"  http://example.com/x?y=1  ":                     "http://example.com/x?y=1",
		"javascript:alert(1)":                              "",
		"ftp://example.com":                                "",
		"https://user:pw@example.com":                      "",
		"https://":                                         "",
		"https://exa\nmple.com":                            "",
		"https://example.com/" + strings.Repeat("a", 2048): "",
		"": "",
	}
	for in, want := range tests {
		if got := validPackageHomepage(in); got != want {
			t.Errorf("validPackageHomepage(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBuildMacOSMetadataPayload(t *testing.T) {
	yes := true
	raw, err := buildMacOSMetadataPayload([]ReportPackage{
		{Name: "youtube-dl", Homepage: "https://ytdl-org.github.io", Deprecated: true, DeprecationReason: strings.Repeat("r", 600)},
		{Name: "firefox", Homepage: "javascript:x", AutoUpdates: true, DeprecationReason: "ignored when not deprecated", InstalledOnRequest: &yes},
		{Name: "firefox", Disabled: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	var rows []macOSMetadataRow
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("got %d rows, want 2 (duplicate names dropped)", len(rows))
	}
	ytdl, ff := rows[0], rows[1]
	if ytdl.Homepage == nil || *ytdl.Homepage != "https://ytdl-org.github.io" || !ytdl.Deprecated {
		t.Errorf("youtube-dl row = %+v", ytdl)
	}
	if ytdl.DeprecationReason == nil || len([]rune(*ytdl.DeprecationReason)) != maxPackageDeprecationReasonLen {
		t.Errorf("deprecation reason not capped: %v", ytdl.DeprecationReason)
	}
	if ff.Homepage != nil || ff.DeprecationReason != nil || !ff.AutoUpdates || ff.Disabled {
		t.Errorf("firefox row = %+v", ff)
	}
}

func TestHostPackagesInstalledOnRequestOnlyForMacOS(t *testing.T) {
	no := false
	avail := "1.7.2"
	pkgs := []ReportPackage{{Name: "jq", CurrentVersion: "1.7.1", AvailableVersion: &avail, InstalledOnRequest: &no}}
	ids := map[string]string{"jq": "p1"}
	decode := func(macOS bool) hostPackageRow {
		raw, err := buildHostPackagesPayload("h1", pkgs, ids, nil, nil, nil, macOS)
		if err != nil {
			t.Fatal(err)
		}
		var rows []hostPackageRow
		if err := json.Unmarshal(raw, &rows); err != nil {
			t.Fatal(err)
		}
		return rows[0]
	}
	if mac := decode(true); mac.InstalledOnRequest == nil || *mac.InstalledOnRequest {
		t.Errorf("macOS row installed_on_request = %v, want false", mac.InstalledOnRequest)
	}
	linux := decode(false)
	if linux.InstalledOnRequest != nil {
		t.Errorf("non-macOS row installed_on_request = %v, want null", *linux.InstalledOnRequest)
	}
	if linux.AvailableVersion != "1.7.2" || linux.NeedsUpdate {
		t.Errorf("available_version must be kept when needs_update is false: %+v", linux)
	}
}

func TestPackagesListFiltersDeprecatedAndRequestedOnly(t *testing.T) {
	host := "h1"
	where, _ := packagesListWhereSQL(packagesListFilters{Deprecated: true}, "p")
	if !strings.Contains(where, "(p.deprecated OR p.disabled)") {
		t.Errorf("deprecated filter missing: %s", where)
	}
	where, _ = packagesListWhereSQL(packagesListFilters{RequestedOnly: true}, "p")
	if strings.Contains(where, "installed_on_request") {
		t.Errorf("requested_only applied without a host: %s", where)
	}
	where, _ = packagesListWhereSQL(packagesListFilters{HostID: &host, RequestedOnly: true}, "p")
	if !strings.Contains(where, "hph.installed_on_request IS NOT FALSE") {
		t.Errorf("requested_only filter missing: %s", where)
	}
	sqlText, _ := listPackagesSQL(packagesListFilters{HostID: &host}, "name", "asc", 10, 0)
	if !strings.Contains(sqlText, "hph.installed_on_request") || !strings.Contains(sqlText, "p.homepage") {
		t.Errorf("host-scoped list does not select metadata: %s", sqlText)
	}
}

func TestPackagesListCategoryFilter(t *testing.T) {
	one := "formula"
	where, args := packagesListWhereSQL(packagesListFilters{Category: &one}, "p")
	if !strings.Contains(where, "p.category = $1") || len(args) != 1 || args[0] != "formula" {
		t.Errorf("single category: %s %v", where, args)
	}
	many := " formula, cask,,formula "
	where, args = packagesListWhereSQL(packagesListFilters{Category: &many}, "p")
	if !strings.Contains(where, "p.category = ANY($1::text[])") {
		t.Errorf("list category: %s", where)
	}
	if got, ok := args[0].([]string); !ok || len(got) != 2 || got[0] != "formula" || got[1] != "cask" {
		t.Errorf("list args = %v", args)
	}
	blank := " , "
	where, args = packagesListWhereSQL(packagesListFilters{Category: &blank}, "p")
	if strings.Contains(where, "category") || len(args) != 0 {
		t.Errorf("blank list filtered: %s %v", where, args)
	}
}
