package handler

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestUserIdentityConflictsAre409(t *testing.T) {
	d := testDatabase(t)
	users := store.NewUsersStore(d)
	uh := &UsersHandler{users: users, sessions: store.NewSessionsStore(d), permissions: store.NewPermissionsStore(d)}
	sfx := uuid.NewString()[:8]
	caller := &models.User{Username: "conflict-caller" + sfx, Email: "conflict-caller" + sfx + "@ex.test", Role: "superadmin", IsActive: true}
	if err := users.Create(context.Background(), caller); err != nil {
		t.Fatal(err)
	}
	call := func(h http.HandlerFunc, method, userID, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/auth/admin/users", strings.NewReader(body))
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("userId", userID)
		c := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
		c = context.WithValue(c, middleware.UserRoleKey, "superadmin")
		c = context.WithValue(c, middleware.UserIDKey, caller.ID)
		c = context.WithValue(c, middleware.SessionIDKey, liveSession(t, c, d, caller.ID))
		rec := httptest.NewRecorder()
		h(rec, req.WithContext(c))
		return rec
	}
	const pw = "Conflict-Passw0rd!"

	race := func(t *testing.T, bodies []string) map[int]int {
		t.Helper()
		codes := map[int]int{}
		var mu sync.Mutex
		var wg sync.WaitGroup
		start := make(chan struct{})
		for _, body := range bodies {
			wg.Add(1)
			go func(body string) {
				defer wg.Done()
				<-start
				rec := call(uh.Create, http.MethodPost, "", body)
				mu.Lock()
				codes[rec.Code]++
				mu.Unlock()
				if rec.Code == http.StatusConflict && !strings.Contains(rec.Body.String(), "Username or email already exists") {
					t.Errorf("409 body = %s", rec.Body.String())
				}
			}(body)
		}
		close(start)
		wg.Wait()
		return codes
	}

	t.Run("case variants", func(t *testing.T) {
		var bodies []string
		for i, name := range []string{"Race", "rAce", "raCe", "racE", "RACE", "race", "RAce", "raCE"} {
			bodies = append(bodies, fmt.Sprintf(`{"username":"%s%s","email":"race%d%s@ex.test","password":"%s","role":"user"}`, name, sfx, i, sfx, pw))
		}
		codes := race(t, bodies)
		if codes[http.StatusCreated]+codes[http.StatusOK] != 1 || codes[http.StatusConflict] != len(bodies)-1 {
			t.Fatalf("status counts = %v, want one success and %d x 409", codes, len(bodies)-1)
		}
	})

	t.Run("username against email", func(t *testing.T) {
		x := "cross" + sfx + "@ex.test"
		var bodies []string
		for i := range 8 {
			if i%2 == 0 {
				bodies = append(bodies, fmt.Sprintf(`{"username":"%s","email":"own%d%s@ex.test","password":"%s","role":"user"}`, strings.ToUpper(x), i, sfx, pw))
			} else {
				bodies = append(bodies, fmt.Sprintf(`{"username":"crossuser%d%s","email":"%s","password":"%s","role":"user"}`, i, sfx, x, pw))
			}
		}
		codes := race(t, bodies)
		if codes[http.StatusCreated]+codes[http.StatusOK] != 1 || codes[http.StatusConflict] != 3 || codes[http.StatusBadRequest] != 4 {
			t.Fatalf("status counts = %v, want one success, 3 x 409 and 4 x 400 for the @ usernames", codes)
		}
	})

	t.Run("update", func(t *testing.T) {
		mk := func(name string) string {
			t.Helper()
			rec := call(uh.Create, http.MethodPost, "", fmt.Sprintf(`{"username":"%s%s","email":"%s%s@ex.test","password":"%s","role":"user"}`, name, sfx, name, sfx, pw))
			if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
				t.Fatalf("create %s: %d %s", name, rec.Code, rec.Body.String())
			}
			u, err := users.GetByUsername(context.Background(), name+sfx)
			if err != nil {
				t.Fatal(err)
			}
			return u.ID
		}
		mk("upda")
		b := mk("updb")
		if rec := call(uh.Update, http.MethodPut, b, fmt.Sprintf(`{"username":"UPDA%s@EX.TEST"}`, sfx)); rec.Code != http.StatusBadRequest {
			t.Errorf("update to another account's email as username: %d %s", rec.Code, rec.Body.String())
		}
		for _, body := range []string{
			fmt.Sprintf(`{"username":"UPDA%s"}`, sfx),
			fmt.Sprintf(`{"email":"UPDA%s@EX.TEST"}`, sfx),
		} {
			if rec := call(uh.Update, http.MethodPut, b, body); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Username or email already exists") {
				t.Errorf("update %s: %d %s", body, rec.Code, rec.Body.String())
			}
		}
		if rec := call(uh.Update, http.MethodPut, b, fmt.Sprintf(`{"username":"UPDB%s","email":"UPDB%s@ex.test"}`, sfx, sfx)); rec.Code != http.StatusOK {
			t.Errorf("case-only self rename: %d %s", rec.Code, rec.Body.String())
		}
		if rec := call(uh.Update, http.MethodPut, b, fmt.Sprintf(`{"username":"updb%s@ex.test"}`, sfx)); rec.Code != http.StatusBadRequest {
			t.Errorf("username changed to own email: %d %s", rec.Code, rec.Body.String())
		}
	})
}
