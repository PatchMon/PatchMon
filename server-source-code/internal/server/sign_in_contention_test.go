package server

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSignInsAndResetsOfTheSameUsersDoNotDeadlock(t *testing.T) {
	const atLeast, atMost, stuck = 20 * time.Second, 2 * time.Minute, 4 * time.Minute
	t.Setenv("PASSWORD_RATE_LIMIT_MAX", "1000000")
	r := newSignInRig(t, signInRigOptions{contexts: true, link: "off"})
	for _, name := range []string{"keeper", "three", "four"} {
		r.account(account{name: name, role: "superadmin"})
	}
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
	before, started := deadlocks(), time.Now()

	// Password checks are capped for the whole process, and one that waits too long is turned away.
	busy := func(rec *httptest.ResponseRecorder) bool {
		return rec.Code == http.StatusServiceUnavailable && strings.Contains(rec.Body.String(), "Too many sign-in attempts")
	}
	var mu sync.Mutex
	codes := map[string]map[int]int{}
	note := func(name string, rec *httptest.ResponseRecorder) *httptest.ResponseRecorder {
		mu.Lock()
		defer mu.Unlock()
		if codes[name] == nil {
			codes[name] = map[int]int{}
		}
		codes[name][rec.Code]++
		if rec.Code >= http.StatusInternalServerError && !busy(rec) {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
		return rec
	}
	needed := []string{"Discord sign-in", "password sign-in", "reset by three", "reset by four", "one resets two", "two resets one", "own password change", "edited by keeper"}
	missing := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.DeleteFunc(slices.Clone(needed), func(name string) bool {
			return codes[name][http.StatusOK]+codes[name][http.StatusFound] > 0
		})
	}

	reset := func(b *browser, id string) *httptest.ResponseRecorder {
		return b.do(http.MethodPost, "/api/v1/auth/admin/users/"+id+"/reset-password", map[string]any{"newPassword": pathsPassword})
	}
	signIn := func(b *browser, name string) {
		for !isSignedIn(note("signing in to act", b.login(name, pathsPassword))) && !t.Failed() && time.Since(started) < atMost {
			time.Sleep(100 * time.Millisecond)
		}
	}
	signedInAs := func(b *browser, name string, act func() *httptest.ResponseRecorder) *httptest.ResponseRecorder {
		rec := act()
		if rec.Code == http.StatusUnauthorized {
			signIn(b, name)
		}
		return rec
	}
	// Whatever signs the target out holds calm for reading, so that the target's own change can also run between them.
	var calm sync.RWMutex
	calmly := func(name string, act func(b *browser) *httptest.ResponseRecorder) func(b *browser) {
		return func(b *browser) {
			calm.RLock()
			defer calm.RUnlock()
			note(name, act(b))
		}
	}
	discordSignIn := func(b *browser) {
		note("Discord sign-in", b.discord("41", "target@example.test"))
		time.Sleep(50 * time.Millisecond)
	}
	turn := 0
	work := map[string]func(b *browser){
		"Discord":               discordSignIn,
		"Discord, other device": discordSignIn,
		"password":              calmly("password sign-in", func(b *browser) *httptest.ResponseRecorder { return b.login("target", pathsPassword) }),
		"three": calmly("reset by three", func(b *browser) *httptest.ResponseRecorder {
			return signedInAs(b, "three", func() *httptest.ResponseRecorder { return reset(b, target) })
		}),
		"four": calmly("reset by four", func(b *browser) *httptest.ResponseRecorder {
			return signedInAs(b, "four", func() *httptest.ResponseRecorder { return reset(b, target) })
		}),
		"signs out everywhere": calmly("signs out everywhere", func(b *browser) *httptest.ResponseRecorder {
			b.discord("41", "target@example.test")
			return b.do(http.MethodDelete, "/api/v1/auth/sessions", nil)
		}),
		"keeper": calmly("edited by keeper", func(b *browser) *httptest.ResponseRecorder {
			role := map[bool]string{true: "readonly", false: "user"}[time.Now().UnixNano()%2 == 0]
			return signedInAs(b, "keeper", func() *httptest.ResponseRecorder {
				return b.do(http.MethodPut, "/api/v1/auth/admin/users/"+target, map[string]any{"role": role})
			})
		}),
		// Every other change runs against the resets too; the rest only against Discord sign-ins, so that some succeed.
		"own change": func(b *browser) {
			turn++
			calm.Lock()
			held := true
			release := func() {
				if held {
					calm.Unlock()
					held = false
				}
			}
			defer release()
			admin := r.browser("device restores")
			signIn(admin, "keeper")
			note("password restored", reset(admin, target))
			signIn(b, "target")
			if turn%2 == 0 {
				release()
			}
			note("own password change", b.do(http.MethodPut, "/api/v1/auth/change-password", map[string]any{"currentPassword": pathsPassword, "newPassword": pathsNew}))
			note("password restored", reset(admin, target))
			release()
			time.Sleep(500 * time.Millisecond)
		},
		// These two only reset each other: they are signed out too often to do anything else as well.
		// Both start signed in and at once. The one who is overtaken signs in again and goes second.
		"one and two": func(*browser) {
			type side struct {
				b                  *browser
				name, action, over string
			}
			sides := []side{{r.browser("device side one"), "one", "one resets two", two}, {r.browser("device side two"), "two", "two resets one", one}}
			for _, s := range sides {
				signIn(s.b, s.name)
			}
			recs := make([]*httptest.ResponseRecorder, len(sides))
			start := make(chan struct{})
			var both sync.WaitGroup
			for i, s := range sides {
				both.Go(func() {
					<-start
					recs[i] = note(s.action, reset(s.b, s.over))
				})
			}
			close(start)
			both.Wait()
			if recs[0].Code == http.StatusOK && recs[1].Code == http.StatusOK {
				t.Error("one and two both reset the other, so one of them acted after being signed out")
			}
			for i, s := range sides {
				if recs[i].Code != http.StatusOK {
					signIn(s.b, s.name)
					note(s.action, reset(s.b, s.over))
				}
			}
		},
	}
	var wg sync.WaitGroup
	for name, do := range work {
		wg.Go(func() {
			b := r.browser("device " + name)
			for !t.Failed() && time.Since(started) < atMost && (time.Since(started) < atLeast || len(missing()) > 0) {
				do(b)
			}
		})
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(stuck):
		t.Fatal("something is still waiting for a lock")
	}
	if names := missing(); len(names) != 0 {
		t.Errorf("never succeeded, so this proves nothing about them: %q", names)
	}
	time.Sleep(1500 * time.Millisecond)
	if n := deadlocks() - before; n != 0 {
		t.Errorf("%d deadlocks: %v", n, codes)
	}
	t.Log(codes)
}
