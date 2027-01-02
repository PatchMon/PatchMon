package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestSignupSettingsLookupFailureIsUnavailable(t *testing.T) {
	signup := func(err error) *httptest.ResponseRecorder {
		h := &AuthHandler{settings: store.NewSettingsStore(pgtest.Failing(err)), users: store.NewUsersStore(pgtest.Failing(err))}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/signup", strings.NewReader(`{"firstName":"A","lastName":"B","username":"alice","email":"alice@example.invalid","password":"Signup-Passw0rd!"}`))
		rec := httptest.NewRecorder()
		h.Signup(rec, req)
		return rec
	}
	wantUnavailable(t, signup(errDBDown))
	if rec := signup(pgx.ErrNoRows); rec.Code != http.StatusForbidden {
		t.Fatalf("no settings row: status = %d, want 403", rec.Code)
	}
}
