// Package workspace creates, suspends and deletes the workspaces that main serves beside itself.
package workspace

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

// Source reads the list from main's database. Its URLs follow DATABASE_URL, so that a move of the database server needs no change here.
type Source struct {
	db      *database.DB
	mainURL string
}

func NewSource(db *database.DB, cfg *config.Config) *Source {
	return &Source{db: db, mainURL: cfg.DatabaseURL}
}

// Workspaces implements hostctx.WorkspaceSource.
func (s *Source) Workspaces(ctx context.Context) ([]hostctx.Workspace, error) {
	rows, err := s.db.Queries.ListWorkspaces(ctx)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	enc, err := util.NewEncryption()
	if err != nil {
		return nil, err
	}
	out := make([]hostctx.Workspace, 0, len(rows))
	for _, r := range rows {
		w := hostctx.Workspace{ID: r.ID, Address: r.Address, State: hostctx.WorkspaceState(r.State)}
		if w.State == hostctx.WorkspaceActive || w.State == hostctx.WorkspaceSuspended {
			// Without its URL the workspace stays closed and its address reserved; the others are served.
			if w.DatabaseURL, err = databaseURL(s.mainURL, r.DatabaseName, r.PasswordEnc, enc); err != nil {
				slog.Error("workspace not served: its database password cannot be read, was the encryption key changed?", "workspace_id", r.ID, "address", r.Address)
			}
		}
		out = append(out, w)
	}
	return out, nil
}

// databaseURL is DATABASE_URL with the workspace's own database, user and password.
func databaseURL(mainURL, name string, passwordEnc *string, enc *util.Encryption) (string, error) {
	password := ""
	if passwordEnc != nil {
		password = util.DecryptStored(enc, *passwordEnc)
	}
	if password == "" {
		return "", fmt.Errorf("no readable password for %s", name)
	}
	u, err := url.Parse(database.NormalizeURL(mainURL))
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return "", fmt.Errorf("DATABASE_URL is not a postgres:// address")
	}
	u.User, u.Path, u.RawPath = url.UserPassword(name, password), "/"+name, ""
	q := u.Query()
	for _, k := range []string{"user", "password", "dbname", "database"} {
		q.Del(k)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}
