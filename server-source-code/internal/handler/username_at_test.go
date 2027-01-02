package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/auth/oidc"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func wantAtRefusal(t *testing.T, what string, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Username cannot contain @") {
		t.Errorf("%s: %d %s, want 400 refusing @", what, rec.Code, rec.Body.String())
	}
}

func TestSetupAndSignupRefuseAtInUsername(t *testing.T) {
	f := newSetupFixture(t)
	wantAtRefusal(t, "setup", postSetupAdmin(f.auth, "boss@corp.test"))
	if n := f.count(t); n != 0 {
		t.Fatalf("setup with @ created %d users", n)
	}
	if rec := postSetupAdmin(f.auth, "boss"); rec.Code != http.StatusCreated {
		t.Fatalf("setup: %d %s", rec.Code, rec.Body.String())
	}

	if _, err := f.db.Exec(context.Background(), `UPDATE settings SET signup_enabled = true`); err != nil {
		t.Fatal(err)
	}
	f.auth.settings = store.NewSettingsStore(f.db)
	signup := func(username string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"firstName": "A", "lastName": "B", "username": username, "email": "own-" + strings.ReplaceAll(username, "@", "-") + "@example.com", "password": hardeningPassword})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/signup", strings.NewReader(string(body)))
		req.RemoteAddr = "198.51.100.10:40000"
		rec := httptest.NewRecorder()
		f.auth.Signup(rec, req)
		return rec
	}
	wantAtRefusal(t, "signup", signup("alice@corp.test"))
	if rec := signup("alice"); rec.Code != http.StatusCreated {
		t.Fatalf("signup: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAdminAndProfileRefuseANewUsernameWithAt(t *testing.T) {
	f := newSetupFixture(t)
	ctx := context.Background()
	admin := &models.User{Username: "boss", Email: "boss@example.com", Role: "superadmin", IsActive: true}
	legacy := &models.User{Username: "old@corp.test", Email: "old@example.com", Role: "user", IsActive: true}
	plain := &models.User{Username: "plain", Email: "plain@example.com", Role: "user", IsActive: true}
	spaced := &models.User{Username: "spaced@corp.test ", Email: "spaced@example.com", Role: "user", IsActive: true}
	for _, u := range []*models.User{admin, legacy, plain, spaced} {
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

	wantAtRefusal(t, "admin create", call(uh.Create, http.MethodPost, "", `{"username":"new@corp.test","email":"new@example.com","password":"`+hardeningPassword+`","role":"user"}`))
	wantAtRefusal(t, "admin rename to @", call(uh.Update, http.MethodPut, plain.ID, `{"username":"plain@corp.test"}`))
	wantAtRefusal(t, "admin case change of an @ username", call(uh.Update, http.MethodPut, legacy.ID, `{"username":"OLD@corp.test"}`))
	if rec := call(uh.Update, http.MethodPut, legacy.ID, `{"username":"old@corp.test","first_name":"Kept"}`); rec.Code != http.StatusOK {
		t.Errorf("admin edit resending an existing @ username: %d %s", rec.Code, rec.Body.String())
	}

	if rec := call(uh.Update, http.MethodPut, spaced.ID, `{"username":"spaced@corp.test","email":"spaced2@example.com"}`); rec.Code != http.StatusOK {
		t.Errorf("admin edit resending a stored @ username that had stray spaces: %d %s", rec.Code, rec.Body.String())
	}

	wantAtRefusal(t, "profile rename to @", putProfile(f.auth, plain.ID, map[string]any{"username": "plain@corp.test"}))
	if rec := putProfile(f.auth, legacy.ID, map[string]any{"username": "old@corp.test", "first_name": "Kept"}); rec.Code != http.StatusOK {
		t.Errorf("profile resending an existing @ username: %d %s", rec.Code, rec.Body.String())
	}
	if rec := putProfile(f.auth, legacy.ID, map[string]any{"username": "old-renamed"}); rec.Code != http.StatusOK {
		t.Errorf("profile renaming an @ username to a plain one: %d %s", rec.Code, rec.Body.String())
	}
}

func TestDerivedSsoUsernamesNeverContainAt(t *testing.T) {
	for _, info := range []oidc.UserInfo{
		{PreferredUsername: "alice@contoso.com", Email: "alice@contoso.com"},
		{PreferredUsername: "a@b@c.test", Email: "x@example.com"},
		{PreferredUsername: "@@", Email: "bob@example.com"},
		{Email: "carol@example.com"},
	} {
		if got := oidcBaseUsername(&info); strings.Contains(got, "@") {
			t.Errorf("oidc %+v: %q", info, got)
		}
	}
	for _, name := range []string{"dan@discord", "@@@", "e@f"} {
		if got := usernameSanitize.ReplaceAllString(name, ""); strings.Contains(got, "@") {
			t.Errorf("discord %q: %q", name, got)
		}
	}
}
