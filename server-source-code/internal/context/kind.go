package context

import (
	stdctx "context"
	"sync/atomic"
)

// Mode is what this process serves, decided once at start.
type Mode int

const (
	ModePlain Mode = iota
	ModeCloud
	// ModeWorkspaces is an install, called main, that also serves workspaces with their own database.
	ModeWorkspaces
)

func (m Mode) String() string {
	switch m {
	case ModeCloud:
		return "cloud"
	case ModeWorkspaces:
		return "workspaces"
	}
	return "plain"
}

var workspacesProcess atomic.Bool

// EnableWorkspaces makes this process ModeWorkspaces. Called once at startup, before the queue and the router start. Tests call undo.
func EnableWorkspaces() (undo func()) {
	multi := multiContext.Load()
	workspacesProcess.Store(true)
	EnableMultiContextChecks()
	return func() {
		workspacesProcess.Store(false)
		multiContext.Store(multi)
	}
}

// ProcessMode is the mode decided at start, for code that has no request or job at hand.
func ProcessMode() Mode {
	switch {
	case workspacesProcess.Load():
		return ModeWorkspaces
	case multiContext.Load():
		return ModeCloud
	}
	return ModePlain
}

// Kind is what a request or a job belongs to. The zero value is no kind and is trusted with nothing.
type Kind int

const (
	_ Kind = iota
	KindPlain
	// KindCloud is anything on PatchMon Cloud, with or without a registry entry.
	KindCloud
	// KindMain is the install's own context on a server that also serves workspaces.
	KindMain
	// KindWorkspace is a workspace, and anything on such a server that is not marked as main.
	KindWorkspace
)

func (k Kind) String() string {
	switch k {
	case KindPlain:
		return "plain"
	case KindCloud:
		return "cloud"
	case KindMain:
		return "main"
	case KindWorkspace:
		return "workspace"
	}
	return "unknown"
}

// RunsInstall reports whether the context belongs to whoever runs this server, so process-wide settings are theirs.
func (k Kind) RunsInstall() bool { return k == KindPlain || k == KindMain }

// KindOf answers for the request or job ctx belongs to.
func KindOf(ctx stdctx.Context) Kind {
	switch {
	case mainWorkspaces(ctx) != nil && EntryFromContext(ctx) == nil:
		return KindMain
	case ProcessMode() == ModeWorkspaces:
		return KindWorkspace
	case ProcessMode() == ModeCloud || EntryFromContext(ctx) != nil:
		return KindCloud
	}
	return KindPlain
}

const mainContextKey contextKey = "main_context"

// WithMain marks ctx as main's on a server with workspaces. It returns ctx unchanged when ws is nil.
func WithMain(ctx stdctx.Context, ws Workspaces) stdctx.Context {
	if ws == nil {
		return ctx
	}
	if EntryFromContext(ctx) != nil {
		ctx = WithEntry(ctx, nil)
	}
	return stdctx.WithValue(ctx, mainContextKey, ws)
}

// mainWorkspaces is nil unless this process serves workspaces, whatever ctx carries: a nil engine in the interface is not nil.
func mainWorkspaces(ctx stdctx.Context) Workspaces {
	if ProcessMode() != ModeWorkspaces {
		return nil
	}
	ws, _ := ctx.Value(mainContextKey).(Workspaces)
	return ws
}
