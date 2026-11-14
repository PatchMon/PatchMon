package store

import (
	"context"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestAlertConfigGetAllHidesRetiredRDPType(t *testing.T) {
	d := pgtest.Open(t)
	ctx := context.Background()
	if _, err := d.Exec(ctx, `INSERT INTO alert_config (id, alert_type, is_enabled, default_severity, auto_assign_enabled, notification_enabled, updated_at)
		VALUES (gen_random_uuid()::TEXT, 'rdp_session_started', true, 'informational', false, true, NOW())
		ON CONFLICT (alert_type) DO NOTHING`); err != nil {
		t.Fatal(err)
	}

	configs, err := NewAlertConfigStore(d).GetAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sawSSH := false
	for _, c := range configs {
		if c.AlertType == "rdp_session_started" {
			t.Fatal("GetAll returned rdp_session_started")
		}
		if c.AlertType == "ssh_session_started" {
			sawSSH = true
		}
	}
	if !sawSSH {
		t.Fatal("GetAll lost ssh_session_started")
	}

	var n int
	if err := d.RawQueryRow(ctx, `SELECT count(*) FROM alert_config WHERE alert_type = 'rdp_session_started'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("rdp_session_started row must stay in the database: n=%d err=%v", n, err)
	}
}
