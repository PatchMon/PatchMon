package handler

import (
	"context"
	"net/http"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

type closeRecorder struct {
	t  *testing.T
	ch chan string
}

func newCloseRecorder(t *testing.T) *closeRecorder {
	return &closeRecorder{t: t, ch: make(chan string, 32)}
}

func (r *closeRecorder) open(tc *TerminalConns, ctx context.Context, userID, name string) {
	tc.add(ctx, userID, "", func(reason string) { r.ch <- name + ":" + reason })
}

func (r *closeRecorder) expect(want ...string) {
	r.t.Helper()
	got := map[string]bool{}
	for range want {
		select {
		case v := <-r.ch:
			got[v] = true
		case <-time.After(5 * time.Second):
			r.t.Fatalf("closed %v, want %v", got, want)
		}
	}
	for _, w := range want {
		if !got[w] {
			r.t.Fatalf("closed %v, want %v", got, want)
		}
	}
	select {
	case extra := <-r.ch:
		r.t.Fatalf("also closed %q", extra)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestAdminTfaResetClosesTheUsersTerminalsInThatContext(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	x := newTfaResetHarness(t, d, d)
	tc := NewTerminalConns()
	x.h.terminals = tc
	rec := newCloseRecorder(t)
	a := hostctx.WithEntry(ctx, &hostctx.Entry{ID: "ctx-a", Host: "a.example"})
	b := hostctx.WithEntry(ctx, &hostctx.Entry{ID: "ctx-b", Host: "b.example"})

	admin := x.mkUser(ctx, "admin", false)
	target := x.mkUser(ctx, "user", true)
	bystander := x.mkUser(ctx, "user", true)
	rec.open(tc, a, target.ID, "a-target")
	rec.open(tc, b, target.ID, "b-target")
	rec.open(tc, a, bystander.ID, "a-bystander")

	if r := x.post(a, admin, target.ID, map[string]string{"password": "wrong"}); r.Code != http.StatusForbidden {
		t.Fatalf("wrong password: %d", r.Code)
	}
	rec.expect()

	if r := x.post(a, admin, target.ID, map[string]string{"password": tfaResetTestPassword}); r.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", r.Code, r.Body.String())
	}
	rec.expect("a-target:" + TerminalCloseAccountChanged)
	if n := tc.CloseUser(b, target.ID, "x"); n != 1 {
		t.Fatalf("terminals left in the other context: %d, want 1", n)
	}
	rec.expect("b-target:x")
}
