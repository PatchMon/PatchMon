package queue

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
)

type queryCounter struct{ n int }

func (c *queryCounter) Exec(context.Context, string, ...interface{}) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, errors.New("unexpected")
}

func (c *queryCounter) Query(context.Context, string, ...interface{}) (pgx.Rows, error) {
	c.n++
	return nil, errors.New("counted")
}

func (c *queryCounter) QueryRow(context.Context, string, ...interface{}) pgx.Row { return nil }

func TestOnlyTypesWithADuplicateCheckLoadTheActiveAlerts(t *testing.T) {
	for eventType, want := range map[string]int{
		"api_credential_created": 0, "mcp_client_added": 0, "user_created": 0, "patch_run_failed": 0,
		"host_down": 1, "agent_update": 1, "server_update": 1, "host_security_updates_exceeded": 1, "host_pending_updates_exceeded": 1,
		"vuln_cve_escalated": 1, "vuln_fix_available": 1, alertSnapshotStuck: 1, "container_stopped": 1, "container_started": 1,
	} {
		c := &queryCounter{}
		p := notifications.NotificationDeliverPayload{EventType: eventType}
		if (&NotificationDeliverHandler{}).hasActiveMatchingAlert(context.Background(), &database.DB{Queries: db.New(c)}, p) || c.n != want {
			t.Errorf("%s: %d queries, want %d", eventType, c.n, want)
		}
	}
}
