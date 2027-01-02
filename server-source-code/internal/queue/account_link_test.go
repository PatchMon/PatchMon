package queue

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/hibiken/asynq"
)

type accountLinkSpy struct {
	mu    sync.Mutex
	dbs   map[string]*database.DB
	ran   []string
	again time.Duration
	t     *testing.T
}

func (s *accountLinkSpy) note(ctx context.Context, work string) string {
	host := hostctx.TenantHostKey(ctx)
	if host == "" || hostctx.DBFromContext(ctx) == nil || hostctx.DBFromContext(ctx) != s.dbs[host] {
		s.t.Errorf("%s ran without its own context: host %q", work, host)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ran = append(s.ran, work+" "+host)
	return host
}

func (s *accountLinkSpy) Sweep(ctx context.Context) (time.Duration, error) {
	switch s.note(ctx, "sweep") {
	case "a.example.test":
		return 0, errors.New("down")
	case "b.example.test":
		panic("broken context")
	}
	return s.again, nil
}

func (s *accountLinkSpy) OutboxDue(ctx context.Context) bool {
	if s.note(ctx, "due") == "a.example.test" {
		panic("broken context")
	}
	return true
}

func (s *accountLinkSpy) Outbox(ctx context.Context) error { s.note(ctx, "outbox"); return nil }

func TestAccountLinkWorkRunsPerContext(t *testing.T) {
	_, client, inspector := newMiniredisClient(t)
	hosts := []string{"a.example.test", "b.example.test", "c.example.test"}
	dbs := map[string]*database.DB{}
	var entries []*hostctx.Entry
	for i, h := range hosts {
		dbs[h] = &database.DB{}
		entries = append(entries, &hostctx.Entry{ID: h, Slug: string(rune('a' + i)), Host: h, DatabaseURL: "test"})
	}
	reg := hostctxtest.Registry(t, entries...)
	spy := &accountLinkSpy{dbs: dbs, again: time.Hour, t: t}
	h := NewAccountLinkHandler(&database.DB{}, hostctxtest.PoolCache(reg, dbs), spy, client, nil)
	run := func(typ string, payload []byte) {
		t.Helper()
		if err := h.ProcessTask(context.Background(), asynq.NewTask(typ, payload)); err != nil {
			t.Fatal(err)
		}
	}

	run(TypeAccountLinkSweep, nil)
	run(TypeAccountLinkSweep, nil)
	scheduled, err := inspector.ListScheduledTasks(QueueAccountLink)
	if err != nil {
		t.Fatal(err)
	}
	pending, _ := inspector.ListPendingTasks(QueueAccountLink)
	if len(scheduled)+len(pending) != len(hosts) || len(spy.ran) != 0 {
		t.Fatalf("scheduled %d, pending %d, ran %v", len(scheduled), len(pending), spy.ran)
	}
	for _, task := range append(scheduled, pending...) {
		run(task.Type, task.Payload)
		_ = inspector.DeleteTask(QueueAccountLink, task.ID)
	}
	slices.Sort(spy.ran)
	if got := strings.Join(spy.ran, ","); got != "sweep a.example.test,sweep b.example.test,sweep c.example.test" {
		t.Errorf("ran %s", got)
	}
	scheduled, _ = inspector.ListScheduledTasks(QueueAccountLink)
	if len(scheduled) != 1 || !strings.HasPrefix(scheduled[0].ID, "account-link-again:c.example.test:") {
		t.Errorf("again tasks %+v", scheduled)
	}

	spy.ran = nil
	run(TypeAccountLinkOutbox, nil)
	pending, _ = inspector.ListPendingTasks(QueueAccountLink)
	if len(pending) != 2 {
		t.Fatalf("outbox tasks = %d, want the two healthy contexts", len(pending))
	}
	spy.ran = nil
	run(pending[0].Type, pending[0].Payload)
	if len(spy.ran) != 1 || !strings.HasPrefix(spy.ran[0], "outbox ") {
		t.Errorf("ran %v", spy.ran)
	}

	spy.ran = nil
	for _, payload := range []string{`{"host":"","work":"sweep"}`, `{"host":"gone.example.test","work":"sweep"}`, `x`} {
		run(TypeAccountLinkContext, []byte(payload))
	}
	off := NewAccountLinkHandler(&database.DB{}, nil, spy, client, nil)
	_ = off.ProcessTask(context.Background(), asynq.NewTask(TypeAccountLinkSweep, nil))
	off = NewAccountLinkHandler(&database.DB{}, hostctxtest.PoolCache(reg, dbs), nil, client, nil)
	_ = off.ProcessTask(context.Background(), asynq.NewTask(TypeAccountLinkSweep, nil))
	if len(spy.ran) != 0 {
		t.Errorf("ran %v", spy.ran)
	}
}

func TestSpreadOver(t *testing.T) {
	a, b := spreadOver("a.example.test", time.Hour), spreadOver("b.example.test", time.Hour)
	if a == b || a != spreadOver("a.example.test", time.Hour) || a >= time.Hour || b >= time.Hour {
		t.Errorf("a %v, b %v", a, b)
	}
}
