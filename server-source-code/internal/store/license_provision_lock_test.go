package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/google/uuid"
)

func TestProvisionLockRefusesAOneConnectionPool(t *testing.T) {
	d, err := database.NewFromURL(context.Background(), pgtest.URL(t), 1, 1, &config.Config{DBConnectTimeout: 5})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	ran := false
	err = NewLicenseStore(d).WithProvisionLock(context.Background(), func(context.Context) error {
		ran = true
		return nil
	})
	if !errors.Is(err, ErrProvisionPoolTooSmall) || ran {
		t.Fatalf("one-connection pool: err=%v ran=%v", err, ran)
	}
}

func TestProvisionLockOutlivesACancelledCaller(t *testing.T) {
	d := pgtest.Open(t)
	ctx, cancel := context.WithCancel(context.Background())
	var inner error
	err := NewLicenseStore(d).WithProvisionLock(ctx, func(lctx context.Context) error {
		cancel()
		_, inner = NewLicenseStore(d).State(lctx)
		return inner
	})
	if err != nil || inner != nil {
		t.Fatalf("work after the caller went away: err=%v inner=%v", err, inner)
	}
}

func TestProvisioningWorksWhileAnotherHolderHasOneOfTwoConnections(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	d, err := database.NewFromURL(ctx, pgtest.URL(t), 2, 1, &config.Config{DBConnectTimeout: 5})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	other, err := d.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Rollback(context.Background()) }()
	licences := NewLicenseStore(d)
	if err := licences.WithProvisionLock(ctx, func(lctx context.Context) error {
		short, stop := context.WithTimeout(lctx, 5*time.Second)
		defer stop()
		_, err := licences.State(short)
		return err
	}); err != nil {
		t.Errorf("provisioning with one connection left: %v", err)
	}
}

func TestDeletingAFeedNeedsOneConnection(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	d, err := database.NewFromURL(ctx, pgtest.URL(t), 1, 1, &config.Config{DBConnectTimeout: 5})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	userID, feed := uuid.NewString(), uuid.NewString()
	if _, err := d.Exec(ctx, `INSERT INTO users (id, username, email, role, updated_at) VALUES ($1, $1, $1 || '@example.test', 'user', now())`, userID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, userID) })
	if _, err := d.Exec(ctx, `INSERT INTO calendar_feeds (id, user_id, name, secret_hash) VALUES ($1, $2, 'Ops', '\x00')`, feed, userID); err != nil {
		t.Fatal(err)
	}
	owner, refused, err := NewCalendarStore(d).DeleteAnyFeed(ctx, feed, func(perms *PermissionsStore, role string) bool {
		p, err := perms.GetByRole(ctx, role)
		if err != nil || p == nil {
			t.Errorf("permissions of %q: %v", role, err)
		}
		return err == nil
	})
	if err != nil || refused || owner != userID {
		t.Errorf("owner %q, refused %v, %v", owner, refused, err)
	}
}
