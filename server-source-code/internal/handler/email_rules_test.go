package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestValidEmail(t *testing.T) {
	t.Parallel()
	for _, s := range []string{" name@example.com ", "a@b", "name@example.com", "first.last+tag@sub.example.co.uk", "UPPER@Example.COM", "x@localhost"} {
		if !validEmail(s) {
			t.Errorf("%q refused", s)
		}
	}
	for _, s := range []string{"", "plain", "@example.com", "name@", "a@b@c", "@", "a b@example.com", "name@exa mple.com", "a\u00a0b@example.com", "a@b\vc"} {
		if validEmail(s) {
			t.Errorf("%q accepted", s)
		}
	}
}

func wantEmailRefusal(t *testing.T, what string, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), emailInvalidMessage) {
		t.Errorf("%s: %d %s, want 400 %q", what, rec.Code, rec.Body.String(), emailInvalidMessage)
	}
}

func TestEmailWritesRequireAValidAddress(t *testing.T) {
	f := newSetupFixture(t)
	ctx := context.Background()
	setup := func(email string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"firstName": "F", "lastName": "A", "username": "boss", "email": email, "password": hardeningPassword})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup-admin", bytes.NewReader(body))
		req.RemoteAddr = "198.51.100.9:40000"
		rec := httptest.NewRecorder()
		f.auth.SetupAdmin(rec, req)
		return rec
	}
	wantEmailRefusal(t, "setup", setup("boss.example.com"))
	if n := f.count(t); n != 0 {
		t.Fatalf("setup with a bad email created %d users", n)
	}
	if rec := setup("boss@example.com"); rec.Code != http.StatusCreated {
		t.Fatalf("setup: %d %s", rec.Code, rec.Body.String())
	}

	if _, err := f.db.Exec(ctx, `UPDATE settings SET signup_enabled = true`); err != nil {
		t.Fatal(err)
	}
	f.auth.settings = store.NewSettingsStore(f.db)
	signup := func(username, email string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"firstName": "A", "lastName": "B", "username": username, "email": email, "password": hardeningPassword})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/signup", bytes.NewReader(body))
		req.RemoteAddr = "198.51.100.10:40000"
		rec := httptest.NewRecorder()
		f.auth.Signup(rec, req)
		return rec
	}
	wantEmailRefusal(t, "signup", signup("alice", "alice"))
	wantAtRefusal(t, "signup with @ in both", signup("al@ice", "alice"))
	if rec := signup("alice", "alice@example.com"); rec.Code != http.StatusCreated {
		t.Fatalf("signup: %d %s", rec.Code, rec.Body.String())
	}

	admin, err := f.users.GetByUsernameOrEmail(ctx, "boss")
	if err != nil {
		t.Fatal(err)
	}
	legacy := &models.User{Username: "legacy", Email: "legacy-no-at", Role: "user", IsActive: true}
	padded := &models.User{Username: "padded", Email: " padded-no-at ", Role: "user", IsActive: true}
	plain := &models.User{Username: "plain", Email: "plain@example.com", Role: "user", IsActive: true}
	for _, u := range []*models.User{legacy, padded, plain} {
		if err := f.users.Create(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	uh := &UsersHandler{users: f.users, sessions: store.NewSessionsStore(f.db), permissions: store.NewPermissionsStore(f.db)}
	call := func(h http.HandlerFunc, method, userID, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/auth/admin/users", strings.NewReader(body))
		rc := chi.NewRouteContext()
		rc.URLParams.Add("userId", userID)
		c := context.WithValue(context.WithValue(context.WithValue(req.Context(), chi.RouteCtxKey, rc), middleware.UserRoleKey, "superadmin"), middleware.UserIDKey, admin.ID)
		c = context.WithValue(c, middleware.SessionIDKey, liveSession(t, c, f.db, admin.ID))
		rec := httptest.NewRecorder()
		h(rec, req.WithContext(c))
		return rec
	}
	wantEmailRefusal(t, "admin create", call(uh.Create, http.MethodPost, "", `{"username":"newbie","email":"newbie@","password":"`+hardeningPassword+`","role":"user"}`))
	if rec := call(uh.Create, http.MethodPost, "", `{"username":"newbie","email":"newbie@example.com","password":"`+hardeningPassword+`","role":"user"}`); rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
		t.Errorf("admin create: %d %s", rec.Code, rec.Body.String())
	}
	wantEmailRefusal(t, "admin edit", call(uh.Update, http.MethodPut, plain.ID, `{"email":"plain-example.com"}`))
	wantEmailRefusal(t, "admin edit to empty", call(uh.Update, http.MethodPut, plain.ID, `{"email":""}`))
	if rec := call(uh.Update, http.MethodPut, legacy.ID, `{"email":"legacy-no-at","first_name":"Kept"}`); rec.Code != http.StatusOK {
		t.Errorf("admin edit resending a stored address without @: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(uh.Update, http.MethodPut, padded.ID, `{"email":"padded-no-at","first_name":"Kept"}`); rec.Code != http.StatusOK {
		t.Errorf("admin edit resending a padded stored address without @: %d %s", rec.Code, rec.Body.String())
	}
	wantEmailRefusal(t, "admin edit of a legacy address to another bad one", call(uh.Update, http.MethodPut, legacy.ID, `{"email":"still-no-at"}`))

	wantEmailRefusal(t, "profile edit", putProfile(f.auth, plain.ID, map[string]any{"email": "a@b@c"}))
	if rec := putProfile(f.auth, legacy.ID, map[string]any{"email": "LEGACY-NO-AT", "first_name": "Kept"}); rec.Code != http.StatusOK {
		t.Errorf("profile resending a stored address without @: %d %s", rec.Code, rec.Body.String())
	}
	if rec := putProfile(f.auth, legacy.ID, map[string]any{"email": "legacy@example.com"}); rec.Code != http.StatusOK {
		t.Errorf("profile fixing a legacy address: %d %s", rec.Code, rec.Body.String())
	}
	if got, _ := f.users.GetByID(ctx, plain.ID); got.Email != "plain@example.com" {
		t.Errorf("refused edits changed the stored address: %q", got.Email)
	}
}
