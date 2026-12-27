// Package enginetest starts the engine of workspaces with a list in memory and databases of the test.
package enginetest

import (
	"context"
	"sync"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace/engine"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
)

// Source is a list of workspaces in memory.
type Source struct {
	mu   sync.Mutex
	rows []engine.Workspace
	err  error
}

func NewSource(rows ...engine.Workspace) *Source { return &Source{rows: rows} }

func (s *Source) Workspaces(context.Context) ([]engine.Workspace, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]engine.Workspace(nil), s.rows...), s.err
}

// Set replaces the list; Reload makes it count.
func (s *Source) Set(rows ...engine.Workspace) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows = rows
}

// Fail makes every read return err, until Fail(nil).
func (s *Source) Fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
}

// Workspaces loads src, serves dbs by address and opens nothing else. A real database needs an administrator, a zero one does not. The process is a server with workspaces until the test ends.
func Workspaces(t testing.TB, src *Source, dbs map[string]*database.DB) *engine.Workspaces {
	t.Helper()
	ws, err := engine.NewWorkspaces(context.Background(), src, &config.Config{}, engine.Main{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ws.Pools().WithOpener(func(ctx context.Context, e *hostctx.Entry) (*database.DB, error) {
		d := dbs[e.Host]
		if d.MaxConns() == 0 {
			return d, nil
		}
		return d, engine.RequireAdministrator(ctx, d)
	})
	t.Cleanup(hostctx.EnableWorkspaces())
	return ws
}
