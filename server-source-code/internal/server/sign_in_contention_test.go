package server

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"
)

func TestSignInsAndResetsOfTheSameUsersDoNotDeadlock(t *testing.T) {
	const run, limit = 20 * time.Second, 45 * time.Second
	t.Setenv("PASSWORD_RATE_LIMIT_MAX", "1000000")
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off"})
	r.account(account{name: "keeper", role: "superadmin"})
	target := r.account(account{name: "target", discord: "41"})
	one, two := r.account(account{name: "one", role: "superadmin", discord: "42"}), r.account(account{name: "two", role: "superadmin", discord: "43"})
	r.discord.as("41", "target@example.test")
	deadlocks := func() int {
		n, err := strconv.Atoi(r.value(`SELECT deadlocks::text FROM pg_stat_database WHERE datname = current_database()`))
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := deadlocks()

	admin := func(name, path string, id string, body map[string]any) func(b *browser) *httptest.ResponseRecorder {
		return func(b *browser) *httptest.ResponseRecorder {
			rec := b.do(http.MethodPost, "/api/v1/auth/admin/users/"+id+path, body)
			if rec.Code == http.StatusUnauthorized {
				b.login(name, pathsPassword)
			}
			return rec
		}
	}
	same := map[string]any{"newPassword": pathsPassword}
	work := map[string]func(b *browser) *httptest.ResponseRecorder{
		"Discord sign-in":       func(b *browser) *httptest.ResponseRecorder { return b.discord("41", "target@example.test") },
		"Discord, other device": func(b *browser) *httptest.ResponseRecorder { return b.discord("41", "target@example.test") },
		"password sign-in":      func(b *browser) *httptest.ResponseRecorder { return b.login("target", pathsPassword) },
		"reset by one":          admin("one", "/reset-password", target, same),
		"reset by two":          admin("two", "/reset-password", target, same),
		"one resets two":        admin("one", "/reset-password", two, same),
		"two resets one":        admin("two", "/reset-password", one, same),
		"own password change": func(b *browser) *httptest.ResponseRecorder {
			rec := b.do(http.MethodPut, "/api/v1/auth/change-password", map[string]any{"currentPassword": pathsPassword, "newPassword": pathsNew})
			if rec.Code != http.StatusOK {
				b.login("target", pathsPassword)
			}
			return rec
		},
		"signs out everywhere": func(b *browser) *httptest.ResponseRecorder {
			b.discord("41", "target@example.test")
			return b.do(http.MethodDelete, "/api/v1/auth/sessions", nil)
		},
		"edited by keeper": func(b *browser) *httptest.ResponseRecorder {
			rec := b.do(http.MethodPut, "/api/v1/auth/admin/users/"+target, map[string]any{"role": map[bool]string{true: "readonly", false: "user"}[time.Now().UnixNano()%2 == 0]})
			if rec.Code == http.StatusUnauthorized {
				b.login("keeper", pathsPassword)
			}
			return rec
		},
	}
	var mu sync.Mutex
	codes := map[string]map[int]int{}
	var wg sync.WaitGroup
	for name, do := range work {
		wg.Go(func() {
			b, seen := r.browser("device "+name), map[int]int{}
			for end := time.Now().Add(run); time.Now().Before(end); {
				rec := do(b)
				seen[rec.Code]++
				if rec.Code >= http.StatusInternalServerError && rec.Code != http.StatusServiceUnavailable {
					t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
					break
				}
			}
			mu.Lock()
			defer mu.Unlock()
			codes[name] = maps.Clone(seen)
		})
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(limit):
		t.Fatal("something is still waiting for a lock")
	}
	for _, name := range []string{"Discord sign-in", "password sign-in", "reset by one", "one resets two", "two resets one", "edited by keeper"} {
		if codes[name][http.StatusOK]+codes[name][http.StatusFound] == 0 {
			t.Errorf("%s never succeeded, so this proves nothing: %v", name, codes[name])
		}
	}
	time.Sleep(1500 * time.Millisecond)
	if n := deadlocks() - before; n != 0 {
		t.Errorf("%d deadlocks: %v", n, codes)
	}
	t.Log(codes)
}
