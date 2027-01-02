package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// waitForAdvisoryWaiter blocks until another session in this database is queued on an advisory lock.
func waitForAdvisoryWaiter(t *testing.T, tx pgx.Tx) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var n int
		if err := tx.QueryRow(context.Background(), `SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no session queued on an advisory lock")
}

func TestRoleEditsRecheckTheCallerUnderTheAdminLock(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	perms := store.NewPermissionsStore(d)
	ph := NewPermissionsHandler(perms)
	mgr := "rx_" + uuid.New().String()[:8]
	if err := perms.UpsertRole(ctx, &models.RolePermission{ID: uuid.New().String(), Role: mgr, CanManageSettings: true, CanViewHosts: true, CanManageHosts: true}); err != nil {
		t.Fatal(err)
	}
	target := "rv_" + uuid.New().String()[:8]
	if err := perms.UpsertRole(ctx, &models.RolePermission{ID: uuid.New().String(), Role: target, CanViewHosts: true}); err != nil {
		t.Fatal(err)
	}
	caller := seedEditUser(t, store.NewUsersStore(d), mgr).ID

	racing := func(demote string, send func() int) int {
		t.Helper()
		tx, err := d.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7262616101)`); err != nil {
			t.Fatal(err)
		}
		got := make(chan int, 1)
		go func() { got <- send() }()
		select {
		case c := <-got:
			return c
		case <-time.After(50 * time.Millisecond):
		}
		waitForAdvisoryWaiter(t, tx)
		if _, err := tx.Exec(ctx, demote, mgr); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		return <-got
	}

	created := "rn_" + uuid.New().String()[:8]
	code := racing(`UPDATE role_permissions SET can_manage_hosts = false WHERE role = $1`, func() int {
		rec := httptest.NewRecorder()
		ph.UpdateRole(rec, withCaller(t, d, roleRequest(http.MethodPut, created, mgr, `{"can_view_hosts":true,"can_manage_hosts":true}`), caller))
		return rec.Code
	})
	if code != http.StatusForbidden {
		t.Fatalf("role created with a permission the caller lost meanwhile: %d, want 403", code)
	}
	if p, err := perms.GetByRole(ctx, created); err == nil && p != nil {
		t.Fatalf("role %s exists: %+v", created, p)
	}

	code = racing(`UPDATE role_permissions SET can_manage_settings = false WHERE role = $1`, func() int {
		rec := httptest.NewRecorder()
		ph.DeleteRole(rec, withCaller(t, d, roleRequest(http.MethodDelete, target, mgr, ""), caller))
		return rec.Code
	})
	if code != http.StatusForbidden {
		t.Fatalf("role deleted by a caller who lost can_manage_settings meanwhile: %d, want 403", code)
	}
	if p, err := perms.GetByRole(ctx, target); err != nil || p == nil {
		t.Fatalf("role %s was deleted: %v", target, err)
	}
}
