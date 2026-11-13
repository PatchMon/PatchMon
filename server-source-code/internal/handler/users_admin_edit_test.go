package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

type hookProvider struct {
	d    *database.DB
	mu   sync.Mutex
	n    int
	at   int
	hook func()
}

func (p *hookProvider) DB(context.Context) *database.DB {
	p.mu.Lock()
	p.n++
	fire := p.hook != nil && p.n == p.at
	p.mu.Unlock()
	if fire {
		p.hook()
	}
	return p.d
}

type adminEditCall struct {
	code int
	body map[string]any
}

func putAdminEdit(t *testing.T, h *UsersHandler, targetID, callerRole, body string) adminEditCall {
	t.Helper()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/users/"+targetID, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("userId", targetID)
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = context.WithValue(ctx, middleware.UserIDKey, "caller-"+uuid.New().String())
	ctx = context.WithValue(ctx, middleware.UserRoleKey, callerRole)
	rec := httptest.NewRecorder()
	h.Update(rec, req.WithContext(ctx))
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return adminEditCall{code: rec.Code, body: out}
}

func seedEditTarget(t *testing.T, users *store.UsersStore) *models.User {
	t.Helper()
	u := &models.User{Username: "ae" + uuid.New().String()[:12], Email: uuid.New().String()[:12] + "@ex.test", Role: "user", IsActive: true}
	if err := users.Create(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	return u
}

func newAdminEditHandler(d *database.DB, usersProv, permsProv database.DBProvider) (*UsersHandler, *store.UsersStore) {
	users := store.NewUsersStore(usersProv)
	return &UsersHandler{users: users, sessions: store.NewSessionsStore(d), permissions: store.NewPermissionsStore(permsProv)}, store.NewUsersStore(d)
}

func TestAdminUserUpdateRefusesTargetChangedAfterAuthorisation(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	for _, change := range []string{`role = 'admin'`, `is_active = false`} {
		perms := &hookProvider{d: d, at: 1}
		h, users := newAdminEditHandler(d, d, perms)
		target := seedEditTarget(t, users)
		perms.hook = func() {
			if _, err := d.Exec(ctx, `UPDATE users SET `+change+` WHERE id = $1`, target.ID); err != nil {
				t.Error(err)
			}
		}
		got := putAdminEdit(t, h, target.ID, "admin", `{"username":"`+target.Username+`x"}`)
		if got.code != http.StatusConflict || got.body["error"] != "User was changed by someone else; reload and try again" {
			t.Fatalf("%s: %d %v, want 409 user changed", change, got.code, got.body)
		}
		stored, err := users.GetByID(ctx, target.ID)
		if err != nil {
			t.Fatal(err)
		}
		if stored.Username != target.Username {
			t.Fatalf("%s: refused edit wrote username %q", change, stored.Username)
		}
	}
}

func TestAdminUserUpdateMapsUniqueViolationTo409(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	usersProv := &hookProvider{d: d, at: 3}
	h, users := newAdminEditHandler(d, usersProv, d)
	target := seedEditTarget(t, users)
	other := seedEditTarget(t, users)
	wanted := "ae-taken-" + uuid.New().String()[:8]
	usersProv.hook = func() {
		if _, err := d.Exec(ctx, `UPDATE users SET username = $2 WHERE id = $1`, other.ID, wanted); err != nil {
			t.Error(err)
		}
	}
	got := putAdminEdit(t, h, target.ID, "admin", `{"username":"`+wanted+`"}`)
	if got.code != http.StatusConflict || got.body["error"] != "Username or email already exists" {
		t.Fatalf("%d %v, want 409 username taken", got.code, got.body)
	}
	if usersProv.n < 3 {
		t.Fatalf("hook did not fire before the write (calls=%d)", usersProv.n)
	}
}

func TestAdminUserUpdateRespondsWithStoredRow(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	perms := &hookProvider{d: d, at: 1}
	h, users := newAdminEditHandler(d, d, perms)
	target := seedEditTarget(t, users)
	perms.hook = func() {
		if _, err := d.Exec(ctx, `UPDATE users SET first_name = 'Concurrent', theme_preference = 'light' WHERE id = $1`, target.ID); err != nil {
			t.Error(err)
		}
	}
	name := target.Username + "x"
	got := putAdminEdit(t, h, target.ID, "admin", `{"username":"`+name+`"}`)
	if got.code != http.StatusOK {
		t.Fatalf("%d %v", got.code, got.body)
	}
	resp, _ := got.body["user"].(map[string]any)
	if resp["username"] != name || resp["first_name"] != "Concurrent" {
		t.Fatalf("response user = %v, want stored row with concurrent first_name", resp)
	}
	stored, err := users.GetByID(ctx, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Username != name || stored.FirstName == nil || *stored.FirstName != "Concurrent" || stored.ThemePreference == nil || *stored.ThemePreference != "light" {
		t.Fatalf("stored = %+v", stored)
	}
}
