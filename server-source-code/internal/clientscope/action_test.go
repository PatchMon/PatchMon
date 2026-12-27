package clientscope

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
)

type fakeTx struct {
	pgx.Tx
	rolledBack bool
}

func (t *fakeTx) Rollback(context.Context) error { t.rolledBack = true; return nil }

type beginHook struct {
	Hook
	licensed, may bool
	err           error
	asked         int
}

func (h *beginHook) Licensed(context.Context) bool { return h.licensed }

func (h *beginHook) StillMay(context.Context, pgx.Tx, Scope, Action) (bool, error) {
	h.asked++
	return h.may, h.err
}

func TestBeginGivesAClientOnlyTheActionItWasAllowed(t *testing.T) {
	saved := installed
	t.Cleanup(func() { installed = saved })
	broken := errors.New("broken")
	staff := context.Background()
	client := With(staff, Scope{ClientID: "c", UserID: "u"})
	acting := WithAction(client, Action{Name: "patch"})
	for name, tc := range map[string]struct {
		ctx  context.Context
		hook *beginHook
		want error
	}{
		"staff":                      {staff, &beginHook{}, nil},
		"client without an action":   {client, &beginHook{licensed: true, may: true}, ErrAccessChanged},
		"client, allowed":            {acting, &beginHook{licensed: true, may: true}, nil},
		"client, no longer allowed":  {acting, &beginHook{licensed: true}, ErrAccessChanged},
		"client, no longer licensed": {acting, &beginHook{may: true}, ErrAccessChanged},
		"client, nobody can tell":    {acting, &beginHook{licensed: true, may: true, err: broken}, broken},
		"client, no Enterprise code": {acting, nil, ErrAccessChanged},
	} {
		installed = nil
		if tc.hook != nil {
			installed = tc.hook
		}
		tx := &fakeTx{}
		got, err := Begin(tc.ctx, func(context.Context) (pgx.Tx, error) { return tx, nil })
		if !errors.Is(err, tc.want) || (err == nil) != (got != nil) {
			t.Errorf("%s: %v %v, want %v", name, got, err, tc.want)
		}
		if asked := tc.hook != nil && tc.hook.asked > 0; tc.want != nil && asked && !tx.rolledBack {
			t.Errorf("%s: the transaction stays open", name)
		}
		if name == "staff" && tc.hook.asked != 0 {
			t.Error("staff were checked as a client")
		}
	}
}
