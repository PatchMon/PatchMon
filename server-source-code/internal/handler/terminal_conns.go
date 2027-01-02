package handler

import (
	"context"
	"math"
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
	session string
	close   func(reason string)
}

// TerminalCloseAccountChanged is the close reason sent when an admin changes or removes the account.
const TerminalCloseAccountChanged = "Account changed by an administrator"

// TerminalCloseAccessRemoved is the close reason sent when remote access is removed from the user's role.
const TerminalCloseAccessRemoved = "Remote access removed from the role"

// TerminalCloseSessionEnded is the close reason sent when the user ends the session that opened the terminal.
const TerminalCloseSessionEnded = "Session ended"

// NewTerminalConns returns an empty registry.
func NewTerminalConns() *TerminalConns {
	return &TerminalConns{m: map[terminalKey]map[*terminalConn]struct{}{}}
}

func terminalContextKey(ctx context.Context) string {
	return terminalEntryKey(hostctx.EntryFromContext(ctx))
}

func terminalEntryKey(e *hostctx.Entry) string {
	if e == nil {
		return ""
	}
	if e.ID != "" {
		return "id:" + e.ID
	}
	return "host:" + e.Host
}

func (t *TerminalConns) add(ctx context.Context, userID, sessionID string, closeFn func(reason string)) func() {
	remove, _ := t.addUpTo(ctx, userID, sessionID, closeFn, math.MaxInt)
	return remove
}

// addUpTo is add, or false when the request's context has most connections open already.
func (t *TerminalConns) addUpTo(ctx context.Context, userID, sessionID string, closeFn func(reason string), most int) (func(), bool) {
	if t == nil {
		return func() {}, true
	}
	k := terminalKey{context: terminalContextKey(ctx), user: userID}
	c := &terminalConn{session: sessionID, close: closeFn}
	t.mu.Lock()
	open := 0
	for other, set := range t.m {
		if other.context == k.context {
			open += len(set)
		}
	}
	if open >= most {
		t.mu.Unlock()
		return func() {}, false
	}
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
	}, true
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

// CloseContext closes every terminal opened in e's context.
func (t *TerminalConns) CloseContext(e *hostctx.Entry, reason string) {
	if t == nil || e == nil {
		return
	}
	key := terminalEntryKey(e)
	var closing []*terminalConn
	t.mu.Lock()
	for k, set := range t.m {
		if k.context == key {
			for c := range set {
				closing = append(closing, c)
			}
			delete(t.m, k)
		}
	}
	t.mu.Unlock()
	for _, c := range closing {
		go c.close(reason)
	}
}

// CloseSession closes the user's terminals opened from sessionID in the request's context.
func (t *TerminalConns) CloseSession(ctx context.Context, userID, sessionID, reason string) int {
	return t.closeMatching(ctx, userID, reason, func(s string) bool { return s == sessionID })
}

// CloseOtherSessions closes the user's terminals in the request's context except
// those opened from keepSessionID; an empty keepSessionID closes them all.
func (t *TerminalConns) CloseOtherSessions(ctx context.Context, userID, keepSessionID, reason string) int {
	return t.closeMatching(ctx, userID, reason, func(s string) bool { return keepSessionID == "" || s != keepSessionID })
}

func (t *TerminalConns) closeMatching(ctx context.Context, userID, reason string, match func(session string) bool) int {
	if t == nil {
		return 0
	}
	k := terminalKey{context: terminalContextKey(ctx), user: userID}
	var closing []*terminalConn
	t.mu.Lock()
	if set := t.m[k]; set != nil {
		for c := range set {
			if match(c.session) {
				closing = append(closing, c)
				delete(set, c)
			}
		}
		if len(set) == 0 {
			delete(t.m, k)
		}
	}
	t.mu.Unlock()
	for _, c := range closing {
		go c.close(reason)
	}
	return len(closing)
}
