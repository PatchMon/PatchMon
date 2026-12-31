package queue

import (
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/hibiken/asynq"
)

func TestAQueuedIntervalIsReadWhenItRuns(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	exec := func(sql string) {
		t.Helper()
		if _, err := d.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key, compliance_enabled, compliance_on_demand_only, compliance_interval_sent) VALUES ('h', 'h', 'linux', '1', NOW(), 'a', 'a', true, false, 1440)`)
	reg := agentregistry.New()
	h := NewScanIntervalHandler(reg, d, nil)
	run := func() {
		t.Helper()
		task, err := NewScanIntervalTask("a", "", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if err := h.ProcessTask(t.Context(), asynq.NewTask(task.Type(), task.Payload())); err != nil {
			t.Fatal(err)
		}
	}
	rows := func() int {
		t.Helper()
		id := "a"
		r, err := ScanIntervalsToSend(t.Context(), d, &id)
		if err != nil {
			t.Fatal(err)
		}
		return len(r)
	}
	exec(`UPDATE policies SET settings = jsonb_set(settings, '{integrations,compliance_scan_interval_minutes}', '360') WHERE is_default`)
	run()
	if rows() != 1 {
		t.Error("an agent that is not connected counts as told")
	}
	exec(`UPDATE policies SET settings = jsonb_set(settings, '{integrations,compliance_scan_interval_minutes}', '1440') WHERE is_default`)
	reg.Register("a", false, "")
	run()
	var at *time.Time
	if err := d.RawQueryRow(t.Context(), `SELECT compliance_interval_sent_at FROM hosts`).Scan(&at); err != nil || at != nil {
		t.Errorf("the interval was changed back before the task ran, but the agent was told at %v, %v", at, err)
	}
}
