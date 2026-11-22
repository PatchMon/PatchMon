package migrate_test

import (
	"context"
	"testing"

	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
)

func TestCalendarPermissionsBackfill(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	migrateTo(t, pmmigrate.Open, dbURL, 106)
	for _, r := range []struct {
		role                      string
		dashboard, hosts, reports bool
	}{
		{"cal_dash", true, false, false},
		{"cal_hosts", false, true, false},
		{"cal_reports", false, false, true},
		{"cal_none", false, false, false},
	} {
		if _, err := conn.Exec(ctx, `INSERT INTO role_permissions (id, role, can_view_dashboard, can_view_hosts, can_view_reports, can_manage_settings, updated_at)
			VALUES ($1, $1, $2, $3, $4, true, NOW())`, r.role, r.dashboard, r.hosts, r.reports); err != nil {
			t.Fatal(err)
		}
	}
	migrateTo(t, pmmigrate.Open, dbURL, 107)
	rows, err := conn.Query(ctx, `SELECT role, can_view_calendar, can_subscribe_calendar,
		(can_view_hosts OR can_view_reports OR can_view_dashboard) FROM role_permissions`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := 0
	for rows.Next() {
		var role string
		var view, subscribe, before bool
		if err := rows.Scan(&role, &view, &subscribe, &before); err != nil {
			t.Fatal(err)
		}
		if view != before || subscribe != before {
			t.Errorf("%s: view=%v subscribe=%v, want both %v", role, view, subscribe, before)
		}
		if role == "cal_none" && view {
			t.Errorf("a role with no view permission gained the calendar")
		}
		seen++
	}
	if seen < 4 {
		t.Fatalf("checked %d roles", seen)
	}
	migrateTo(t, pmmigrate.Open, dbURL, 106)
	var cols int
	if err := conn.QueryRow(ctx, `SELECT COUNT(*) FROM information_schema.columns WHERE table_name = 'role_permissions'
		AND column_name IN ('can_view_calendar', 'can_subscribe_calendar')`).Scan(&cols); err != nil {
		t.Fatal(err)
	}
	if cols != 0 {
		t.Fatalf("down left %d calendar permission columns", cols)
	}
}
