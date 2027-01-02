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

func decodeHostPackageRows(t *testing.T, pkgs []ReportPackage, ids map[string]string, macOS bool) map[string]hostPackageRow {
	t.Helper()
	raw, err := buildHostPackagesPayload("h1", pkgs, ids, nil, nil, nil, macOS)
	if err != nil {
		t.Fatal(err)
	}
	var rows []hostPackageRow
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	out := make(map[string]hostPackageRow, len(rows))
	for _, r := range rows {
		out[r.PackageID] = r
	}
	return out
}

func TestHostPackageHomebrewMetadata(t *testing.T) {
	yes, no := true, false
	avail := "1.7.2"
	pkgs := []ReportPackage{
		{Name: "youtube-dl", Category: "formula", Homepage: "https://ytdl-org.github.io", Deprecated: true, DeprecationReason: strings.Repeat("r", 600), InstalledOnRequest: &yes},
		{Name: "firefox", Category: "cask", Homepage: "javascript:x", AutoUpdates: true, DeprecationReason: "dropped when not deprecated", InstalledOnRequest: &no},
		{Name: "Pages", Category: "app-store", Homepage: "https://apple.com", Deprecated: true, InstalledOnRequest: &yes},
		{Name: "jq", Category: "formula", CurrentVersion: "1.7.1", AvailableVersion: &avail},
	}
	ids := map[string]string{"youtube-dl": "p1", "firefox": "p2", "Pages": "p3", "jq": "p4"}
	rows := decodeHostPackageRows(t, pkgs, ids, true)

	ytdl := rows["p1"]
	if ytdl.Homepage != "https://ytdl-org.github.io" || !ytdl.Deprecated || ytdl.InstalledOnRequest == nil || !*ytdl.InstalledOnRequest {
		t.Errorf("formula row = %+v", ytdl)
	}
	if len([]rune(ytdl.DeprecationReason)) != maxPackageDeprecationReasonLen {
		t.Errorf("deprecation reason not capped: %d", len([]rune(ytdl.DeprecationReason)))
	}
	ff := rows["p2"]
	if ff.Homepage != "" || ff.DeprecationReason != "" || !ff.AutoUpdates || ff.InstalledOnRequest == nil || *ff.InstalledOnRequest {
		t.Errorf("cask row = %+v", ff)
	}
	if pages := rows["p3"]; pages.Homepage != "https://apple.com" || pages.Deprecated || pages.InstalledOnRequest != nil {
		t.Errorf("app-store row keeps its homepage but no Homebrew state: %+v", pages)
	}
	if jq := rows["p4"]; jq.AvailableVersion != "1.7.2" || jq.NeedsUpdate {
		t.Errorf("available_version must be kept when needs_update is false: %+v", jq)
	}
}

func TestLinuxHostPackageWithSameNameHasNoMetadata(t *testing.T) {
	yes := true
	pkgs := []ReportPackage{{Name: "curl", Category: "formula", Homepage: "https://curl.se", Deprecated: true, AutoUpdates: true, InstalledOnRequest: &yes}}
	ids := map[string]string{"curl": "p1"}
	if mac := decodeHostPackageRows(t, pkgs, ids, true)["p1"]; mac.Homepage == "" || !mac.Deprecated {
		t.Fatalf("mac row lost metadata: %+v", mac)
	}
	linux := decodeHostPackageRows(t, pkgs, ids, false)["p1"]
	if linux.Homepage != "" || linux.Deprecated || linux.Disabled || linux.AutoUpdates || linux.DeprecationReason != "" || linux.InstalledOnRequest != nil {
		t.Errorf("non-macOS row carries metadata: %+v", linux)
	}
}

func TestPackagesListFiltersDeprecatedAndRequestedOnly(t *testing.T) {
	host := "h1"
	where, _ := packagesListWhereSQL(packagesListFilters{Deprecated: true}, "p")
	if !strings.Contains(where, "EXISTS (SELECT 1 FROM host_packages hpd WHERE hpd.package_id = p.id AND (hpd.deprecated OR hpd.disabled))") {
		t.Errorf("fleet deprecated filter missing: %s", where)
	}
	where, _ = packagesListWhereSQL(packagesListFilters{HostID: &host, Deprecated: true}, "p")
	if !strings.Contains(where, "(hph.deprecated OR hph.disabled)") {
		t.Errorf("host deprecated filter missing: %s", where)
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
	if !strings.Contains(sqlText, "hph.installed_on_request") || !strings.Contains(sqlText, "hph.homepage") {
		t.Errorf("host-scoped list does not select metadata: %s", sqlText)
	}
	fleet, _ := listPackagesSQL(packagesListFilters{}, "name", "asc", 10, 0)
	if !strings.Contains(fleet, "deprecated_host_count") || strings.Contains(fleet, "host_packages") {
		t.Errorf("fleet list shape: %s", fleet)
	}
}

func TestPackagesListCategoryFilter(t *testing.T) {
	one := "net"
	where, args := packagesListWhereSQL(packagesListFilters{Category: &one}, "p")
	if where != "1=1 AND p.category = $1" || len(args) != 1 || args[0] != "net" {
		t.Errorf("single category: %s %v", where, args)
	}
	many := " net, libs,,net "
	where, args = packagesListWhereSQL(packagesListFilters{Category: &many}, "p")
	if where != "1=1 AND p.category = ANY($1::text[])" {
		t.Errorf("list category: %s", where)
	}
	if got, ok := args[0].([]string); !ok || len(got) != 2 || got[0] != "net" || got[1] != "libs" {
		t.Errorf("list args = %v", args)
	}
	blank := " , "
	where, args = packagesListWhereSQL(packagesListFilters{Category: &blank}, "p")
	if strings.Contains(where, "category") || len(args) != 0 {
		t.Errorf("blank list filtered: %s %v", where, args)
	}
}

func TestPackagesListCategoryFilterUsesHostCategoryForMacOS(t *testing.T) {
	host := "h1"
	linux := "net,libs"
	where, _ := packagesListWhereSQL(packagesListFilters{Category: &linux}, "p")
	if where != "1=1 AND p.category = ANY($1::text[])" {
		t.Errorf("non-macOS categories must keep the original predicate: %s", where)
	}
	where, _ = packagesListWhereSQL(packagesListFilters{Category: &linux, HostID: &host}, "p")
	if where != "1=1 AND p.category = ANY($1::text[])" {
		t.Errorf("non-macOS categories, host-scoped: %s", where)
	}
	mac := "formula"
	where, _ = packagesListWhereSQL(packagesListFilters{Category: &mac, HostID: &host}, "p")
	if where != "1=1 AND hph.category = $1" {
		t.Errorf("host-scoped macOS category: %s", where)
	}
	where, _ = packagesListWhereSQL(packagesListFilters{Category: &mac}, "p")
	if where != "1=1 AND EXISTS (SELECT 1 FROM host_packages hpc WHERE hpc.package_id = p.id AND hpc.category = $1)" {
		t.Errorf("fleet macOS category: %s", where)
	}
	mixed := "formula,net,cask"
	where, args := packagesListWhereSQL(packagesListFilters{Category: &mixed}, "p")
	if where != "1=1 AND (p.category = $1 OR EXISTS (SELECT 1 FROM host_packages hpc WHERE hpc.package_id = p.id AND hpc.category = ANY($2::text[])))" || args[0] != "net" {
		t.Errorf("mixed categories: %s %v", where, args)
	}
}

func TestHostPackageCategoryAndAppStoreHomepage(t *testing.T) {
	yes := true
	pkgs := []ReportPackage{
		{Name: "Pages", Category: "app-store", Homepage: "https://apps.apple.com/app/id409201541", Deprecated: true, InstalledOnRequest: &yes},
		{Name: "Safari", Category: "macos-update", Homepage: "https://apple.com"},
		{Name: "weird", Category: "net"},
	}
	ids := map[string]string{"Pages": "p1", "Safari": "p2", "weird": "p3"}
	rows := decodeHostPackageRows(t, pkgs, ids, true)
	if pages := rows["p1"]; pages.Category != "app-store" || pages.Homepage != "https://apps.apple.com/app/id409201541" || pages.Deprecated || pages.InstalledOnRequest != nil {
		t.Errorf("app-store row = %+v", pages)
	}
	if su := rows["p2"]; su.Category != "macos-update" || su.Homepage != "" {
		t.Errorf("softwareupdate row = %+v", su)
	}
	if w := rows["p3"]; w.Category != "" {
		t.Errorf("unknown category stored per host: %+v", w)
	}
	for _, r := range decodeHostPackageRows(t, pkgs, ids, false) {
		if r.Category != "" || r.Homepage != "" {
			t.Errorf("non-macOS row carries category or homepage: %+v", r)
		}
	}
}

func TestWithoutCategoriesDoesNotMutateInput(t *testing.T) {
	in := []ReportPackage{{Name: "jq", Category: "formula"}}
	out := withoutCategories(in)
	if out[0].Category != "" || in[0].Category != "formula" {
		t.Errorf("in=%+v out=%+v", in, out)
	}
}

func TestPackagesListCategorySort(t *testing.T) {
	if got := resolvePackagesListSort("category", "desc"); got != "category_sort DESC NULLS LAST, name ASC, id ASC" {
		t.Errorf("sort = %q", got)
	}
	host := "h1"
	scoped, _ := listPackagesSQL(packagesListFilters{HostID: &host}, "category", "asc", 10, 0)
	if !strings.Contains(scoped, "COALESCE(hph.category, p.category) AS category_sort") {
		t.Errorf("host-scoped sort column: %s", scoped)
	}
	fleet, _ := listPackagesSQL(packagesListFilters{}, "category", "asc", 10, 0)
	if !strings.Contains(fleet, "COALESCE(p.category, (SELECT MIN(hps.category) FROM host_packages hps") {
		t.Errorf("fleet category sort must fall back to macOS host categories: %s", fleet)
	}
	byName, _ := listPackagesSQL(packagesListFilters{}, "name", "asc", 10, 0)
	if strings.Contains(byName, "host_packages") {
		t.Errorf("non-category sorts must not read host_packages: %s", byName)
	}
}
