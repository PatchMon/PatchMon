package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/alicebob/miniredis/v2/server"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// redisCommandsPerCheck is what one GetTaskInfo costs on miniredis, which also counts commands run inside the script.
const redisCommandsPerCheck = 4

type clearRecorder struct{ cleared []string }

func (c *clearRecorder) Exec(_ context.Context, sql string, args ...interface{}) (pgconn.CommandTag, error) {
	if strings.Contains(sql, "DELETE FROM compliance_queued_scans") && len(args) > 0 {
		c.cleared = append(c.cleared, fmt.Sprint(args[0]))
	}
	return pgconn.CommandTag{}, nil
}

func (c *clearRecorder) Query(context.Context, string, ...interface{}) (pgx.Rows, error) {
	return nil, pgx.ErrNoRows
}

func (c *clearRecorder) QueryRow(context.Context, string, ...interface{}) pgx.Row {
	return failedRow{}
}

type failedRow struct{}

func (failedRow) Scan(...any) error { return pgx.ErrNoRows }

type queuedPollFixture struct {
	mr      *miniredis.Miniredis
	h       *ComplianceHandler
	cleared *clearRecorder
	rows    []db.ListComplianceQueuedScansRow
}

func newQueuedPollFixture(t *testing.T, n int, ended ...int) *queuedPollFixture {
	t.Helper()
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client := asynq.NewClient(opt)
	inspector := asynq.NewInspector(opt)
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close() })
	rec := &clearRecorder{}
	f := &queuedPollFixture{mr: mr, cleared: rec, h: &ComplianceHandler{
		complianceStore: store.NewComplianceStore(&database.DB{Queries: db.New(rec)}),
		queueInspector:  inspector,
	}}
	skip := make(map[int]bool, len(ended))
	for _, i := range ended {
		skip[i] = true
	}
	for i := 0; i < n; i++ {
		hostID := uuid.NewString()
		f.rows = append(f.rows, db.ListComplianceQueuedScansRow{HostID: hostID, ProfileType: "all", ApiID: "api-" + hostID})
		if skip[i] {
			continue
		}
		task, err := queue.NewRunScanTask(queue.RunScanPayload{HostID: hostID, ApiID: "api-" + hostID, ProfileType: "all"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.Enqueue(task); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f *queuedPollFixture) commands(fn func()) int {
	before := f.mr.CommandCount()
	fn()
	return f.mr.CommandCount() - before
}

func TestQueuedScanPollChecksABoundedNumberOfTasks(t *testing.T) {
	for _, n := range []int{10, 500, 2000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			f := newQueuedPollFixture(t, n)
			ctx := context.Background()

			everyRow := f.commands(func() {
				for _, q := range f.rows {
					if live, err := f.h.queuedScanLive(ctx, q.HostID, q.QueuedAt); err != nil || !live {
						t.Fatalf("queued scan %s: live=%v err=%v", q.HostID, live, err)
					}
				}
			})
			var shown []db.ListComplianceQueuedScansRow
			onePoll := f.commands(func() { shown = f.h.liveQueuedScans(ctx, f.rows) })
			t.Logf("queued rows=%d: redis commands checking every row=%d, per poll=%d", n, everyRow, onePoll)

			if len(shown) != n {
				t.Fatalf("poll listed %d of %d queued scans", len(shown), n)
			}
			if limit := min(n, queuedScanChecksPerPoll) * redisCommandsPerCheck; onePoll > limit {
				t.Fatalf("poll ran %d redis commands, want at most %d", onePoll, limit)
			}
		})
	}
}

func TestQueuedScanPollReachesEveryRecordOverTime(t *testing.T) {
	const n = 3*queuedScanChecksPerPoll + 50
	ended := []int{7, queuedScanChecksPerPoll + 1, n - 1}
	f := newQueuedPollFixture(t, n, ended...)
	next := 0
	f.h.queuedScanWindowStart = func(int) int {
		start := next
		next += queuedScanChecksPerPoll
		return start
	}

	rows := f.rows
	for poll := 0; poll < 4; poll++ {
		rows = f.h.liveQueuedScans(context.Background(), rows)
	}
	if len(rows) != n-len(ended) {
		t.Fatalf("%d queued scans still listed, want %d", len(rows), n-len(ended))
	}
	if len(f.cleared.cleared) != len(ended) {
		t.Fatalf("cleared %v, want the %d records whose task ended", f.cleared.cleared, len(ended))
	}
	for _, i := range ended {
		found := false
		for _, id := range f.cleared.cleared {
			found = found || id == f.rows[i].HostID
		}
		if !found {
			t.Errorf("record %d was never cleared", i)
		}
	}
}

// failRedis fails every command from the given task lookup on and counts the lookups (each starts with one
// SISMEMBER). SetError would answer before miniredis counts anything.
func failRedis(mr *miniredis.Miniredis, fromLookup int64) *atomic.Int64 {
	var lookups atomic.Int64
	mr.Server().SetPreHook(func(c *server.Peer, cmd string, _ ...string) bool {
		seen := lookups.Load()
		if strings.EqualFold(cmd, "SISMEMBER") {
			seen = lookups.Add(1)
		}
		if seen < fromLookup {
			return false
		}
		c.WriteError("ERR redis is unavailable")
		return true
	})
	return &lookups
}

func TestQueuedScanPollStopsAtTheFirstFailedLookup(t *testing.T) {
	f := newQueuedPollFixture(t, 500)
	lookups := failRedis(f.mr, 1)

	shown := f.h.liveQueuedScans(context.Background(), f.rows)
	if got := lookups.Load(); got != 1 {
		t.Fatalf("poll made %d task lookups against a failing queue, want it to stop after the first", got)
	}
	if len(shown) != len(f.rows) {
		t.Fatalf("poll listed %d of %d queued scans; an unreachable queue must not hide them", len(shown), len(f.rows))
	}
	if len(f.cleared.cleared) != 0 {
		t.Fatalf("records cleared without a task lookup: %v", f.cleared.cleared)
	}
}

func TestQueuedScanPollStopsWhenTheRequestIsCancelled(t *testing.T) {
	f := newQueuedPollFixture(t, 50)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var shown []db.ListComplianceQueuedScansRow
	got := f.commands(func() { shown = f.h.liveQueuedScans(ctx, f.rows) })
	if got != 0 || len(shown) != len(f.rows) {
		t.Fatalf("cancelled poll ran %d redis commands and listed %d of %d", got, len(shown), len(f.rows))
	}
}

func TestRunScanTaskAbsentOnlyWhenTheLookupAnswered(t *testing.T) {
	for _, err := range []error{asynq.ErrTaskNotFound, errRunScanElsewhere, fmt.Errorf("wrapped: %w", queue.ErrNotRunScanTask)} {
		if !runScanTaskAbsent(err) {
			t.Errorf("%v must count as no task", err)
		}
	}
	for _, err := range []error{nil, errors.New("asynq: dial tcp: connection refused"), context.DeadlineExceeded} {
		if runScanTaskAbsent(err) {
			t.Errorf("%v says nothing about the task", err)
		}
	}
}

func TestPayloadHostMatches(t *testing.T) {
	cases := []struct {
		here, payload string
		multi, want   bool
	}{
		{"", "", false, true},
		{"", "a.example", false, true},
		{"a.example", "A.Example ", false, true},
		{"a.example", "b.example", false, false},
		{"a.example", "", false, false},
		{"", "", true, true},
		{"", "a.example", true, false},
		{"a.example", "a.example", true, true},
		{"a.example", "b.example", true, false},
	}
	for _, c := range cases {
		if got := payloadHostMatches(c.here, c.payload, c.multi); got != c.want {
			t.Errorf("payloadHostMatches(%q, %q, %v) = %v, want %v", c.here, c.payload, c.multi, got, c.want)
		}
	}
}

func TestCancelScanKeepsTheRecordUnlessTheTaskWasRemoved(t *testing.T) {
	for name, failFrom := range map[string]int64{"queue cannot be read": 1, "task cannot be removed": 2} {
		t.Run(name, func(t *testing.T) {
			f := newQueuedScanFixture(t)
			hostID, _ := f.host("unreachable-queue")
			if code := f.trigger(hostID, ""); code != http.StatusOK {
				t.Fatalf("trigger = %d", code)
			}
			lookups := failRedis(f.mr, failFrom)
			rec := f.call(f.h.CancelScan, http.MethodPost, "/compliance/cancel/"+hostID, "", map[string]string{"hostId": hostID})
			f.mr.Server().SetPreHook(nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("cancel = %d: %s", rec.Code, rec.Body)
			}
			if lookups.Load() != failFrom {
				t.Fatalf("test setup: %d queue calls were made, want the failure on call %d", lookups.Load(), failFrom)
			}
			if !f.taskExists(hostID) {
				t.Fatal("test setup: the task was expected to survive")
			}
			if !f.recorded(hostID) {
				t.Fatal("a scan still in the queue must stay recorded as queued")
			}
		})
	}
}
