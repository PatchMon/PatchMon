package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/jackc/pgx/v5/pgconn"
)

// policyWriteOrder runs the statements a policy write's pending config sync makes for one host, in order:
// the CVE scanning stamp on hosts, then the pending config upsert.
func policyWriteOrder(ctx context.Context, d *database.DB, hostID string, between func()) error {
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := tx.Exec(ctx, `UPDATE hosts SET vuln_scan_enabled_at = NOW() WHERE id = $1`, hostID); err != nil {
		return err
	}
	between()
	if _, err := tx.Exec(ctx, `INSERT INTO host_pending_config (host_id, compliance_enabled, created_at, updated_at) VALUES ($1, true, NOW(), NOW())
		ON CONFLICT (host_id) DO UPDATE SET compliance_enabled = true`, hostID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func isDeadlock(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "40P01"
}

func TestDeliveryLocksInThePolicyWriteOrder(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := context.Background()
	setup := func() {
		t.Helper()
		for _, sql := range []string{`DELETE FROM host_pending_config`, `DELETE FROM hosts`,
			`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ('h', 'h', 'linux', '1', NOW(), 'h', 'h')`,
			`INSERT INTO host_pending_config (host_id, docker_enabled, apply_requested_at, created_at, updated_at) VALUES ('h', true, NOW(), NOW(), NOW())`} {
			if _, err := d.Exec(ctx, sql); err != nil {
				t.Fatal(err)
			}
		}
	}

	t.Run("pending row first deadlocks", func(t *testing.T) {
		setup()
		tx, err := d.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, `SELECT 1 FROM host_pending_config WHERE host_id = 'h' FOR UPDATE`); err != nil {
			t.Fatal(err)
		}
		writer := make(chan error, 1)
		stamped := make(chan struct{})
		go func() {
			writer <- policyWriteOrder(ctx, d, "h", func() { close(stamped) })
		}()
		<-stamped
		_, err = tx.Exec(ctx, `UPDATE hosts SET docker_enabled = true WHERE id = 'h'`)
		if !isDeadlock(err) && !isDeadlock(<-writer) {
			t.Fatal("the old order should deadlock against a policy write")
		}
	})

	t.Run("host row first does not", func(t *testing.T) {
		setup()
		s := NewPendingConfigStore(d)
		locked, release := make(chan struct{}), make(chan struct{})
		deliveryLocked = func() {
			close(locked)
			<-release
		}
		defer func() { deliveryLocked = func() {} }()
		delivered := make(chan error, 1)
		go func() {
			_, err := s.Deliver(ctx, "h", true, func(Delivery) error { return nil })
			delivered <- err
		}()
		<-locked
		writer := make(chan error, 1)
		go func() { writer <- policyWriteOrder(ctx, d, "h", func() {}) }()
		time.Sleep(300 * time.Millisecond)
		close(release)
		if err := <-delivered; err != nil {
			t.Fatalf("delivery: %v", err)
		}
		if err := <-writer; err != nil {
			t.Fatalf("policy write: %v", err)
		}
	})
}
