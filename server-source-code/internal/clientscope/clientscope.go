// Package clientscope carries which client a signed-in client user belongs to, and the hook that decides what they may reach.
package clientscope

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
)

// Scope is the client a request is limited to and the role its user holds there.
type Scope struct {
	ClientID string
	Role     string
	UserID   string
}

// Access says which database a route is served from for a client user.
type Access int

const (
	// Refused is the zero value, so a route nobody listed is closed.
	Refused Access = iota
	// OwnAccount routes use the normal database and only the session's own user ID.
	OwnAccount
	// ClientPool routes use the connection that sees only the client's hosts.
	ClientPool
)

// ErrNoClient is returned for a user who holds the reserved client role and belongs to no client.
var ErrNoClient = errors.New("client user belongs to no client")

// QueryRow reads one row, from a connection or inside a transaction.
type QueryRow func(ctx context.Context, sql string, args ...any) pgx.Row

// ErrBusy is returned when a client already has too many requests waiting.
var ErrBusy = errors.New("client has too many requests waiting")

// HasClientsSQL answers HasClients. The row it finds stays when the last client is deleted.
const HasClientsSQL = `SELECT EXISTS (SELECT 1 FROM msp_had_clients)`

// Hook is filled by the Enterprise code. Without one, client users can reach nothing.
type Hook interface {
	// Licensed reports whether client users may sign in under the licence of the request's context.
	Licensed(ctx context.Context) bool
	// Lookup reads normal, and returns nil for a user who is not a client user.
	Lookup(ctx context.Context, normal *database.DB, userID string) (*Scope, error)
	// Access answers for a method and a full chi route pattern.
	Access(method, pattern string) Access
	// ClientDB returns the connection that sees only the client in ctx.
	ClientDB(ctx context.Context, normal *database.DB) (*database.DB, error)
	// HasClients reports whether the database has or ever had a client.
	HasClients(ctx context.Context, query QueryRow) (bool, error)
	// BelongsToClient reports whether a user is assigned to a client.
	BelongsToClient(ctx context.Context, query QueryRow, userID string) (bool, error)
	// Enter waits for a turn of the client in ctx. Call leave when the request ends.
	Enter(ctx context.Context, normal *database.DB) (leave func(), err error)
}

var installed Hook

// Install sets the hook; only ee.Register calls it, before the router is built.
func Install(h Hook) { installed = h }

// Installed returns the hook, or nil in a build without one.
func Installed() Hook { return installed }

// Every client view depends on ViewAnchor, and a session with client views holds SessionLock shared.
const (
	ViewAnchor        = "public.patchmon_client_views"
	SessionLock int64 = 0x6d73705f76696577
)

type contextKey struct{}

// With returns ctx limited to s.
func With(ctx context.Context, s Scope) context.Context {
	return context.WithValue(ctx, contextKey{}, s)
}

// IsClient reports whether ctx is a client user's request.
func IsClient(ctx context.Context) bool {
	_, ok := From(ctx)
	return ok
}

// From returns the scope of a client user's request; ok is false for staff.
func From(ctx context.Context) (s Scope, ok bool) {
	s, ok = ctx.Value(contextKey{}).(Scope)
	return s, ok
}
