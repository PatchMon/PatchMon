// Package msp is MSP mode: clients of one server, each limited to the hosts in its own host groups.
package msp

import (
	"context"
	"errors"
	"fmt"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/jackc/pgx/v5"
)

type scopeHook struct {
	lic   *license.Service
	pools clientPools
}

// NewScopeHook returns the hook that limits client users to their client.
func NewScopeHook(lic *license.Service) clientscope.Hook { return &scopeHook{lic: lic} }

func (h *scopeHook) Licensed(ctx context.Context) bool { return ClientLoginsLicensed(ctx, h.lic) }

func (h *scopeHook) Lookup(ctx context.Context, normal *database.DB, userID string) (*clientscope.Scope, error) {
	if !clientLoginsAllowed(ctx) {
		return nil, nil
	}
	var stored string
	var outside bool
	var clientID, role *string
	err := normal.RawQueryRow(ctx, `SELECT u.role, c.client_id, c.role, COALESCE(m.act_outside_window, false)
		FROM users u LEFT JOIN msp_client_users c ON c.user_id = u.id LEFT JOIN msp_clients m ON m.id = c.client_id WHERE u.id = $1`, userID).
		Scan(&stored, &clientID, &role, &outside)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("client of user: %w", err)
	case clientID != nil && role != nil:
		return &clientscope.Scope{ClientID: *clientID, Role: *role, UserID: userID, OutsideWindow: outside}, nil
	case stored == models.RoleMSPClient:
		return nil, clientscope.ErrNoClient
	}
	return nil, nil
}

func (h *scopeHook) Access(method, pattern string) clientscope.Access {
	r := route{method, pattern}
	if _, ok := clientActions[r]; ok {
		return clientscope.ClientAction
	}
	return clientRoutes[r]
}

func (h *scopeHook) ClientDB(ctx context.Context, normal *database.DB) (*database.DB, error) {
	if !clientLoginsAllowed(ctx) {
		return nil, errNotAllowedHere
	}
	return h.pools.get(ctx, normal)
}

func (h *scopeHook) HasClients(ctx context.Context, query clientscope.QueryRow) (has bool, err error) {
	if !clientLoginsAllowed(ctx) {
		return false, nil
	}
	err = query(ctx, clientscope.HasClientsSQL).Scan(&has)
	return has, err
}

func (h *scopeHook) BelongsToClient(ctx context.Context, query clientscope.QueryRow, userID string) (belongs bool, err error) {
	err = query(ctx, `SELECT EXISTS (SELECT 1 FROM msp_client_users WHERE user_id = $1)`, userID).Scan(&belongs)
	return belongs, err
}

func (h *scopeHook) Enter(ctx context.Context, normal *database.DB) (func(), error) {
	s, ok := clientscope.From(ctx)
	if !ok {
		return nil, errNoScope
	}
	p, err := h.pools.open(normal)
	if err != nil {
		return nil, err
	}
	return p.turns.enter(ctx, s.ClientID)
}
