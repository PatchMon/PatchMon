package handler

import (
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/google/uuid"
)

func TestAgentUpdateRecentlySentSuppressesTheReconnectAfterAnUpdate(t *testing.T) {
	d := pgtest.Open(t)
	ctx := t.Context()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := d.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	host := func() string {
		id := "h-" + uuid.NewString()
		exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ($1, $1, 'linux', '1', NOW(), $1, $1)`, id)
		return id
	}
	job := func(hostID, name, status, age string) {
		exec(`INSERT INTO job_history (id, job_id, queue_name, job_name, host_id, api_id, status, created_at, updated_at, completed_at)
			VALUES ($1, $1, 'agent-commands', $2, $3, $3, $4, NOW() - $5::interval, NOW(), NOW() - $5::interval)`,
			uuid.NewString(), name, hostID, status, age)
	}

	sent := host()
	job(sent, queue.TypeUpdateAgent, "completed", "20 seconds")
	if !agentUpdateRecentlySent(ctx, d, sent) {
		t.Error("an update_agent sent 20s ago must suppress a second offer on the reconnect it causes")
	}

	old := host()
	job(old, queue.TypeUpdateAgent, "completed", "16 minutes")
	if agentUpdateRecentlySent(ctx, d, old) {
		t.Error("an update older than the dedupe window must not block a new offer")
	}

	failed := host()
	job(failed, queue.TypeUpdateAgent, "failed", "20 seconds")
	if agentUpdateRecentlySent(ctx, d, failed) {
		t.Error("an update that was never sent must not block a new offer")
	}

	other := host()
	job(other, queue.TypeReportNow, "completed", "20 seconds")
	if agentUpdateRecentlySent(ctx, d, other) {
		t.Error("another job type must not block an agent update offer")
	}
}
