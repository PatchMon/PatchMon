package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func pendingFixture(t *testing.T, perms string, pending string) (*database.DB, *PendingConfigStore) {
	t.Helper()
	d := pgtest.OpenEmpty(t)
	ctx := context.Background()
	for _, sql := range []string{
		`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key, agent_permissions) VALUES ('h', 'h', 'linux', '1', NOW(), 'h', 'h', NULLIF('` + perms + `', '')::jsonb)`,
		`INSERT INTO host_pending_config (host_id, docker_enabled, apply_requested_at, apply_snapshot, created_at, updated_at) VALUES ('h', true, NOW(), ` + pending + `, NOW(), NOW())`,
	} {
		if _, err := d.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	return d, NewPendingConfigStore(d)
}

func snapshotOf(t *testing.T, d *database.DB) (map[string]any, bool) {
	t.Helper()
	var raw []byte
	err := d.RawQueryRow(context.Background(), `SELECT apply_snapshot FROM host_pending_config WHERE host_id = 'h'`).Scan(&raw)
	if err != nil {
		return nil, false
	}
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	return m, true
}

const dockerOnSnapshot = `'{"docker_enabled":true,"compliance_enabled":false,"compliance_on_demand_only":false,"compliance_openscap_enabled":false,"compliance_docker_bench_enabled":false}'::jsonb`

func TestAFailedSendDoesNotOverwriteANewerApply(t *testing.T) {
	d, s := pendingFixture(t, "", dockerOnSnapshot)
	ctx := context.Background()
	_, err := s.Deliver(ctx, "h", true, func(Delivery) error {
		if _, err := d.Exec(ctx, `INSERT INTO host_pending_config (host_id, docker_enabled, apply_requested_at, apply_snapshot, created_at, updated_at)
			VALUES ('h', false, NOW(), '{"docker_enabled":false,"marker":"newer"}'::jsonb, NOW(), NOW())`); err != nil {
			t.Fatal(err)
		}
		return errors.New("send failed")
	})
	if err == nil {
		t.Fatal("the send error is returned")
	}
	if m, ok := snapshotOf(t, d); !ok || m["marker"] != "newer" {
		t.Fatalf("the newer Apply's snapshot was overwritten: %v", m)
	}

	d2, s2 := pendingFixture(t, "", dockerOnSnapshot)
	if _, err := s2.Deliver(ctx, "h", true, func(Delivery) error { return errors.New("send failed") }); err == nil {
		t.Fatal("the send error is returned")
	}
	if m, ok := snapshotOf(t, d2); !ok || m["docker_enabled"] != true {
		t.Fatalf("with no newer Apply the delivered snapshot is queued again: %v", m)
	}
}

func TestSettlingClearsWhatAHostLockHeldOff(t *testing.T) {
	d, s := pendingFixture(t, `{"allow_docker_socket":false}`, dockerOnSnapshot)
	got, err := s.Deliver(context.Background(), "h", true, func(Delivery) error { return nil })
	if err != nil || got == nil || got.Applied.DockerEnabled {
		t.Fatalf("delivery %+v %v", got, err)
	}
	if _, ok := snapshotOf(t, d); ok {
		t.Fatal("a pending docker on that policy.yaml forbids must not stay pending")
	}
}

func TestARequestWithoutASnapshotDeliversWhatIsPending(t *testing.T) {
	d, s := pendingFixture(t, "", "NULL")
	got, err := s.Deliver(context.Background(), "h", true, func(Delivery) error { return nil })
	if err != nil || got == nil || !got.Applied.DockerEnabled {
		t.Fatalf("delivery %+v %v", got, err)
	}
	if _, ok := snapshotOf(t, d); ok {
		t.Fatal("the delivered pending row is removed")
	}
}

func TestNeedsDelivery(t *testing.T) {
	ctx := context.Background()
	d, s := pendingFixture(t, "", dockerOnSnapshot)
	if need, err := s.NeedsDelivery(ctx, "h"); err != nil || !need {
		t.Fatalf("a requested Apply: %v %v", need, err)
	}
	if _, err := d.Exec(ctx, `UPDATE host_pending_config SET apply_requested_at = NULL`); err != nil {
		t.Fatal(err)
	}
	if need, err := s.NeedsDelivery(ctx, "h"); err != nil || need {
		t.Fatalf("pending values nobody applied are not delivered on connect: %v %v", need, err)
	}
	if _, err := d.Exec(ctx, `DELETE FROM host_pending_config; UPDATE hosts SET integrations_reapply_at = NOW()`); err != nil {
		t.Fatal(err)
	}
	if need, err := s.NeedsDelivery(ctx, "h"); err != nil || !need {
		t.Fatalf("a lost delivery: %v %v", need, err)
	}
	if need, err := s.NeedsDelivery(ctx, "nope"); err != nil || need {
		t.Fatalf("an unknown host: %v %v", need, err)
	}
}
