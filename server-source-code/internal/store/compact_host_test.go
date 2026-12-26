package store

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/google/uuid"
)

func TestCompactHostHasEverythingButTheInventory(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := context.Background()
	hosts := NewHostsStore(d)
	h := &models.Host{FriendlyName: "compact", OSType: "debian", OSVersion: "12", Status: "active", ApiID: "patchmon_compact", ApiKey: "k"}
	if err := hosts.Create(ctx, h); err != nil {
		t.Fatal(err)
	}
	var sets []string
	rows, err := d.Raw(ctx, `SELECT column_name, data_type FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'hosts'
		AND column_name NOT IN ('id', 'api_id', 'enrolment_token_id', 'awaiting_post_patch_report_run_id', 'compliance_scanner_status')`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var name, typ string
		if err := rows.Scan(&name, &typ); err != nil {
			t.Fatal(err)
		}
		value := map[string]string{"text": "'" + strings.Repeat(name, 64)[:64] + "'", "jsonb": `'["` + name + `"]'`, "boolean": "true", "integer": "7", "double precision": "7.5"}[typ]
		if value == "" {
			value = "NOW()"
		}
		sets = append(sets, name+" = "+value)
	}
	rows.Close()
	if _, err := d.Exec(ctx, `UPDATE hosts SET `+strings.Join(sets, ", ")+`, compliance_scanner_status = '{"status": "ready", "install_events": [{"step": "done"}]}' WHERE id = $1`, h.ID); err != nil {
		t.Fatal(err)
	}
	want, err := hosts.GetWithInventory(ctx, h.ID)
	if err != nil || len(want.DiskDetails) == 0 || len(want.NetworkInterfaces) == 0 || len(want.DNSServers) == 0 || !strings.Contains(string(want.ComplianceScannerStatus), "install_events") {
		t.Fatalf("the whole host: %+v, %v", want, err)
	}
	want.DiskDetails, want.NetworkInterfaces, want.DNSServers, want.ComplianceScannerStatus = nil, nil, nil, models.JSON(`{"status": "ready"}`)
	byID, err := hosts.GetByID(ctx, h.ID)
	if err != nil || !reflect.DeepEqual(byID, want) {
		t.Errorf("by ID:\n%+v\nwant\n%+v\n%v", byID, want, err)
	}
	byAPIID, err := hosts.GetByApiID(ctx, h.ApiID)
	if err != nil || !reflect.DeepEqual(byAPIID, want) {
		t.Errorf("by API ID:\n%+v\nwant\n%+v\n%v", byAPIID, want, err)
	}
	if none, err := hosts.GetWithInventory(ctx, uuid.NewString()); none != nil || err != nil {
		t.Errorf("an unknown host: %v, %v", none, err)
	}
	if _, err := d.Exec(ctx, `UPDATE hosts SET compliance_scanner_status = '"text"' WHERE id = $1`, h.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := hosts.GetByID(ctx, h.ID); err != nil || len(got.ComplianceScannerStatus) != 0 {
		t.Errorf("a status that is no object: %s, %v", got.ComplianceScannerStatus, err)
	}
}

func TestInterfacesBeforeReadsOnlyMACs(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := context.Background()
	h := &models.Host{FriendlyName: "macs", OSType: "debian", OSVersion: "12", Status: "active", ApiID: "patchmon_macs", ApiKey: "k"}
	if err := NewHostsStore(d).Create(ctx, h); err != nil {
		t.Fatal(err)
	}
	links := NewHypervisorsStore(d)
	for _, c := range []struct {
		stored   string
		withMACs bool
		any      bool
		macs     []string
	}{
		{`NULL`, true, false, nil},
		{`'[]'`, true, true, nil},
		{`'"text"'`, true, true, nil},
		{`'[{"name": "lo"}, {"name": "a", "macAddress": ""}, {"macAddress": "02:00:00:00:00:AA"}, {"macAddress": "02:00:00:00:00:aa"}, {"macAddress": "02:00:00:00:00:01"}]'`, true, true, []string{"02:00:00:00:00:01", "02:00:00:00:00:aa"}},
		{`'[{"macAddress": "02:00:00:00:00:AA"}]'`, false, true, nil},
	} {
		if _, err := d.Exec(ctx, `UPDATE hosts SET network_interfaces = `+c.stored+` WHERE id = $1`, h.ID); err != nil {
			t.Fatal(err)
		}
		had, err := links.InterfacesBefore(ctx, h.ID, c.withMACs)
		slices.Sort(had.MACs)
		if err != nil || had.Any != c.any || !slices.Equal(had.MACs, c.macs) {
			t.Errorf("%s: %+v, %v", c.stored, had, err)
		}
	}
}
