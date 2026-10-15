package store

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"
)

func TestHomebrewMetadataStaysOnTheMacHostRow(t *testing.T) {
	d, hosts := identityTestDB(t)
	ctx := context.Background()
	mac := pendingHost(t, hosts)
	linux := pendingHost(t, hosts)
	tag := "brewmeta-" + uuid.New().String()[:8]
	shared, ytdl, pages, safari := tag+"-curl", tag+"-youtube-dl", tag+"-Pages", tag+"-Safari"
	yes, no := true, false
	avail := "8.10"

	reports := NewReportStore(d)
	if _, err := reports.ProcessReport(ctx, linux.ID, &ReportPayload{
		OSType: "Ubuntu", OSVersion: "24.04", PackageManager: "apt",
		Packages: []ReportPackage{{Name: shared, CurrentVersion: "8.5", Homepage: "https://evil.example", Deprecated: true}},
	}, FullReport(), ReportHashes{}); err != nil {
		t.Fatal(err)
	}
	if _, err := reports.ProcessReport(ctx, mac.ID, &ReportPayload{
		OSType: "macOS", OSVersion: "15.1", PackageManager: "macos",
		Repositories: []ReportRepository{
			{Name: "homebrew/core", URL: "https://github.com/Homebrew/homebrew-core", Distribution: "homebrew/core", RepoType: "homebrew-tap", IsEnabled: true, IsSecure: true},
			{Name: "Mac App Store", URL: "https://apps.apple.com", Distribution: "Mac App Store", RepoType: "app-store", IsEnabled: true, IsSecure: true},
			{Name: "Apple Software Update", Distribution: "Apple Software Update", RepoType: "softwareupdate", IsEnabled: true, IsSecure: true},
		},
		Packages: []ReportPackage{
			{Name: shared, Category: "formula", SourceRepository: "homebrew/core", CurrentVersion: "8.9", AvailableVersion: &avail, Homepage: "https://curl.se", InstalledOnRequest: &no},
			{Name: ytdl, Category: "formula", SourceRepository: "homebrew/core", CurrentVersion: "1.0", Deprecated: true, DeprecationReason: "unmaintained", InstalledOnRequest: &yes},
			{Name: pages, Category: "app-store", SourceRepository: "Mac App Store", CurrentVersion: "14.2", Homepage: "https://apps.apple.com/app/id409201541"},
			{Name: safari, Category: "macos-update", SourceRepository: "Apple Software Update", CurrentVersion: "18.0"},
		},
	}, FullReport(), ReportHashes{}); err != nil {
		t.Fatal(err)
	}

	pkgs := NewPackagesStore(d)
	detail, err := pkgs.GetByID(ctx, shared)
	if err != nil || detail == nil {
		t.Fatalf("detail: %v", err)
	}
	if detail.Category != nil {
		t.Errorf("macOS report wrote packages.category on a package Linux also has: %v", *detail.Category)
	}
	if yd, _ := pkgs.GetByID(ctx, ytdl); yd == nil || yd.Category != nil {
		t.Errorf("macOS report wrote packages.category on a Mac-only package")
	}
	for _, hp := range detail.HostPackages {
		switch hp.HostID {
		case mac.ID:
			if hp.Category == nil || *hp.Category != "formula" {
				t.Errorf("mac host category = %v", hp.Category)
			}
			if hp.Homepage == nil || *hp.Homepage != "https://curl.se" || hp.InstalledOnRequest == nil || *hp.InstalledOnRequest {
				t.Errorf("mac row = %+v", hp.MacOSHostPackageFieldsSnake)
			}
			if hp.AvailableVersion == nil || *hp.AvailableVersion != "8.10" {
				t.Errorf("mac available_version = %v", hp.AvailableVersion)
			}
		case linux.ID:
			if hp.Homepage != nil || hp.Category != nil || hp.Deprecated || hp.Disabled || hp.AutoUpdates || hp.DeprecationReason != nil || hp.InstalledOnRequest != nil {
				t.Errorf("linux row carries Homebrew metadata: %+v", hp.MacOSHostPackageFieldsSnake)
			}
		}
	}

	hostEntries, _, err := pkgs.GetHosts(ctx, ytdl, GetHostsParams{})
	if err != nil || len(hostEntries) != 1 || !hostEntries[0].Deprecated || hostEntries[0].DeprecationReason == nil {
		t.Errorf("GetHosts: %+v %v", hostEntries, err)
	}

	for name, repo := range map[string]string{shared: "homebrew/core", pages: "Mac App Store", safari: "Apple Software Update"} {
		dd, err := pkgs.GetByID(ctx, name)
		if err != nil || dd == nil {
			t.Fatalf("detail %s: %v", name, err)
		}
		linked := false
		for _, hp := range dd.HostPackages {
			if hp.HostID == mac.ID && hp.SourceRepoName != nil && *hp.SourceRepoName == repo {
				linked = true
			}
		}
		if !linked {
			t.Errorf("%s not linked to source repository %q", name, repo)
		}
	}

	sorted, _, _, err := pkgs.List(ctx, ListParams{Search: tag, Host: mac.ID, Sort: "category"})
	if err != nil || len(sorted) != 4 || sorted[0].Name != pages || sorted[3].Name != safari {
		names := []string{}
		for _, p := range sorted {
			names = append(names, p.Name)
		}
		t.Errorf("host-scoped category sort = %v %v", names, err)
	}

	fleet, _, _, err := pkgs.List(ctx, ListParams{Search: tag, Deprecated: true})
	if err != nil || len(fleet) != 1 || fleet[0].Name != ytdl || fleet[0].DeprecatedHostCount != 1 || fleet[0].Deprecated != nil {
		t.Errorf("fleet deprecated list = %+v %v", fleet, err)
	}
	all, _, _, err := pkgs.List(ctx, ListParams{Search: tag})
	if err != nil || len(all) != 4 {
		t.Fatalf("fleet list = %+v %v", all, err)
	}
	for _, p := range all {
		if p.Name == shared && p.DeprecatedHostCount != 0 {
			t.Errorf("Linux deprecated flag leaked into the count: %d", p.DeprecatedHostCount)
		}
		for _, ref := range p.PackageHosts {
			if ref.HostID == linux.ID && ref.Homepage != nil {
				t.Errorf("linux packageHosts ref carries homepage")
			}
		}
	}

	requested, _, _, err := pkgs.List(ctx, ListParams{Search: tag, Host: mac.ID, RequestedOnly: true})
	if err != nil || len(requested) != 3 {
		t.Errorf("requested_only should drop only the dependency-installed formula: %d %v", len(requested), err)
	}
	for _, p := range requested {
		if p.Name == shared {
			t.Errorf("dependency-installed %s survived requested_only", shared)
		}
		if p.Name == ytdl && (p.InstalledOnRequest == nil || !*p.InstalledOnRequest) {
			t.Errorf("ytdl installed_on_request = %v", p.InstalledOnRequest)
		}
	}
	linuxRequested, _, _, err := pkgs.List(ctx, ListParams{Search: tag, Host: linux.ID, RequestedOnly: true})
	if err != nil || len(linuxRequested) != 1 {
		t.Errorf("non-Homebrew rows must survive requested_only: %+v %v", linuxRequested, err)
	}

	formulas, _, _, err := pkgs.List(ctx, ListParams{Search: tag, Category: "formula"})
	if err != nil || len(formulas) != 2 {
		t.Errorf("fleet category=formula should match via Mac host rows: %d %v", len(formulas), err)
	}
	linuxFormula, _, _, err := pkgs.List(ctx, ListParams{Search: tag, Category: "formula", Host: linux.ID})
	if err != nil || len(linuxFormula) != 0 {
		t.Errorf("Linux host rows must not match category=formula: %d %v", len(linuxFormula), err)
	}
	macFormulas, _, _, err := pkgs.List(ctx, ListParams{Search: tag, Category: "formula", Host: mac.ID})
	if err != nil || len(macFormulas) != 2 {
		t.Errorf("mac host category=formula = %d %v", len(macFormulas), err)
	}
	linuxAll, _, _, err := pkgs.List(ctx, ListParams{Search: tag, Host: linux.ID})
	if err != nil || len(linuxAll) != 1 {
		t.Errorf("linux host list = %d %v", len(linuxAll), err)
	}
	fleetSorted, _, _, err := pkgs.List(ctx, ListParams{Search: tag, Sort: "category"})
	if err != nil || len(fleetSorted) != 4 || fleetSorted[0].Name != pages || fleetSorted[3].Name != safari {
		t.Errorf("fleet category sort should order by macOS host categories: %v", err)
	}
	cats, err := pkgs.GetCategories(ctx)
	if err != nil || !slices.Contains(cats, "formula") || !slices.Contains(cats, "app-store") {
		t.Errorf("categories = %v %v", cats, err)
	}
}
