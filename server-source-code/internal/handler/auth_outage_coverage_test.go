package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestLoginWithInputTheDatabaseRejectsIsNotAnOutage(t *testing.T) {
	h := &AuthHandler{cfg: &config.Config{JWTSecret: "outage-test-secret-0123456789abcd"}, users: store.NewUsersStore(pgtest.Failing(&pgconn.PgError{Code: "22021"})), loginLockout: outageLockout(t, 5)}
	if rec := postLogin(h, "ali\xffce", hardeningPassword); rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d (%s), want 401", rec.Code, strings.TrimSpace(rec.Body.String()))
	}
}

func TestVerifyTfaLookupFailureIsUnavailable(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	pending := store.NewPendingLoginStore(&hostctx.RedisResolver{Default: rdb})
	verify := func(err error) *httptest.ResponseRecorder {
		ticket, cerr := pending.Create(context.Background(), &models.User{ID: uuid.NewString()})
		if cerr != nil {
			t.Fatal(cerr)
		}
		h := &AuthHandler{users: store.NewUsersStore(pgtest.Failing(err)), pendingLogin: pending}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/verify-tfa", strings.NewReader(`{"username":"alice","token":"123456","tfa_ticket":"`+ticket+`"}`))
		rec := httptest.NewRecorder()
		h.VerifyTfa(rec, req)
		return rec
	}
	wantUnavailable(t, verify(errDBDown))
	if rec := verify(pgx.ErrNoRows); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unknown user: status = %d, want 401", rec.Code)
	}
}

func TestMeContextLookupFailureIsUnavailable(t *testing.T) {
	serve := func(err error) *httptest.ResponseRecorder {
		h := &AuthHandler{users: store.NewUsersStore(pgtest.Failing(err))}
		req := httptest.NewRequest(http.MethodGet, "/api/v1/me/context", nil)
		req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, uuid.NewString()))
		rec := httptest.NewRecorder()
		h.MeContext(rec, req)
		return rec
	}
	wantUnavailable(t, serve(errDBDown))
	if rec := serve(pgx.ErrNoRows); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown user: status = %d, want 404", rec.Code)
	}
}

func TestResetTfaActorLookupFailureIsUnavailable(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want int
	}{{errDBDown, http.StatusServiceUnavailable}, {pgx.ErrNoRows, http.StatusUnauthorized}} {
		d := pgtest.Failing(tc.err)
		x := newTfaResetHarness(t, d, d)
		actor := &tfaTestUser{User: &models.User{ID: uuid.NewString(), Role: "superadmin"}}
		rec := x.post(context.Background(), actor, uuid.NewString(), map[string]string{"password": tfaResetTestPassword})
		if rec.Code != tc.want {
			t.Fatalf("%v: status = %d (%s), want %d", tc.err, rec.Code, strings.TrimSpace(rec.Body.String()), tc.want)
		}
		if tc.want == http.StatusServiceUnavailable {
			wantUnavailable(t, rec)
		}
	}
}

func TestEnrollmentScriptTokenLookupFailureIsUnavailable(t *testing.T) {
	serve := func(err error) *httptest.ResponseRecorder {
		h := &AutoEnrollmentHandler{tokens: store.NewAutoEnrollmentStore(pgtest.Failing(err))}
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auto-enrollment/script?type=direct-host&token_key=patchmon_ae_x&token_secret=secret", nil)
		rec := httptest.NewRecorder()
		h.ServeScript(rec, req)
		return rec
	}
	wantUnavailable(t, serve(errDBDown))
	if rec := serve(pgx.ErrNoRows); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unknown token: status = %d, want 401", rec.Code)
	}
}
