package queue

import (
	"context"
	"encoding/json"
	"errors"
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
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/hibiken/asynq"
)

type reportHooks struct {
	mu       sync.Mutex
	hits     []string
	answered int
	delay    time.Duration
}

func (h *reportHooks) ServeHTTP(_ http.ResponseWriter, r *http.Request) {
	_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 1<<20))
	h.mu.Lock()
	h.hits = append(h.hits, strings.TrimPrefix(r.URL.Path, "/"))
	h.mu.Unlock()
	select {
	case <-time.After(h.delay):
		h.mu.Lock()
		h.answered++
		h.mu.Unlock()
	case <-r.Context().Done():
	}
}

func reportFixture(t *testing.T, hooks *reportHooks, destinations int, ids func(all []string) []string) *database.DB {
	t.Helper()
	srv := httptest.NewServer(hooks)
	t.Cleanup(srv.Close)
	prev := outboundClient
	outboundClient = func(_ context.Context, d time.Duration) *http.Client { return &http.Client{Timeout: d} }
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
	if err := processReport(t, h); err != nil {
		t.Fatal(err)
	}
}

func processReport(t *testing.T, h *ScheduledReportRunHandler) error {
	t.Helper()
	task, err := NewScheduledReportRunTask(ScheduledReportRunPayload{ReportID: "rep"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return h.ProcessTask(context.Background(), task)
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
	// The first destination answers only long after the limit. A machine so slow that the limit passes before it is asked gets more time.
	for limit := 500 * time.Millisecond; ; limit *= 2 {
		hooks := &reportHooks{delay: limit + 5*time.Second}
		d := reportFixture(t, hooks, 5, func(all []string) []string { return all })
		_, client, inspector := newMiniredisClient(t)
		h := NewScheduledReportRunHandler(d, nil, client, nil, discardLog())
		h.workTime = limit
		err := processReport(t, h)
		if len(hooks.hits) == 0 && limit < 8*time.Second {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(hooks.hits, []string{"dest-00"}) || hooks.answered != 0 {
			t.Errorf("sent to %v, %d answered; want one that was cut off", hooks.hits, hooks.answered)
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
		return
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

func TestADueReportIsQueuedOnce(t *testing.T) {
	d := reportFixture(t, &reportHooks{}, 1, func(all []string) []string { return all })
	_, client, inspector := newMiniredisClient(t)
	due := time.Now().Add(-3 * time.Minute)
	if _, err := d.Exec(t.Context(), `UPDATE scheduled_reports SET next_run_at = $1`, due.UTC()); err != nil {
		t.Fatal(err)
	}
	if err := EnqueueScheduledReportAt(client, "rep", "", due); err != nil {
		t.Fatal(err)
	}
	h := NewScheduledReportsDispatchHandler(d, nil, client, inspector, discardLog())
	for _, state := range []string{"waiting", "given up"} {
		if state == "given up" {
			if err := inspector.ArchiveTask(QueueScheduledReports, scheduledReportTaskID("rep", due)); err != nil {
				t.Fatal(err)
			}
		}
		if err := h.ProcessTask(t.Context(), asynq.NewTask(TypeScheduledReportsDispatch, nil)); err != nil {
			t.Fatal(err)
		}
		if queued, err := inspector.ListPendingTasks(QueueScheduledReports); err != nil || len(queued) != 1 {
			t.Errorf("%s: %d runs queued (%v), want 1", state, len(queued), err)
		}
	}
}

func (h *reportHooks) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.hits)
}

func wantNextRun(t *testing.T, d *database.DB, inspector *asynq.Inspector) {
	t.Helper()
	var planned bool
	if err := d.RawQueryRow(context.Background(), `SELECT next_run_at > now() AND last_run_at IS NOT NULL FROM scheduled_reports WHERE id = 'rep'`).Scan(&planned); err != nil || !planned {
		t.Errorf("next run stored = %v (%v)", planned, err)
	}
	if next, err := inspector.ListScheduledTasks(QueueScheduledReports); err != nil || len(next) != 1 {
		t.Errorf("next runs queued = %d (%v), want 1", len(next), err)
	}
}

func TestAReportInterruptedWhileSendingIsNotSentAgain(t *testing.T) {
	hooks := &reportHooks{delay: 700 * time.Millisecond}
	d := reportFixture(t, hooks, 3, func(all []string) []string { return all })
	_, client, inspector := newMiniredisClient(t)
	h := NewScheduledReportRunHandler(d, nil, client, nil, discardLog())
	task, err := NewScheduledReportRunTask(ScheduledReportRunPayload{ReportID: "rep"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	first := make(chan error, 1)
	go func() { first <- h.ProcessTask(context.Background(), task) }()
	waitFor(t, "the first send", func() bool { return hooks.count() == 1 })
	var status string
	var planned bool
	if err := d.RawQueryRow(context.Background(), `SELECT status, next_run_at > now() FROM scheduled_report_runs JOIN scheduled_reports r ON r.id = scheduled_report_id`).Scan(&status, &planned); err != nil || status != "sending" || !planned {
		t.Errorf("during the first send: run %q, next run stored %v (%v)", status, planned, err)
	}
	if err := h.ProcessTask(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	if n := hooks.count(); n > 2 {
		t.Errorf("the second try sent the report too: %d sends", n)
	}
	if status, note := lastReportRun(t, d); status != "failed" || !strings.Contains(note, "server stopped") {
		t.Errorf("run = %q %q", status, note)
	}
	wantNextRun(t, d, inspector)
	if err := <-first; err != nil || hooks.count() != 3 {
		t.Errorf("first try: %v, %d sends", err, hooks.count())
	}
}

func TestAReportCanBeSentTwiceInOneMinute(t *testing.T) {
	hooks := &reportHooks{}
	d := reportFixture(t, hooks, 1, func(all []string) []string { return all })
	h := NewScheduledReportRunHandler(d, nil, nil, nil, discardLog())
	runReport(t, h)
	runReport(t, h)
	if n := hooks.count(); n != 2 {
		t.Errorf("%d sends, want 2", n)
	}
}

func TestEveryEndOfAReportQueuesTheNextRun(t *testing.T) {
	for name, c := range map[string]struct {
		change       string
		destinations int
		wantErr      error
		note         string
	}{
		"no destination":          {`SELECT 1`, 0, nil, noReportDestinations},
		"only a disabled one":     {`UPDATE notification_destinations SET enabled = false`, 1, nil, noReportDestinations},
		"nobody accepts it":       {`UPDATE notification_destinations SET config_encrypted = '{"url":""}'`, 2, nil, "2 of 2 destinations did not accept it"},
		"cannot be built":         {`DO $$ BEGIN UPDATE scheduled_reports SET definition = '{"host_group_ids":["g"]}'; ALTER TABLE host_group_memberships RENAME TO gone; END $$`, 1, errAny, reportNotBuilt},
		"more than 10 MB is made": {`INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, created_at, updated_at) SELECT 'h'||i, repeat('x', 100000), 'Ubuntu', '24.04', 'active', 'h'||i, 'h'||i, NOW(), NOW() FROM generate_series(1, 200) i`, 1, asynq.SkipRetry, notifications.ErrReportTooLarge.Error()},
	} {
		t.Run(name, func(t *testing.T) {
			d := reportFixture(t, &reportHooks{}, c.destinations, func(all []string) []string { return all })
			for _, q := range []string{`UPDATE scheduled_reports SET next_run_at = now() - interval '1 day', definition = '{"sections":["hosts_offline"],"limits":{"top_hosts":500}}'`, c.change} {
				if _, err := d.Exec(context.Background(), q); err != nil {
					t.Fatal(err)
				}
			}
			_, client, inspector := newMiniredisClient(t)
			task, err := NewScheduledReportRunTask(ScheduledReportRunPayload{ReportID: "rep"}, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			err = NewScheduledReportRunHandler(d, nil, client, nil, discardLog()).ProcessTask(context.Background(), task)
			if (err == nil) != (c.wantErr == nil) || (c.wantErr != nil && c.wantErr != errAny && !errors.Is(err, c.wantErr)) {
				t.Errorf("got %v, want %v", err, c.wantErr)
			}
			if status, note := lastReportRun(t, d); status != "failed" || (c.note != "" && note != c.note) {
				t.Errorf("run = %q %q", status, note)
			}
			wantNextRun(t, d, inspector)
		})
	}
}

var errAny = errors.New("any error")
