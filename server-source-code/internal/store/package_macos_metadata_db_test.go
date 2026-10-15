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
	shared, ytdl := tag+"-curl", tag+"-youtube-dl"
	yes, no := true, false
	avail := "8.10"

	reports := NewReportStore(d)
	if _, err := reports.ProcessReport(ctx, linux.ID, &ReportPayload{
		OSType: "Ubuntu", OSVersion: "24.04", PackageManager: "apt",
		Packages: []ReportPackage{{Name: shared, Category: "net", CurrentVersion: "8.5", Homepage: "https://evil.example", Deprecated: true}},
	}, FullReport(), ReportHashes{}); err != nil {
		t.Fatal(err)
	}
	if _, err := reports.ProcessReport(ctx, mac.ID, &ReportPayload{
		OSType: "macOS", OSVersion: "15.1", PackageManager: "macos",
		Packages: []ReportPackage{
			{Name: shared, Category: "formula", CurrentVersion: "8.9", AvailableVersion: &avail, Homepage: "https://curl.se", InstalledOnRequest: &no},
			{Name: ytdl, Category: "formula", CurrentVersion: "1.0", Deprecated: true, DeprecationReason: "unmaintained", InstalledOnRequest: &yes},
		},
	}, FullReport(), ReportHashes{}); err != nil {
		t.Fatal(err)
	}

	pkgs := NewPackagesStore(d)
	detail, err := pkgs.GetByID(ctx, shared)
	if err != nil || detail == nil {
		t.Fatalf("detail: %v", err)
	}
	if detail.Category == nil || *detail.Category != "net" {
		t.Errorf("macOS report overwrote the Linux package category: %v", detail.Category)
	}
	if yd, _ := pkgs.GetByID(ctx, ytdl); yd == nil || yd.Category == nil || *yd.Category != "formula" {
		t.Errorf("Mac-only package did not get its category")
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

	fleet, _, _, err := pkgs.List(ctx, ListParams{Search: tag, Deprecated: true})
	if err != nil || len(fleet) != 1 || fleet[0].Name != ytdl || fleet[0].DeprecatedHostCount != 1 || fleet[0].Deprecated != nil {
		t.Errorf("fleet deprecated list = %+v %v", fleet, err)
	}
	all, _, _, err := pkgs.List(ctx, ListParams{Search: tag})
	if err != nil || len(all) != 2 {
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
	if err != nil || len(requested) != 1 || requested[0].Name != ytdl || requested[0].InstalledOnRequest == nil || !*requested[0].InstalledOnRequest {
		t.Errorf("requested_only = %+v %v", requested, err)
	}
	linuxRequested, _, _, err := pkgs.List(ctx, ListParams{Search: tag, Host: linux.ID, RequestedOnly: true})
	if err != nil || len(linuxRequested) != 1 {
		t.Errorf("non-Homebrew rows must survive requested_only: %+v %v", linuxRequested, err)
	}

	formulas, _, _, err := pkgs.List(ctx, ListParams{Search: tag, Category: "formula"})
	if err != nil || len(formulas) != 2 {
		t.Errorf("fleet category=formula should match by Mac host row and packages.category: %d %v", len(formulas), err)
	}
	netRows, _, _, err := pkgs.List(ctx, ListParams{Search: tag, Category: "net"})
	if err != nil || len(netRows) != 1 || netRows[0].Name != shared {
		t.Errorf("fleet category=net = %d %v", len(netRows), err)
	}
	macFormulas, _, _, err := pkgs.List(ctx, ListParams{Search: tag, Category: "formula", Host: mac.ID})
	if err != nil || len(macFormulas) != 2 {
		t.Errorf("mac host category=formula = %d %v", len(macFormulas), err)
	}
	linuxNet, _, _, err := pkgs.List(ctx, ListParams{Search: tag, Category: "net", Host: linux.ID})
	if err != nil || len(linuxNet) != 1 {
		t.Errorf("linux host category=net = %d %v", len(linuxNet), err)
	}
	linuxFormula, _, _, err := pkgs.List(ctx, ListParams{Search: tag, Category: "formula", Host: linux.ID})
	if err != nil || len(linuxFormula) != 0 {
		t.Errorf("linux host category=formula = %d %v", len(linuxFormula), err)
	}
	cats, err := pkgs.GetCategories(ctx)
	if err != nil || !slices.Contains(cats, "formula") || !slices.Contains(cats, "net") {
		t.Errorf("categories = %v %v", cats, err)
	}
}
