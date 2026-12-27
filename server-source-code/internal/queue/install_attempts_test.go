package queue

import (
	"testing"
	"time"

	"github.com/hibiken/asynq"
)

func TestAnInstallWaitsForItsAgentAndThenGivesUp(t *testing.T) {
	for name, c := range map[string]struct {
		connect bool
		lost    bool
		status  string
		attempt int
	}{
		"connects before the second try": {connect: true, status: "active", attempt: 2},
		"never connects":                 {status: "failed", attempt: 3},
		"its task is lost":               {lost: true, status: "failed", attempt: 1},
	} {
		t.Run(name, func(t *testing.T) {
			f := newDeadlineFixture(t)
			hostID, _ := f.run(nil, nil)
			mr, client, inspector := newMiniredisClient(t)
			srv := asynq.NewServer(asynq.RedisClientOpt{Addr: mr.Addr()}, asynq.Config{Concurrency: 1, LogLevel: asynq.FatalLevel, Queues: map[string]int{QueueCompliance: 1},
				DelayedTaskCheckInterval: 100 * time.Millisecond, RetryDelayFunc: func(int, error, *asynq.Task) time.Duration { return time.Second }})
			if err := srv.Start(NewInstallComplianceToolsHandler(f.reg, f.d, nil, nil, nil, discardLog())); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(srv.Shutdown)
			task, err := NewInstallComplianceToolsTask(hostID, hostID, "")
			if err != nil {
				t.Fatal(err)
			}
			info, err := client.Enqueue(task)
			if err != nil {
				t.Fatal(err)
			}
			var status string
			var attempt int
			row := func(want string) func() bool {
				return func() bool {
					_ = f.d.RawQueryRow(f.ctx, `SELECT status, attempt_number FROM job_history WHERE job_id = $1`, info.ID).Scan(&status, &attempt)
					return status == want
				}
			}
			waitFor(t, "the first try", row("delayed"))
			if c.connect {
				connectAgent(t, f.reg, hostID)
			}
			if c.lost {
				waitFor(t, "the task to go", func() bool { return inspector.DeleteTask(QueueCompliance, info.ID) == nil })
				if _, err := f.d.Exec(f.ctx, `UPDATE job_history SET status = 'delayed', updated_at = NOW() - interval '21 minutes' WHERE job_id = $1`, info.ID); err != nil {
					t.Fatal(err)
				}
				if err := NewComplianceScanCleanupHandler(f.d, nil, discardLog()).ProcessTask(f.ctx, asynq.NewTask(TypeComplianceScanCleanup, nil)); err != nil {
					t.Fatal(err)
				}
			}
			waitFor(t, "the row to be "+c.status, row(c.status))
			if attempt != c.attempt {
				t.Errorf("attempt %d, want %d", attempt, c.attempt)
			}
		})
	}
}
