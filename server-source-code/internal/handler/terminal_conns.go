package handler

import (
	"context"
	"sync"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

// TerminalConns tracks open SSH terminal websockets per context and user, so
// disabling or deleting a user closes the terminals they opened.
type TerminalConns struct {
	mu sync.Mutex
	m  map[terminalKey]map[*terminalConn]struct{}
}

type terminalKey struct {
	context string
	user    string
}

type terminalConn struct {
	close func(reason string)
}

// TerminalCloseAccountChanged is the close reason sent when an admin changes or removes the account.
const TerminalCloseAccountChanged = "Account changed by an administrator"

// NewTerminalConns returns an empty registry.
func NewTerminalConns() *TerminalConns {
	return &TerminalConns{m: map[terminalKey]map[*terminalConn]struct{}{}}
}

func terminalContextKey(ctx context.Context) string {
	e := hostctx.EntryFromContext(ctx)
	if e == nil {
		return ""
	}
	if e.ID != "" {
		return "id:" + e.ID
	}
	return "host:" + e.Host
}

func (t *TerminalConns) add(ctx context.Context, userID string, closeFn func(reason string)) func() {
	if t == nil {
		return func() {}
	}
	k := terminalKey{context: terminalContextKey(ctx), user: userID}
	c := &terminalConn{close: closeFn}
	t.mu.Lock()
	set := t.m[k]
	if set == nil {
		set = map[*terminalConn]struct{}{}
		t.m[k] = set
	}
	set[c] = struct{}{}
	t.mu.Unlock()
	return func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if set := t.m[k]; set != nil {
			delete(set, c)
			if len(set) == 0 {
				delete(t.m, k)
			}
		}
	}
}

// CloseUser closes every terminal the user opened in the request's context with
// reason and returns how many it closed.
func (t *TerminalConns) CloseUser(ctx context.Context, userID, reason string) int {
	if t == nil {
		return 0
	}
	k := terminalKey{context: terminalContextKey(ctx), user: userID}
	t.mu.Lock()
	set := t.m[k]
	delete(t.m, k)
	t.mu.Unlock()
	for c := range set {
		go c.close(reason)
	}
	return len(set)
}
