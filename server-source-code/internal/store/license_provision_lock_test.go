package store

import (
	"context"
	"errors"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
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
