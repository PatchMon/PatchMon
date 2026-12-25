package store

import (
	"context"
	"testing"
)

func TestDebianHostBecomesProxmoxWithoutADuplicate(t *testing.T) {
	d, hosts := identityTestDB(t)
	ctx := context.Background()
	host := pendingHost(t, hosts)
	reports := NewReportStore(d)
	count := func() (n int) {
		t.Helper()
		if err := d.RawQueryRow(ctx, `SELECT count(*) FROM hosts`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := count()
	for _, os := range [][2]string{{"Debian GNU/Linux", "13 (trixie)"}, {"Proxmox VE", "9.3.1"}} {
		if _, err := reports.ProcessReport(ctx, host.ID, &ReportPayload{
			OSType: os[0], OSVersion: os[1], PackageManager: "apt",
			Packages: []ReportPackage{{Name: "pve-manager", CurrentVersion: "9.3.1"}},
		}, FullReport(), ReportHashes{}); err != nil {
			t.Fatal(err)
		}
		got, err := hosts.GetByID(ctx, host.ID)
		if err != nil || got.OSType != os[0] || got.OSVersion != os[1] {
			t.Fatalf("host = %+v, %v; want %v", got, err, os)
		}
	}
	if after := count(); after != before {
		t.Errorf("hosts went from %d to %d", before, after)
	}
}
