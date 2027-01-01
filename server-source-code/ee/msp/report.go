package msp

import (
	"context"
	"errors"
	"fmt"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/jackc/pgx/v5"
)

const (
	// A report has no user. The name belongs to none, so the views show no role and no account.
	reportReader   = "scheduled report"
	reportsRunning = 1
)

func (h *scopeHook) ReportClient(ctx context.Context, normal *database.DB, groupIDs []string) (clientID string, err error) {
	err = normal.RawQueryRow(ctx, `SELECT min(g.client_id) FROM host_groups hg LEFT JOIN msp_client_groups g ON g.host_group_id = hg.id
		WHERE hg.id = ANY($1::text[]) HAVING count(DISTINCT g.client_id) = 1 AND count(g.client_id) = count(*)`, groupIDs).Scan(&clientID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("client of the report: %w", err)
	}
	return clientID, nil
}

func (h *scopeHook) OpenReport(ctx context.Context, normal *database.DB, clientID string) (context.Context, *database.DB, func(), error) {
	st, err := ensureRole(ctx, normal)
	if err != nil {
		return nil, nil, nil, err
	}
	if st.State != stateReady {
		return nil, nil, nil, notifications.Refused("the report is for one client, and what that client may see cannot be read: " + st.Message)
	}
	p, err := h.pools.open(normal)
	if err != nil {
		return nil, nil, nil, err
	}
	select {
	case p.reports <- struct{}{}:
	case <-ctx.Done():
		return nil, nil, nil, ctx.Err()
	}
	done := func() { <-p.reports }
	scoped := clientscope.With(ctx, clientscope.Scope{ClientID: clientID, Role: reportReader, UserID: reportReader})
	client, err := h.ClientDB(scoped, normal)
	if err != nil {
		done()
		return nil, nil, nil, err
	}
	return scoped, client, done, nil
}
