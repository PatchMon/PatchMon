package store

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

// Rollout rings verify later rings from the versions ring 1 hosts have installed; this pins down which
// rows still exist after a post-patch report.
func TestWindowsUpdateAndMacOSUpdateRowsExistOnlyWhileMissing(t *testing.T) {
	d, hosts := identityTestDB(t)
	ctx := context.Background()
	reports := NewReportStore(d)
	tag := uuid.NewString()[:8]
	kb, app, mac, brew := "Cumulative Update (KB50"+tag+")", "7zip-"+tag, "Safari-"+tag, "curl-"+tag
	str := func(s string) *string { return &s }
	row := func(hostID, name string) (string, bool, bool) {
		t.Helper()
		var current string
		var unverifiable bool
		err := d.RawQueryRow(ctx, `SELECT hp.current_version, (hp.wua_guid IS NOT NULL OR COALESCE(hp.category, '') = 'macos-update')
			FROM host_packages hp JOIN packages p ON p.id = hp.package_id WHERE hp.host_id = $1 AND p.name = $2`, hostID, name).Scan(&current, &unverifiable)
		return current, unverifiable, err == nil
	}
	report := func(hostID, osType, pm string, pkgs ...ReportPackage) {
		t.Helper()
		if _, err := reports.ProcessReport(ctx, hostID, &ReportPayload{OSType: osType, OSVersion: "1", PackageManager: pm, Packages: pkgs}, FullReport(), ReportHashes{}); err != nil {
			t.Fatal(err)
		}
	}

	win := pendingHost(t, hosts)
	report(win.ID, "Windows", "windows",
		ReportPackage{Name: kb, Category: "Windows Update", WUAGuid: "g-" + tag, CurrentVersion: "pending", AvailableVersion: str("KB50" + tag), NeedsUpdate: true},
		ReportPackage{Name: app, WingetID: "7zip.7zip", CurrentVersion: "23.01", AvailableVersion: str("24.08"), NeedsUpdate: true})
	if _, unverifiable, ok := row(win.ID, kb); !ok || !unverifiable {
		t.Fatalf("missing Windows Update row: present %v, unverifiable %v", ok, unverifiable)
	}
	report(win.ID, "Windows", "windows",
		ReportPackage{Name: kb, Category: "Windows Update", WUAGuid: "g-" + tag, CurrentVersion: "pending restart", AvailableVersion: str("KB50" + tag)},
		ReportPackage{Name: app, WingetID: "7zip.7zip", CurrentVersion: "24.08"})
	if current, _, ok := row(win.ID, kb); !ok || current != "pending restart" {
		t.Errorf("installed, restart pending: %q %v", current, ok)
	}
	report(win.ID, "Windows", "windows", ReportPackage{Name: app, WingetID: "7zip.7zip", CurrentVersion: "24.08"})
	if _, _, ok := row(win.ID, kb); ok {
		t.Error("an installed Windows Update is no longer reported, so no row carries its installed version")
	}
	if current, unverifiable, ok := row(win.ID, app); !ok || current != "24.08" || unverifiable {
		t.Errorf("winget row: %q %v %v", current, unverifiable, ok)
	}

	m := pendingHost(t, hosts)
	report(m.ID, "macOS", "macos",
		ReportPackage{Name: mac, Category: "macos-update", CurrentVersion: "", AvailableVersion: str("18.1"), NeedsUpdate: true},
		ReportPackage{Name: brew, Category: "formula", CurrentVersion: "8.9", AvailableVersion: str("8.10"), NeedsUpdate: true})
	if _, unverifiable, ok := row(m.ID, mac); !ok || !unverifiable {
		t.Fatalf("missing macOS update row: present %v, unverifiable %v", ok, unverifiable)
	}
	report(m.ID, "macOS", "macos", ReportPackage{Name: brew, Category: "formula", CurrentVersion: "8.10"})
	if _, _, ok := row(m.ID, mac); ok {
		t.Error("an installed macOS update is no longer reported")
	}
	if current, unverifiable, ok := row(m.ID, brew); !ok || current != "8.10" || unverifiable {
		t.Errorf("Homebrew row: %q %v %v", current, unverifiable, ok)
	}
}
