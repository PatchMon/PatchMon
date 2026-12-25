package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

func parallel(n int, run func()) {
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			<-start
			run()
		})
	}
	close(start)
	wg.Wait()
}

func TestParallelSignInCodesStayWithinTheLimit(t *testing.T) {
	const limit, requests = 5, 60
	ctx := context.Background()
	f := newSSOFallbackFixture(t, 1000)
	f.h.WithLocalAuthPolicy(fixedLocalAuthPolicy{})
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr(), PoolSize: requests})
	t.Cleanup(func() { _ = rdb.Close() })
	f.h.tfaLockout = store.NewTfaLockoutStore(&hostctx.RedisResolver{Default: rdb}, nil, limit, 30)
	f.h.cfg.MaxTfaAttempts = limit
	hashed, err := util.HashBackupCodes([]string{"ABC234", "DEF567"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(ctx, `UPDATE users SET tfa_backup_codes = $2 WHERE username = $1`, f.userTFA, util.EncodeBackupCodesJSON(hashed)); err != nil {
		t.Fatal(err)
	}
	ticket := func(name string) string {
		t.Helper()
		u, err := f.h.users.GetByUsernameOrEmail(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		v, err := f.h.pendingLogin.Create(ctx, u)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	wrong := func(ticket string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{"token": "000000", "tfa_ticket": ticket})
		rec := httptest.NewRecorder()
		f.h.VerifyTfa(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/verify-tfa", bytes.NewReader(body)))
		return rec
	}

	tickets := make(chan string, requests)
	for range requests {
		tickets <- ticket(f.userTFA)
	}
	parallel(requests, func() {
		if rec := wrong(<-tickets); rec.Code != http.StatusUnauthorized && rec.Code != http.StatusTooManyRequests {
			t.Errorf("%d %s", rec.Code, rec.Body)
		}
	})
	if n := strings.Count(f.logs.String(), "reason=invalid_tfa_code"); n != limit {
		t.Errorf("%d codes were checked, want %d", n, limit)
	}
	if rec := f.verifyTfa(t, ticket(f.userTFA), false); rec.Code != http.StatusTooManyRequests {
		t.Errorf("a right code while locked: %d %s", rec.Code, rec.Body)
	}

	for left := limit - 1; left > 0; left-- {
		var got struct {
			Error     string `json:"error"`
			Remaining int    `json:"remainingAttempts"`
		}
		rec := wrong(ticket(f.superTFA))
		if _ = json.Unmarshal(rec.Body.Bytes(), &got); rec.Code != http.StatusUnauthorized || got.Error != "Invalid verification code" || got.Remaining != left {
			t.Errorf("%d %s, want %d left", rec.Code, rec.Body, left)
		}
	}
	if rec := f.verifyTfa(t, ticket(f.superTFA), false); rec.Code != http.StatusOK {
		t.Errorf("a right code on the last attempt: %d %s", rec.Code, rec.Body)
	}
	if rec := wrong(ticket(f.superTFA)); !strings.Contains(rec.Body.String(), `"remainingAttempts":4`) {
		t.Errorf("the count is not cleared after a sign-in: %d %s", rec.Code, rec.Body)
	}
}

func TestTfaAttemptsAreReservedBeforeTheCheck(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	x := newTfaResetHarness(t, d, d)
	u := x.mkUser(ctx, "user", true)
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = rdb.Close() })
	lockout := store.NewTfaLockoutStore(&hostctx.RedisResolver{Default: rdb}, nil, 5, 30)
	check := func(ctx context.Context, code string) (tfaCheck, error) {
		return checkTfaCode(ctx, x.users, nil, lockout, x.reload(context.Background(), u.ID), code)
	}

	t.Run("an unanswered check does not use up an attempt", func(t *testing.T) {
		broken := store.NewUsersStore(pgtest.Failing(errors.New("down")))
		for range 6 {
			if got, err := checkTfaCode(ctx, broken, nil, lockout, x.reload(ctx, u.ID), u.backupCodes[0]); err == nil || got.refused {
				t.Fatalf("%+v %v", got, err)
			}
		}
	})
	t.Run("a closed connection does not give the attempt back", func(t *testing.T) {
		for n := range 5 {
			gone, cancel := context.WithCancel(ctx)
			attempt, allowed := lockout.Reserve(gone, u.ID)
			cancel()
			if attempt != n+1 || !allowed {
				t.Fatalf("attempt %d %v", attempt, allowed)
			}
		}
		if got, err := check(ctx, u.backupCodes[0]); err != nil || !got.refused {
			t.Errorf("%+v %v", got, err)
		}
		mr.FastForward(30 * time.Minute)
		if got, err := check(ctx, u.backupCodes[0]); err != nil || !got.ok {
			t.Errorf("after the lockout time: %+v %v", got, err)
		}
	})
	t.Run("without Redis codes are still checked", func(t *testing.T) {
		mr.Close()
		for range 7 {
			if got, err := check(ctx, "000000"); err != nil || got != (tfaCheck{}) {
				t.Fatalf("wrong code: %+v %v", got, err)
			}
		}
		if got, err := check(ctx, u.backupCodes[1]); err != nil || !got.ok {
			t.Errorf("right code: %+v %v", got, err)
		}
	})
}

func TestEveryTwoFactorCodeGoesThroughTheLimit(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") || name == "tfa_verify.go" {
			continue
		}
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "verifyTfaCode(") {
			t.Errorf("%s checks a code without reserving an attempt: use checkTfaCode", name)
		}
	}
}
