package handler

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestLogoutThatCannotRevokeClearsCookiesAndLogsIt(t *testing.T) {
	const secret = "outage-test-secret-0123456789abcd"
	logout := func(err error) (*httptest.ResponseRecorder, string) {
		var buf bytes.Buffer
		h := &AuthHandler{cfg: &config.Config{JWTSecret: secret}, sessions: store.NewSessionsStore(pgtest.Failing(err)), log: slog.New(slog.NewTextHandler(&buf, nil))}
		rec := httptest.NewRecorder()
		h.Logout(rec, refreshRequest(t, secret, "user-1"))
		return rec, buf.String()
	}
	rec, logged := logout(errDBDown)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	cleared := false
	for _, c := range rec.Result().Cookies() {
		if c.Name == "refresh_token" && c.Value == "" {
			cleared = true
		}
	}
	if !cleared {
		t.Error("the refresh cookie was not cleared")
	}
	if !strings.Contains(logged, "level=ERROR") || !strings.Contains(logged, "user_id=user-1") {
		t.Errorf("the failed revocation was not logged at error level: %q", logged)
	}
	if _, logged := logout(fmt.Errorf("get session: %w", context.Canceled)); strings.Contains(logged, "level=ERROR") {
		t.Errorf("a cancelled request was logged as a failure: %q", logged)
	}
	if _, logged := logout(pgx.ErrNoRows); strings.Contains(logged, "level=ERROR") {
		t.Errorf("a session that no longer exists was logged as a failure: %q", logged)
	}
}
