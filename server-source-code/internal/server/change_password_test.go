package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// during holds the user row, waits until request needs it, and only then makes the changes, so request has already done its checks.
func (r *signInRig) during(id, changes string, args []any, request func() *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	r.t.Helper()
	return r.holding(`SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE`, id, changes, args, request)
}

func (r *signInRig) holding(lock, id, changes string, args []any, request func() *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	tx, err := r.d.Begin(ctx)
	if err != nil {
		r.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, lock, id); err != nil {
		r.t.Fatal(err)
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- request() }()
	r.waitForLock(ctx, done)
	for _, sql := range strings.Split(changes, ";") {
		if _, err := tx.Exec(ctx, sql, append([]any{id}, args...)...); err != nil {
			r.t.Fatalf("%s: %v", sql, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		r.t.Fatal(err)
	}
	return r.finished(ctx, done)
}

func (r *signInRig) waitForLock(ctx context.Context, done <-chan *httptest.ResponseRecorder) {
	r.t.Helper()
	for r.value(`SELECT COUNT(*)::text FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`) == "0" {
		select {
		case rec := <-done:
			r.t.Fatalf("the request did not wait: %d %s", rec.Code, rec.Body)
		case <-ctx.Done():
			r.t.Fatal("the request never needed the lock")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (r *signInRig) finished(ctx context.Context, done <-chan *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	r.t.Helper()
	select {
	case rec := <-done:
		return rec
	case <-ctx.Done():
		r.t.Fatal("the request never finished")
		return nil
	}
}

// inOrder holds the user row until first and then second are waiting for it, and they get it in that order.
func (r *signInRig) inOrder(id string, first, second func() *httptest.ResponseRecorder) (one, two *httptest.ResponseRecorder) {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	tx, err := r.d.Begin(ctx)
	if err != nil {
		r.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE`, id); err != nil {
		r.t.Fatal(err)
	}
	queue := func(waiting string, request func() *httptest.ResponseRecorder) <-chan *httptest.ResponseRecorder {
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() { done <- request() }()
		for r.value(`SELECT COUNT(*)::text FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`) != waiting {
			select {
			case rec := <-done:
				r.t.Fatalf("did not wait for the user row: %d %s", rec.Code, rec.Body)
			case <-ctx.Done():
				r.t.Fatal("never reached the user row")
			case <-time.After(10 * time.Millisecond):
			}
		}
		return done
	}
	d1 := queue("1", first)
	d2 := queue("2", second)
	if err := tx.Commit(ctx); err != nil {
		r.t.Fatal(err)
	}
	return r.finished(ctx, d1), r.finished(ctx, d2)
}

func TestAPasswordChangeDoesNotUndoAReset(t *testing.T) {
	t.Setenv("PASSWORD_RATE_LIMIT_MAX", "1000")
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off"})
	reset := bcryptHash(t, "Set-By-An-Admin-9!", 12)
	const own = "Chosen-By-The-User-9!"
	change := func(b *browser, current string) func() *httptest.ResponseRecorder {
		return func() *httptest.ResponseRecorder {
			return b.do(http.MethodPut, "/api/v1/auth/change-password", map[string]any{"currentPassword": current, "newPassword": own})
		}
	}
	for name, tc := range map[string]struct {
		sql    string
		args   []any
		status int
	}{
		"reset by an admin":     {`UPDATE users SET password_hash = $2 WHERE id = $1;UPDATE user_sessions SET is_revoked = ($2::text IS NOT NULL) WHERE user_id = $1`, []any{reset}, http.StatusUnauthorized},
		"changed another way":   {`UPDATE users SET password_hash = $2 WHERE id = $1`, []any{reset}, http.StatusConflict},
		"session ended":         {`UPDATE users SET updated_at = NOW() WHERE id = $1;UPDATE user_sessions SET is_revoked = true WHERE user_id = $1`, nil, http.StatusUnauthorized},
		"deactivated":           {`UPDATE users SET is_active = false WHERE id = $1`, nil, http.StatusUnauthorized},
		"something else edited": {`UPDATE users SET first_name = 'New' WHERE id = $1`, nil, http.StatusOK},
	} {
		t.Run(name, func(t *testing.T) {
			n := r.value(`SELECT COUNT(*)::text FROM users`)
			a := account{name: "changer" + n}
			id, b := r.account(a), r.browser("d"+n)
			if rec := b.login(a.name, pathsPassword); !isSignedIn(rec) {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}
			before := r.value(`SELECT password_hash FROM users WHERE id = $1`, id)
			rec := r.during(id, tc.sql, tc.args, change(b, pathsPassword))
			after, want := r.value(`SELECT password_hash FROM users WHERE id = $1`, id), before
			if len(tc.args) > 0 {
				want = reset
			}
			if rec.Code != tc.status || (after == want) != (tc.status != http.StatusOK) {
				t.Errorf("%d %s, password kept %v", rec.Code, rec.Body, after == want)
			}
			if tc.status == http.StatusConflict {
				if rec := change(b, "Set-By-An-Admin-9!")(); rec.Code != http.StatusOK {
					t.Errorf("trying again with the current password: %d %s", rec.Code, rec.Body)
				}
			}
			if tc.status != http.StatusConflict && tc.status != http.StatusOK {
				return
			}
			if rec := r.browser("e"+n).login(a.name, own); !isSignedIn(rec) {
				t.Errorf("signing in with the chosen password: %d %s", rec.Code, rec.Body)
			}
		})
	}
}
