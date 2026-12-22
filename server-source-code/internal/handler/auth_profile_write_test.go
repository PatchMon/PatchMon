package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
)

func openProfileRaceDB(t *testing.T) *database.DB {
	t.Helper()
	d, err := database.NewFromURL(context.Background(), pgtest.URL(t), 40, 1, &config.Config{DBConnectTimeout: 5})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

func mkProfileUser(t *testing.T, users *store.UsersStore, role string) *models.User {
	t.Helper()
	u := &models.User{
		ID:       uuid.New().String(),
		Username: "p" + uuid.New().String()[:12],
		Email:    "p" + uuid.New().String()[:8] + "@example.com",
		Role:     role,
		IsActive: true,
	}
	if err := users.Create(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	return u
}

func putProfile(h *AuthHandler, userID string, body map[string]any) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPut, "/api/v1/auth/profile", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))
	rec := httptest.NewRecorder()
	h.UpdateProfile(rec, req)
	return rec
}

func waitForLockWaiter(t *testing.T, d *database.DB) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var n int
		if err := d.RawQueryRow(context.Background(),
			`SELECT COUNT(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock' AND query LIKE '%name: UpdateUserProfile%'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("profile update never blocked on the row lock")
}

func TestUpdateProfileKeepsDeactivationCommittedMidRequest(t *testing.T) {
	ctx := context.Background()
	d := openProfileRaceDB(t)
	users := store.NewUsersStore(d)
	h := &AuthHandler{users: users}
	target := mkProfileUser(t, users, "admin")

	tx, err := d.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `UPDATE users SET is_active = false, role = 'user' WHERE id = $1`, target.ID); err != nil {
		t.Fatal(err)
	}

	newName := "renamed" + uuid.New().String()[:8]
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- putProfile(h, target.ID, map[string]any{"username": newName, "first_name": "New"}) }()
	waitForLockWaiter(t, d)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	rec := <-done
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d: %s", rec.Code, rec.Body.String())
	}
	got, err := users.GetByID(ctx, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.IsActive || got.Role != "user" {
		t.Fatalf("admin change undone: is_active=%v role=%q", got.IsActive, got.Role)
	}
	if got.Username != newName || got.FirstName == nil || *got.FirstName != "New" {
		t.Fatalf("profile not written: username=%q first_name=%v", got.Username, got.FirstName)
	}
	var resp struct {
		Message string         `json:"message"`
		User    map[string]any `json:"user"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.Message != "Profile updated successfully" || resp.User["username"] != newName {
		t.Fatalf("response shape changed: %s", rec.Body.String())
	}
}

func TestUpdateProfileParallelRacesAdminDeactivate(t *testing.T) {
	ctx := context.Background()
	d := openProfileRaceDB(t)
	users := store.NewUsersStore(d)
	h := &AuthHandler{users: users}

	const rounds, workers, perWorker = 25, 16, 4
	var requests, ok, clobbered atomic.Int64
	for round := 0; round < rounds; round++ {
		target := mkProfileUser(t, users, "admin")
		start := make(chan struct{})
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func(w int) {
				defer wg.Done()
				<-start
				for i := 0; i < perWorker; i++ {
					rec := putProfile(h, target.ID, map[string]any{"first_name": uuid.New().String()[:8], "last_name": "W"})
					requests.Add(1)
					if rec.Code == http.StatusOK {
						ok.Add(1)
					}
				}
			}(w)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			time.Sleep(time.Duration(round%5) * time.Millisecond)
			if _, err := d.Exec(ctx, `UPDATE users SET is_active = false, role = 'user', updated_at = NOW() WHERE id = $1`, target.ID); err != nil {
				t.Error(err)
			}
		}()
		close(start)
		wg.Wait()
		got, err := users.GetByID(ctx, target.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.IsActive || got.Role != "user" {
			clobbered.Add(1)
		}
	}
	t.Logf("rounds=%d profile_requests=%d ok=%d clobbered_rounds=%d", rounds, requests.Load(), ok.Load(), clobbered.Load())
	if clobbered.Load() != 0 {
		t.Fatalf("%d of %d rounds lost the admin deactivation", clobbered.Load(), rounds)
	}
}

func TestUpdateProfileWritesOnlySentKeys(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	users := store.NewUsersStore(d)
	h := &AuthHandler{users: users}
	u := mkProfileUser(t, users, "user")
	if _, err := d.Exec(ctx, `UPDATE users SET first_name = 'F', last_name = 'L' WHERE id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		body        map[string]any
		first, last *string
	}{
		{map[string]any{"username": u.Username + "x"}, strPtr("F"), strPtr("L")},
		{map[string]any{"first_name": ""}, nil, strPtr("L")},
		{map[string]any{"firstName": "Camel", "lastName": nil}, strPtr("Camel"), nil},
		{map[string]any{"last_name": "  Spaced  "}, strPtr("Camel"), strPtr("Spaced")},
	}
	for i, c := range cases {
		if rec := putProfile(h, u.ID, c.body); rec.Code != http.StatusOK {
			t.Fatalf("case %d: %d %s", i, rec.Code, rec.Body.String())
		}
		got, err := users.GetByID(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !sameStr(got.FirstName, c.first) || !sameStr(got.LastName, c.last) || got.Email != u.Email || got.Username != u.Username+"x" {
			t.Fatalf("case %d: username=%q email=%q first=%v last=%v", i, got.Username, got.Email, got.FirstName, got.LastName)
		}
	}
}

func TestUpdateProfileRacingAdminEditOverlappingColumns(t *testing.T) {
	ctx := context.Background()
	d := openProfileRaceDB(t)
	users := store.NewUsersStore(d)
	h := &AuthHandler{users: users}
	admin := mkProfileUser(t, users, "admin")
	as := store.CallerExpect{ID: admin.ID, SessionID: liveSession(t, ctx, d, admin.ID), Role: admin.Role}
	adminEdit := func(id string, ch store.AdminUserChanges) error {
		for {
			cur, err := users.GetByID(ctx, id)
			if err != nil {
				return err
			}
			_, _, err = users.ApplyAdminEdit(ctx, id, store.AdminEditExpect{Role: cur.Role, IsActive: cur.IsActive}, as, ch)
			if !errors.Is(err, store.ErrUserChanged) {
				return err
			}
		}
	}
	for round := 0; round < 50; round++ {
		for _, adminSetsEmail := range []bool{true, false} {
			u := mkProfileUser(t, users, "user")
			adminEmail, selfEmail := "admin-"+u.Email, "self-"+u.Email
			adminFirst, selfFirst := "AdminFirst", "SelfFirst"
			var wg sync.WaitGroup
			var adminErr error
			var rec *httptest.ResponseRecorder
			wg.Add(2)
			go func() {
				defer wg.Done()
				if adminSetsEmail {
					adminErr = adminEdit(u.ID, store.AdminUserChanges{Email: &adminEmail})
				} else {
					adminErr = adminEdit(u.ID, store.AdminUserChanges{FirstName: &adminFirst})
				}
			}()
			go func() {
				defer wg.Done()
				if adminSetsEmail {
					rec = putProfile(h, u.ID, map[string]any{"first_name": selfFirst})
				} else {
					rec = putProfile(h, u.ID, map[string]any{"email": selfEmail})
				}
			}()
			wg.Wait()
			if adminErr != nil || rec.Code != http.StatusOK {
				t.Fatalf("admin err=%v profile=%d %s", adminErr, rec.Code, rec.Body.String())
			}
			got, err := users.GetByID(ctx, u.ID)
			if err != nil {
				t.Fatal(err)
			}
			wantEmail, wantFirst := adminEmail, selfFirst
			if !adminSetsEmail {
				wantEmail, wantFirst = selfEmail, adminFirst
			}
			if got.Email != wantEmail || got.FirstName == nil || *got.FirstName != wantFirst {
				t.Fatalf("round %d adminSetsEmail=%v: email=%q first_name=%v, want %q %q", round, adminSetsEmail, got.Email, got.FirstName, wantEmail, wantFirst)
			}
		}
	}
}

func sameStr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
