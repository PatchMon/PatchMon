package queue

import (
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/policysched"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
)

func TestAPolicysQueuedRunIsCancelledOnceItsHostIsManual(t *testing.T) {
	policyRun := func(host string) []byte {
		return policysched.Run{HostID: host, PolicyID: "p", PolicyName: "Weekly"}.Snapshot()
	}
	for name, tc := range map[string]struct {
		snapshot  func(host string) []byte
		approve   bool
		scheduled bool
		automatic bool
		want      string
	}{
		"queued by the policy":              {snapshot: policyRun, want: "cancelled"},
		"scheduled by the policy":           {snapshot: policyRun, scheduled: true, want: "cancelled"},
		"approved by a person":              {snapshot: policyRun, approve: true, want: "queued"},
		"started by a person":               {want: "queued"},
		"the host still follows its policy": {snapshot: policyRun, automatic: true, want: "queued"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newDeadlineFixture(t)
			hostID, runID := uuid.NewString(), uuid.NewString()
			exec := func(sql string, args ...any) {
				t.Helper()
				if _, err := f.d.Exec(f.ctx, sql, args...); err != nil {
					t.Fatal(err)
				}
			}
			exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, created_at, updated_at) VALUES ($1, $1, 'Ubuntu', '24.04', 'active', $1, $1, NOW(), NOW())`, hostID)
			exec(`INSERT INTO policies (id, name, priority, settings) VALUES ('p', 'Weekly', 10, '{"version":1,"schedule":{"trigger":"on_available_delay","delay_minutes":10080}}')`)
			exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('p', 'host', $1)`, hostID)
			exec(`INSERT INTO users (id, username, email, updated_at) VALUES ('u', 'u', 'u@example.com', NOW())`)
			var at *time.Time
			if tc.scheduled {
				past := time.Now().Add(-time.Minute)
				at = &past
			}
			var snapshot []byte
			if tc.snapshot != nil {
				snapshot = tc.snapshot(hostID)
			}
			if _, err := f.runs.CreateRun(f.ctx, runID, hostID, runID, "patch_all", nil, nil, nil, false, at, nil, nil, snapshot, &store.CreateRunOpts{}); err != nil {
				t.Fatal(err)
			}
			if tc.approve {
				exec(`UPDATE patch_runs SET approved_by_user_id = 'u' WHERE id = $1`, runID)
			}
			if !tc.automatic {
				exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ($1, '{"version":1,"schedule":{"trigger":"manual"}}')`, hostID)
			}
			f.process(hostID, runID)
			st, msg := f.status(runID)
			if st != tc.want || (st == "cancelled") != (msg == store.ManualTriggerMessage) {
				t.Errorf("run %s %q, want %s", st, msg, tc.want)
			}
		})
	}
}
