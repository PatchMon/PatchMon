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
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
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
	t.Run("a cancelled request uses up its attempt", func(t *testing.T) {
		for name, code := range map[string]string{"wrong code": "000000", "right code": u.backupCodes[0]} {
			mr.FlushAll()
			for range 20 {
				gone, cancel := context.WithCancel(ctx)
				cancel()
				if got, _ := check(gone, code); got.ok {
					t.Fatalf("%s: accepted", name)
				}
			}
			if got, err := check(ctx, u.backupCodes[0]); err != nil || !got.refused {
				t.Errorf("%s: %+v %v", name, got, err)
			}
			mr.FastForward(30 * time.Minute)
			if got, err := check(ctx, "000000"); err != nil || got.refused || got.attempts != 1 {
				t.Errorf("%s, after the lockout time: %+v %v", name, got, err)
			}
		}
	})
	t.Run("a request cancelled during the check is not given back", func(t *testing.T) {
		mr.FlushAll()
		for n := range 5 {
			gone, cancel := context.WithCancel(ctx)
			broken := store.NewUsersStore(cancelling{pgtest.Failing(errors.New("down")), cancel})
			if got, err := checkTfaCode(gone, broken, nil, lockout, x.reload(ctx, u.ID), u.backupCodes[2]); err == nil || got.refused {
				t.Fatalf("attempt %d: %+v %v", n+1, got, err)
			}
		}
		if got, err := check(ctx, "000000"); err != nil || !got.refused {
			t.Errorf("a sixth code is checked: %+v %v", got, err)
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

// cancelling ends the request when the check reaches the database.
type cancelling struct {
	database.DBProvider
	cancel context.CancelFunc
}

func (c cancelling) DB(ctx context.Context) *database.DB {
	c.cancel()
	return c.DBProvider.DB(ctx)
}

func TestASecondSubmitOfTheRightCodeDoesNotLockOut(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	x := newTfaResetHarness(t, d, d)
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	resolver := &hostctx.RedisResolver{Default: rdb}
	lockout, replay := store.NewTfaLockoutStore(resolver, nil, 5, 30), store.NewTfaReplayStore(resolver)
	u := x.mkUser(ctx, "user", true)
	fourAndFive := func() {
		t.Helper()
		mr.FlushAll()
		for n := 1; n <= 5; n++ {
			if got, ok := lockout.Reserve(ctx, u.ID); got != n || !ok {
				t.Fatalf("attempt %d %v, want %d", got, ok, n)
			}
		}
	}
	free := func(what string) {
		t.Helper()
		if locked, _ := lockout.IsTFALocked(ctx, u.ID); locked {
			t.Errorf("%s: locked out", what)
		}
		if n, ok := lockout.Reserve(ctx, u.ID); n != 1 || !ok {
			t.Errorf("%s: the next attempt is %d %v", what, n, ok)
		}
	}

	fourAndFive()
	lockout.ClearLockout(ctx, u.ID)
	if lockout.Fail(ctx, u.ID, 5) {
		t.Error("the refused copy locks after the sign-in")
	}
	free("sign-in first")

	fourAndFive()
	if !lockout.Fail(ctx, u.ID, 5) {
		t.Error("the last attempt does not lock")
	}
	lockout.ClearLockout(ctx, u.ID)
	free("refused copy first")

	for range 30 {
		mr.FlushAll()
		for range 3 {
			if got, err := checkTfaCode(ctx, x.users, replay, lockout, u.User, "000000"); err != nil || got.ok {
				t.Fatalf("%+v %v", got, err)
			}
		}
		fresh, code := x.reload(ctx, u.ID), currentCode(t, u.secret)
		var in atomic.Int32
		parallel(2, func() {
			if got, err := checkTfaCode(ctx, x.users, replay, lockout, fresh, code); err != nil {
				t.Error(err)
			} else if got.ok {
				in.Add(1)
			}
		})
		if in.Load() != 1 {
			t.Fatalf("%d sign-ins, want 1", in.Load())
		}
		if locked, _ := lockout.IsTFALocked(ctx, u.ID); locked {
			t.Fatal("a right code sent twice locks the user out")
		}
	}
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
