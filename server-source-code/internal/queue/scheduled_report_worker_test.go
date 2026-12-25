package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

type reportHooks struct {
	mu    sync.Mutex
	hits  []string
	delay time.Duration
}

func (h *reportHooks) ServeHTTP(_ http.ResponseWriter, r *http.Request) {
	_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 1<<20))
	h.mu.Lock()
	h.hits = append(h.hits, strings.TrimPrefix(r.URL.Path, "/"))
	h.mu.Unlock()
	select {
	case <-time.After(h.delay):
	case <-r.Context().Done():
	}
}

func reportFixture(t *testing.T, hooks *reportHooks, destinations int, ids func(all []string) []string) *database.DB {
	t.Helper()
	srv := httptest.NewServer(hooks)
	t.Cleanup(srv.Close)
	prev := outboundClient
	outboundClient = func(d time.Duration) *http.Client { return &http.Client{Timeout: d} }
	t.Cleanup(func() { outboundClient = prev })

	d := pgtest.OpenEmpty(t)
	ctx := context.Background()
	var all []string
	for i := range destinations {
		id := fmt.Sprintf("dest-%02d", i)
		all = append(all, id)
		if _, err := d.Exec(ctx, `INSERT INTO notification_destinations (id, channel_type, display_name, config_encrypted, enabled, created_at, updated_at)
			VALUES ($1, 'webhook', $1, $2, true, now(), now())`, id, `{"url":"`+srv.URL+"/"+id+`"}`); err != nil {
			t.Fatal(err)
		}
	}
	list, _ := json.Marshal(ids(all))
	if _, err := d.Exec(ctx, `INSERT INTO scheduled_reports (id, name, cron_expr, enabled, definition, destination_ids, timezone) VALUES ('rep', 'Weekly', '0 8 * * *', true, '{}', $1, 'UTC')`, list); err != nil {
		t.Fatal(err)
	}
	return d
}

func runReport(t *testing.T, h *ScheduledReportRunHandler) {
	t.Helper()
	task, err := NewScheduledReportRunTask(ScheduledReportRunPayload{ReportID: "rep"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := h.ProcessTask(context.Background(), task); err != nil {
		t.Fatal(err)
	}
}

func lastReportRun(t *testing.T, d *database.DB) (status, note string) {
	t.Helper()
	if err := d.RawQueryRow(context.Background(), `SELECT status, COALESCE(error_message, '') FROM scheduled_report_runs WHERE scheduled_report_id = 'rep'`).Scan(&status, &note); err != nil {
		t.Fatal(err)
	}
	return status, note
}

func discardLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestScheduledReportGoesToEachDestinationOnce(t *testing.T) {
	hooks := &reportHooks{}
	d := reportFixture(t, hooks, 2, func(all []string) []string {
		return append(slices.Repeat([]string{all[1]}, 10), " "+all[1], "", "gone", all[0])
	})
	runReport(t, NewScheduledReportRunHandler(d, nil, nil, nil, discardLog()))
	if !slices.Equal(hooks.hits, []string{"dest-01", "dest-00"}) {
		t.Errorf("sent to %v, want each destination once", hooks.hits)
	}
	if status, note := lastReportRun(t, d); status != "completed" || note != "" {
		t.Errorf("run = %q %q", status, note)
	}
}

func TestScheduledReportStopsAtTheDestinationLimit(t *testing.T) {
	hooks := &reportHooks{}
	d := reportFixture(t, hooks, 25, func(all []string) []string { return all })
	runReport(t, NewScheduledReportRunHandler(d, nil, nil, nil, discardLog()))
	if len(hooks.hits) != 20 || hooks.hits[0] != "dest-00" || hooks.hits[19] != "dest-19" {
		t.Errorf("sent to %v, want the first 20", hooks.hits)
	}
	if status, note := lastReportRun(t, d); status != "completed" || note != "sent to the first 20 of 25 destinations" {
		t.Errorf("run = %q %q", status, note)
	}
}

func TestScheduledReportStopsAtTheTimeLimitAndKeepsItsSchedule(t *testing.T) {
	hooks := &reportHooks{delay: 2 * time.Second}
	d := reportFixture(t, hooks, 5, func(all []string) []string { return all })
	_, client, inspector := newMiniredisClient(t)
	h := NewScheduledReportRunHandler(d, nil, client, nil, discardLog())
	h.workTime = 500 * time.Millisecond
	started := time.Now()
	runReport(t, h)
	if took := time.Since(started); took > 1900*time.Millisecond {
		t.Errorf("the report ran for %s, want it to stop at the limit", took)
	}
	if len(hooks.hits) != 1 {
		t.Errorf("sent to %v, want one slow destination", hooks.hits)
	}
	if status, note := lastReportRun(t, d); status != "failed" || note != "the time limit passed before 4 of 5 destinations were sent to" {
		t.Errorf("run = %q %q", status, note)
	}
	var planned bool
	if err := d.RawQueryRow(context.Background(), `SELECT next_run_at > now() FROM scheduled_reports WHERE id = 'rep'`).Scan(&planned); err != nil || !planned {
		t.Errorf("next run planned = %v (%v)", planned, err)
	}
	if next, err := inspector.ListScheduledTasks(QueueScheduledReports); err != nil || len(next) != 1 {
		t.Errorf("next runs queued = %d (%v), want 1", len(next), err)
	}
}

func TestScheduledReportTaskHasATimeLimitAndOneCopyAMinute(t *testing.T) {
	_, client, inspector := newMiniredisClient(t)
	at := time.Now().Add(time.Hour)
	for range 2 {
		if err := EnqueueScheduledReportAt(client, "rep", "ctx-a.example.com", at); err != nil {
			t.Fatalf("queueing a report that is already queued: %v", err)
		}
	}
	tasks, err := inspector.ListScheduledTasks(QueueScheduledReports)
	if err != nil || len(tasks) != 1 || tasks[0].Timeout != 5*time.Minute {
		t.Fatalf("tasks %+v (%v), want one with a five minute limit", tasks, err)
	}
	if work := NewScheduledReportRunHandler(nil, nil, nil, nil, nil).workTime; work <= 0 || work >= tasks[0].Timeout {
		t.Errorf("work time %s must end before the task's limit", work)
	}
}
