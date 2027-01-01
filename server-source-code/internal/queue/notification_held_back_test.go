package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	goredis "github.com/redis/go-redis/v9"
)

type received struct {
	mu   sync.Mutex
	fail bool
	got  map[string][]map[string]any
}

func (r *received) at(path string, summaries bool) []map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []map[string]any
	for _, m := range r.got[path] {
		if (m["event_type"] == notifications.EventHeldBack) == summaries {
			out = append(out, m)
		}
	}
	return out
}

func (r *received) setFail(on bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fail = on
}

type heldLab struct {
	t     *testing.T
	mr    *miniredis.Miniredis
	pools *hostctx.PoolCache
	d     *database.DB
	hook  *received
	url   string

	client *asynq.Client
	tasks  *asynq.Inspector
	emit   *notifications.Emitter
	rdb    *goredis.Client
	now    time.Time
}

func newHeldLab(t *testing.T) *heldLab {
	t.Helper()
	l := &heldLab{t: t, hook: &received{got: map[string][]map[string]any{}}, now: time.Now().Add(time.Hour).Truncate(time.Minute).Add(5 * time.Second)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&m)
		l.hook.mu.Lock()
		defer l.hook.mu.Unlock()
		if l.hook.fail {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		l.hook.got[r.URL.Path] = append(l.hook.got[r.URL.Path], m)
	}))
	t.Cleanup(srv.Close)
	l.url = srv.URL
	prev := outboundClient
	outboundClient = func(_ context.Context, d time.Duration) *http.Client { return &http.Client{Timeout: d} }
	t.Cleanup(func() { outboundClient = prev })
	l.d = l.database()
	l.mr = miniredis.RunT(t)
	l.start()
	return l
}

func (l *heldLab) start() {
	opt := asynq.RedisClientOpt{Addr: l.mr.Addr()}
	l.client, l.tasks = asynq.NewClient(opt), asynq.NewInspector(opt)
	l.rdb = goredis.NewClient(&goredis.Options{Addr: l.mr.Addr()})
	client, tasks, rdb := l.client, l.tasks, l.rdb
	l.t.Cleanup(func() { _ = client.Close(); _ = tasks.Close(); _ = rdb.Close() })
	l.emit = notifications.NewEmitter(l.client, l.rdb, discardLog()).WithClock(func() time.Time { return l.now })
}

func (l *heldLab) database() *database.DB {
	d := pgtest.OpenEmpty(l.t)
	l.exec(d, `DELETE FROM notification_routes`)
	l.exec(d, `UPDATE alert_config SET is_enabled = true, alert_delay_seconds = NULL`)
	return d
}

func (l *heldLab) exec(d *database.DB, q string, args ...any) {
	l.t.Helper()
	if _, err := d.Exec(context.Background(), q, args...); err != nil {
		l.t.Fatal(err)
	}
}

func (l *heldLab) destination(d *database.DB, id, channel, config, events string) {
	l.t.Helper()
	l.exec(d, `INSERT INTO notification_destinations (id, channel_type, display_name, config_encrypted, enabled, created_at, updated_at) VALUES ($1, $2, $1, $3, true, now(), now()) ON CONFLICT DO NOTHING`, id, channel, config)
	l.exec(d, `INSERT INTO notification_routes (id, destination_id, event_types, min_severity, host_group_ids, host_ids, enabled, created_at, updated_at) VALUES ($1, $1, $2, 'informational', '[]', '[]', true, now(), now())`, id, events)
}

func (l *heldLab) webhook(id, events string) {
	l.t.Helper()
	l.destination(l.d, id, "webhook", `{"url":"`+l.url+`/`+id+`"}`, events)
}

func (l *heldLab) raise(ctx context.Context, d *database.DB, host, typ, prefix string, n int, powers ...string) {
	meta := map[string]any{}
	for _, p := range powers {
		meta[p] = true
	}
	var wg sync.WaitGroup
	turns := make(chan struct{}, 8)
	for i := range n {
		turns <- struct{}{}
		wg.Go(func() {
			defer func() { <-turns }()
			ref := fmt.Sprintf("%s-%d", prefix, i)
			l.emit.EmitEvent(ctx, d, host, notifications.Event{Type: typ, Severity: "warning", Title: typ + " " + ref, ReferenceType: "host", ReferenceID: ref, Metadata: meta})
		})
	}
	wg.Wait()
}

func (l *heldLab) handler() asynq.Handler {
	mux := asynq.NewServeMux()
	mux.Handle(notifications.TypeNotificationDeliver, NewNotificationDeliverHandler(l.d, l.pools, nil, l.rdb, discardLog()))
	mux.Handle(notifications.TypeNotificationHeldBack, NewHeldBackHandler(l.d, l.pools, nil, l.rdb, l.emit, discardLog()))
	return mux
}

// run does every queued job once and returns the errors of the summaries.
func (l *heldLab) run() []error {
	l.t.Helper()
	pending, err := l.tasks.ListPendingTasks(notifications.QueueNotifications, asynq.PageSize(1000))
	if err != nil && !errors.Is(err, asynq.ErrQueueNotFound) {
		l.t.Fatal(err)
	}
	scheduled, err := l.tasks.ListScheduledTasks(notifications.QueueNotifications, asynq.PageSize(1000))
	if err != nil && !errors.Is(err, asynq.ErrQueueNotFound) {
		l.t.Fatal(err)
	}
	var errs []error
	h := l.handler()
	for _, task := range append(pending, scheduled...) {
		if err := l.tasks.DeleteTask(notifications.QueueNotifications, task.ID); err != nil {
			l.t.Fatal(err)
		}
		err := h.ProcessTask(context.Background(), asynq.NewTask(task.Type, task.Payload))
		if task.Type == notifications.TypeNotificationHeldBack {
			errs = append(errs, err)
		}
	}
	return errs
}

func (l *heldLab) heldRows(d *database.DB, destination string) []string {
	l.t.Helper()
	var out []string
	err := d.RawQueryRow(context.Background(), `SELECT coalesce(array_agg(error_message ORDER BY created_at), '{}') FROM notification_delivery_log WHERE destination_id = $1 AND status = 'held_back' AND event_type = 'alerts_held_back'`, destination).Scan(&out)
	if err != nil {
		l.t.Fatal(err)
	}
	return out
}

func counts(summaries []map[string]any) []int {
	out := []int{}
	for _, m := range summaries {
		out = append(out, int(m["metadata"].(map[string]any)["held_back_count"].(float64)))
	}
	return out
}

func TestABurstOfCredentialsEndsInOneSummary(t *testing.T) {
	l := newHeldLab(t)
	l.webhook("hook", `["*"]`)
	l.raise(t.Context(), l.d, "", "api_credential_created", "harmless", 257)
	l.raise(t.Context(), l.d, "", "api_credential_created", "powerful", 1, "can_start_patching")
	scheduled, err := l.tasks.ListScheduledTasks(notifications.QueueNotifications)
	if err != nil || len(scheduled) != 1 {
		t.Fatalf("%d summaries queued, want one: %v", len(scheduled), err)
	}
	quietWorkers(t, l.mr.Addr(), l.handler())
	waitFor(t, "the alerts", func() bool { return len(l.hook.at("/hook", false)) == 60 })
	if n := len(l.hook.at("/hook", true)); n != 0 {
		t.Fatalf("%d summaries within the same minute", n)
	}
	if err := l.tasks.RunTask(notifications.QueueNotifications, scheduled[0].ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the summary", func() bool { return len(l.hook.at("/hook", true)) == 1 })
	waitFor(t, "an empty queue", func() bool {
		q, err := l.tasks.GetQueueInfo(notifications.QueueNotifications)
		return err == nil && q.Size == 0
	})
	s := l.hook.at("/hook", true)[0]
	if s["title"] != "198 alerts were held back, including 198 new API credentials, 1 of which can start patching or reboot hosts" || !strings.Contains(s["message"].(string), "Held back: API credential created (198).") {
		t.Errorf("%v\n%v", s["title"], s["message"])
	}
	if n := len(l.hook.at("/hook", false)); n != 60 {
		t.Errorf("%d alerts", n)
	}
	if rows := l.heldRows(l.d, "hook"); len(rows) != 1 || rows[0] != "198 alerts held back by the limit of 60 messages a minute, including 198 new API credentials, 1 of which can start patching or reboot hosts: API credential created (198)." {
		t.Errorf("log: %q", rows)
	}
	var sent int
	if err := l.d.RawQueryRow(t.Context(), `SELECT count(*) FROM notification_delivery_log WHERE status = 'sent'`).Scan(&sent); err != nil || sent != 61 {
		t.Errorf("%d sent rows, %v", sent, err)
	}
}

func TestEachDestinationHasItsOwnCount(t *testing.T) {
	l := newHeldLab(t)
	l.webhook("all", `["*"]`)
	l.webhook("logins", `["user_login"]`)
	l.destination(l.d, "internal-alerts", "internal", "", `["*"]`)
	l.raise(t.Context(), l.d, "", "user_login", "u", 70)
	l.raise(t.Context(), l.d, "", "mcp_client_added", "m", 5)
	l.run()
	if got := fmt.Sprint(counts(l.hook.at("/all", true)), counts(l.hook.at("/logins", true))); got != "[15] [10]" {
		t.Errorf("summaries %s", got)
	}
	if rows := l.heldRows(l.d, "internal-alerts"); len(rows) != 1 || rows[0] != "10 alerts held back by the limit of 60 messages a minute: User login (10)." {
		t.Errorf("internal: %q", rows)
	}
	var made int
	if err := l.d.RawQueryRow(t.Context(), `SELECT count(*) FROM alerts WHERE type = 'alerts_held_back'`).Scan(&made); err != nil || made != 0 {
		t.Errorf("%d alerts about held back alerts, %v", made, err)
	}
}

func TestEachContextHasItsOwnCount(t *testing.T) {
	l := newHeldLab(t)
	a, b := l.d, l.database()
	reg := hostctxtest.Registry(t, &hostctx.Entry{ID: "a", Host: "a.example", DatabaseURL: "db-a"}, &hostctx.Entry{ID: "b", Host: "b.example", DatabaseURL: "db-b"})
	l.pools = hostctxtest.PoolCache(reg, map[string]*database.DB{"a.example": a, "b.example": b})
	for host, d := range map[string]*database.DB{"a.example": a, "b.example": b} {
		l.destination(d, "same-id", "webhook", `{"url":"`+l.url+`/`+host+`"}`, `["*"]`)
	}
	for host, n := range map[string]int{"a.example": 63, "b.example": 67} {
		ctx, d, err := resolveDBForHost(t.Context(), host, nil, l.pools)
		if err != nil {
			t.Fatal(err)
		}
		l.raise(ctx, d, host, "user_login", "u", n)
	}
	l.run()
	if got := fmt.Sprint(counts(l.hook.at("/a.example", true)), counts(l.hook.at("/b.example", true))); got != "[3] [7]" {
		t.Errorf("summaries %s", got)
	}
	if ra, rb := l.heldRows(a, "same-id"), l.heldRows(b, "same-id"); len(ra) != 1 || len(rb) != 1 || !strings.HasPrefix(ra[0], "3 alerts") || !strings.HasPrefix(rb[0], "7 alerts") {
		t.Errorf("log: %q, %q", ra, rb)
	}
}

func TestTheSummarySurvivesARestart(t *testing.T) {
	l := newHeldLab(t)
	l.webhook("hook", `["*"]`)
	l.raise(t.Context(), l.d, "", "user_login", "u", 65)
	l.start()
	l.run()
	if got := fmt.Sprint(counts(l.hook.at("/hook", true))); got != "[5]" {
		t.Errorf("summaries %s", got)
	}
}

func TestAResentAlertIsNotReported(t *testing.T) {
	l := newHeldLab(t)
	l.webhook("hook", `["*"]`)
	l.raise(t.Context(), l.d, "", "user_login", "u", 60)
	l.raise(t.Context(), l.d, "", "host_security_updates_exceeded", "h", 3)
	l.now = l.now.Add(time.Minute)
	l.raise(t.Context(), l.d, "", "host_security_updates_exceeded", "h", 2)
	l.run()
	s := l.hook.at("/hook", true)
	if got := fmt.Sprint(counts(s)); got != "[1]" {
		t.Fatalf("summaries %s, want only the alert that did not arrive", got)
	}
	l.mr.FastForward(2 * time.Minute)
	l.now = l.now.Add(time.Minute)
	l.raise(t.Context(), l.d, "", "user_login", "v", 60)
	l.raise(t.Context(), l.d, "", "host_pending_updates_exceeded", "h", 2)
	l.now = l.now.Add(time.Minute)
	l.raise(t.Context(), l.d, "", "host_pending_updates_exceeded", "h", 2)
	l.run()
	if n := len(l.hook.at("/hook", true)); n != 1 {
		t.Errorf("%d summaries, although every alert arrived", n)
	}
	if rows := l.heldRows(l.d, "hook"); len(rows) != 1 {
		t.Errorf("log: %q", rows)
	}
}

func TestALongBurstGivesOneSummaryAMinute(t *testing.T) {
	l := newHeldLab(t)
	l.webhook("hook", `["*"]`)
	for minute := range 4 {
		l.raise(t.Context(), l.d, "", "user_login", fmt.Sprintf("m%d", minute), 100)
		if minute != 1 {
			l.run()
		}
		if minute == 0 {
			l.raise(t.Context(), l.d, "", "user_login", "late", 10)
			if errs := l.run(); len(errs) != 1 || errs[0] != nil || len(l.hook.at("/hook", true)) != 1 || len(l.summaries()) != 1 {
				t.Fatalf("a second summary in the same minute, or none to come: %v", errs)
			}
		}
		l.now = l.now.Add(time.Minute)
		l.mr.FastForward(time.Minute)
	}
	if got := fmt.Sprint(counts(l.hook.at("/hook", true))); got != "[40 90 40]" {
		t.Errorf("summaries %s, want all 170 in three", got)
	}
}

func TestDestinationsThatChangedBeforeTheSummary(t *testing.T) {
	l := newHeldLab(t)
	for _, id := range []string{"off", "gone", "unrouted"} {
		l.webhook(id, `["*"]`)
	}
	l.raise(t.Context(), l.d, "", "user_login", "u", 62)
	l.exec(l.d, `UPDATE notification_destinations SET enabled = false WHERE id = 'off'`)
	l.exec(l.d, `DELETE FROM notification_destinations WHERE id = 'gone'`)
	l.exec(l.d, `DELETE FROM notification_routes WHERE id = 'unrouted'`)
	for _, err := range l.run() {
		if err != nil {
			t.Error(err)
		}
	}
	if got := fmt.Sprint(counts(l.hook.at("/off", true)), counts(l.hook.at("/gone", true)), counts(l.hook.at("/unrouted", true))); got != "[] [] [2]" {
		t.Errorf("summaries %s", got)
	}
	if off, gone := l.heldRows(l.d, "off"), l.heldRows(l.d, "gone"); len(off) != 1 || len(gone) != 0 {
		t.Errorf("log: %q, %q", off, gone)
	}
	for _, key := range l.mr.Keys() {
		if strings.Contains(key, "notif:held:") || strings.Contains(key, "notif:heldbatch:") {
			t.Errorf("%s is left", key)
		}
	}
}

func TestADelayedAlertIsCountedApart(t *testing.T) {
	l := newHeldLab(t)
	l.webhook("hook", `["*"]`)
	l.exec(l.d, `UPDATE alert_config SET alert_delay_seconds = 300 WHERE alert_type IN ('host_down', 'user_created')`)
	l.raise(t.Context(), l.d, "", "user_login", "u", 60)
	l.raise(t.Context(), l.d, "", "host_down", "h", 3)
	l.raise(t.Context(), l.d, "", "user_created", "n", 1)
	l.run()
	s := l.hook.at("/hook", true)
	if got := fmt.Sprint(counts(s)); got != "[4]" {
		t.Fatalf("summaries %s", got)
	}
	for _, want := range []string{"Held back: User created (1).", "Also held back before their delay had passed: Host agent down (3). They may have resolved since."} {
		if !strings.Contains(s[0]["message"].(string), want) {
			t.Errorf("no %q in %s", want, s[0]["message"])
		}
	}
}

// summaries are the queued jobs that report held back alerts.
func (l *heldLab) summaries() []*asynq.TaskInfo {
	l.t.Helper()
	scheduled, err := l.tasks.ListScheduledTasks(notifications.QueueNotifications, asynq.PageSize(1000))
	if err != nil {
		l.t.Fatal(err)
	}
	return slices.DeleteFunc(scheduled, func(i *asynq.TaskInfo) bool { return i.Type != notifications.TypeNotificationHeldBack })
}

func (l *heldLab) runJob(id string) {
	l.t.Helper()
	if err := l.tasks.RunTask(notifications.QueueNotifications, id); err != nil {
		l.t.Fatal(err)
	}
}

func TestASummaryThatIsNeverDeliveredGoesIntoTheNext(t *testing.T) {
	l := newHeldLab(t)
	l.webhook("hook", `["*"]`)
	l.raise(t.Context(), l.d, "", "user_login", "u", 61)
	l.raise(t.Context(), l.d, "", "api_credential_created", "c", 1, "can_reboot_hosts")
	first := l.summaries()
	if len(first) != 1 {
		t.Fatalf("%d jobs", len(first))
	}
	quietWorkers(t, l.mr.Addr(), l.handler())
	waitFor(t, "the alerts", func() bool { return len(l.hook.at("/hook", false)) == 60 })
	l.hook.setFail(true)
	for try := range 6 {
		l.runJob(first[0].ID)
		waitFor(t, "a failed try", func() bool {
			info, err := l.tasks.GetTaskInfo(notifications.QueueNotifications, first[0].ID)
			return err == nil && (info.State == asynq.TaskStateRetry && info.Retried == try+1 || info.State == asynq.TaskStateArchived)
		})
	}
	l.hook.setFail(false)
	if jobs := l.summaries(); len(jobs) != 1 {
		t.Fatalf("%d jobs follow, want one", len(jobs))
	}
	l.now = l.now.Add(time.Minute)
	l.raise(t.Context(), l.d, "", "user_login", "v", 62)
	for _, job := range l.summaries() {
		l.runJob(job.ID)
	}
	waitFor(t, "the summary", func() bool { return len(l.hook.at("/hook", true)) == 1 })
	s := l.hook.at("/hook", true)[0]
	if s["title"] != "4 alerts were held back, including 1 new API credential, which can start patching or reboot hosts" || !strings.Contains(s["message"].(string), "From an earlier summary that could not be delivered: 2.") {
		t.Errorf("%v\n%v", s["title"], s["message"])
	}
	rows := l.heldRows(l.d, "hook")
	if len(rows) != 2 || !strings.HasPrefix(rows[0], "2 alerts") || !strings.Contains(rows[0], "1 new API credential, which") || rows[1] != "2 alerts held back by the limit of 60 messages a minute: User login (2)." {
		t.Errorf("log: %q", rows)
	}
	var failed int
	if err := l.d.RawQueryRow(t.Context(), `SELECT count(*) FROM notification_delivery_log WHERE status = 'failed' AND event_type = 'alerts_held_back'`).Scan(&failed); err != nil || failed != 6 {
		t.Errorf("%d failed tries in the log, %v", failed, err)
	}
}

func TestAnAlertThatArrivedAfterAFailedSummaryIsNotReported(t *testing.T) {
	l := newHeldLab(t)
	l.webhook("hook", `["*"]`)
	l.raise(t.Context(), l.d, "", "user_login", "u", 60)
	l.raise(t.Context(), l.d, "", "host_security_updates_exceeded", "h", 1)
	job := l.summaries()[0]
	var p notifications.HeldBackPayload
	if err := json.Unmarshal(job.Payload, &p); err != nil {
		t.Fatal(err)
	}
	quietWorkers(t, l.mr.Addr(), l.handler())
	waitFor(t, "the alerts", func() bool { return len(l.hook.at("/hook", false)) == 60 })
	l.hook.setFail(true)
	l.runJob(job.ID)
	waitFor(t, "the failed try", func() bool {
		info, err := l.tasks.GetTaskInfo(notifications.QueueNotifications, job.ID)
		return err == nil && info.State == asynq.TaskStateRetry
	})
	l.hook.setFail(false)
	l.now = l.now.Add(time.Minute)
	l.raise(t.Context(), l.d, "", "host_security_updates_exceeded", "h", 1)
	waitFor(t, "the alert", func() bool { return len(l.hook.at("/hook", false)) == 61 })
	if err := notifications.PutBackHeld(t.Context(), l.rdb, p); err != nil {
		t.Fatal(err)
	}
	if err := l.handler().ProcessTask(t.Context(), asynq.NewTask(job.Type, job.Payload)); err != nil {
		t.Fatal(err)
	}
	if n, rows := len(l.hook.at("/hook", true)), l.heldRows(l.d, "hook"); n != 0 || len(rows) != 1 {
		t.Errorf("%d summaries, log %q, want only the entry of the failed one", n, rows)
	}
}

func TestAnEmptyBatchEndsWithoutAMessage(t *testing.T) {
	for name, step := range map[string]string{"got through": "", "expired after the log entry": notifications.StepLogged, "expired during the send": notifications.StepSent} {
		t.Run(name, func(t *testing.T) {
			l := newHeldLab(t)
			l.webhook("hook", `["*"]`)
			l.raise(t.Context(), l.d, "", "user_login", "u", 60)
			l.raise(t.Context(), l.d, "", "host_security_updates_exceeded", "h", 1)
			job := l.summaries()[0]
			var p notifications.HeldBackPayload
			if err := json.Unmarshal(job.Payload, &p); err != nil {
				t.Fatal(err)
			}
			if b, _, err := notifications.TakeHeldBack(t.Context(), l.rdb, p); err != nil || b == nil {
				t.Fatal(b, err)
			}
			if step == "" {
				l.now = l.now.Add(time.Minute)
				l.raise(t.Context(), l.d, "", "host_security_updates_exceeded", "h", 1)
			} else {
				l.mr.FastForward(25 * time.Hour)
				if err := notifications.MarkHeldBack(t.Context(), l.rdb, p, step); err != nil {
					t.Fatal(err)
				}
			}
			if err := l.handler().ProcessTask(t.Context(), asynq.NewTask(job.Type, job.Payload)); err != nil {
				t.Fatal(err)
			}
			if n, rows := len(l.hook.at("/hook", true)), l.heldRows(l.d, "hook"); n != 0 || len(rows) != 0 {
				t.Errorf("%d summaries, log %q", n, rows)
			}
			for _, key := range l.mr.Keys() {
				if strings.Contains(key, "notif:held:") || strings.Contains(key, "notif:heldbatch:") {
					t.Errorf("%s is left", key)
				}
			}
		})
	}
}

func TestALaterJobTakesOverTheBatchOfADeadOne(t *testing.T) {
	l := newHeldLab(t)
	l.webhook("hook", `["*"]`)
	l.raise(t.Context(), l.d, "", "user_login", "u", 62)
	if b, _, err := notifications.TakeHeldBack(t.Context(), l.rdb, notifications.HeldBackPayload{DestinationID: "hook", Slot: 1}); err != nil || b == nil {
		t.Fatal(b, err)
	}
	l.run()
	if n := len(l.hook.at("/hook", true)); n != 0 {
		t.Fatal("a job took the batch of a living one")
	}
	l.now = l.now.Add(16 * time.Minute)
	l.mr.FastForward(16 * time.Minute)
	l.run()
	if got := fmt.Sprint(counts(l.hook.at("/hook", true))); got != "[2]" || len(l.heldRows(l.d, "hook")) != 1 {
		t.Errorf("summaries %s, log %q", got, l.heldRows(l.d, "hook"))
	}
}

type failOnce struct {
	goredis.Hook
	failed bool
}

func (*failOnce) DialHook(next goredis.DialHook) goredis.DialHook          { return next }
func (*failOnce) ProcessHook(next goredis.ProcessHook) goredis.ProcessHook { return next }
func (f *failOnce) ProcessPipelineHook(next goredis.ProcessPipelineHook) goredis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []goredis.Cmder) error {
		if !f.failed {
			f.failed = true
			return errors.New("stopped")
		}
		return next(ctx, cmds)
	}
}

func TestAStopAfterSendingDoesNotSendTwice(t *testing.T) {
	l := newHeldLab(t)
	l.webhook("hook", `["*"]`)
	l.raise(t.Context(), l.d, "", "user_login", "u", 62)
	job := l.summaries()[0]
	quietWorkers(t, l.mr.Addr(), l.handler())
	waitFor(t, "the alerts", func() bool { return len(l.hook.at("/hook", false)) == 60 })
	l.rdb.AddHook(&failOnce{})
	l.runJob(job.ID)
	waitFor(t, "the stop", func() bool {
		info, err := l.tasks.GetTaskInfo(notifications.QueueNotifications, job.ID)
		return err == nil && info.State == asynq.TaskStateRetry
	})
	l.runJob(job.ID)
	waitFor(t, "the end of the job", func() bool {
		_, err := l.tasks.GetTaskInfo(notifications.QueueNotifications, job.ID)
		return errors.Is(err, asynq.ErrTaskNotFound)
	})
	if n := len(l.hook.at("/hook", true)); n != 1 {
		t.Errorf("%d messages", n)
	}
}

func TestOneContextHasOneCountWhateverTheHost(t *testing.T) {
	l := newHeldLab(t)
	l.webhook("hook", `["*"]`)
	l.raise(t.Context(), l.d, "", "user_login", "request", 63)
	l.raise(t.Context(), l.d, "proxy.example", "patch_run_failed", "job", 64)
	if n := len(l.summaries()); n != 1 {
		t.Errorf("%d jobs", n)
	}
	l.run()
	if got := fmt.Sprint(counts(l.hook.at("/hook", true))); got != "[7]" {
		t.Errorf("summaries %s", got)
	}
}

func TestRepeatsLeaveOneJob(t *testing.T) {
	l := newHeldLab(t)
	l.webhook("hook", `["*"]`)
	l.exec(l.d, `UPDATE alert_config SET alert_delay_seconds = 300 WHERE alert_type = 'container_stopped'`)
	l.raise(t.Context(), l.d, "", "user_login", "u", 60)
	for range 300 {
		l.raise(t.Context(), l.d, "", "container_stopped", "same", 1)
	}
	if n := len(l.summaries()); n != 1 {
		t.Errorf("%d jobs", n)
	}
	l.run()
	if s := l.hook.at("/hook", true); len(s) != 1 || s[0]["title"] != "At least 1 alert was held back" {
		t.Errorf("%v", s)
	}
}

func TestAPowerfulCredentialStandsOutAboveTheCap(t *testing.T) {
	l := newHeldLab(t)
	l.webhook("hook", `["*"]`)
	l.raise(t.Context(), l.d, "", "user_login", "u", 5070)
	l.raise(t.Context(), l.d, "", "api_credential_created", "c", 1, "can_start_patching", "can_reboot_hosts")
	l.run()
	s := l.hook.at("/hook", true)
	if len(s) != 1 || s[0]["title"] != "At least 5011 alerts were held back, including 1 new API credential, which can start patching or reboot hosts" {
		t.Fatalf("%v", s)
	}
	if rows := l.heldRows(l.d, "hook"); len(rows) != 1 || !strings.Contains(rows[0], "which can start patching or reboot hosts") {
		t.Errorf("log: %q", rows)
	}
}

func TestAFailedSummaryIsTriedAgainWithTheSameCount(t *testing.T) {
	l := newHeldLab(t)
	l.webhook("hook", `["*"]`)
	l.raise(t.Context(), l.d, "", "user_login", "u", 64)
	prev := time.Now()
	l.hook.setFail(true)
	scheduled, err := l.tasks.ListScheduledTasks(notifications.QueueNotifications)
	if err != nil || len(scheduled) != 1 {
		t.Fatalf("%d, %v", len(scheduled), err)
	}
	quietWorkers(t, l.mr.Addr(), l.handler())
	if err := l.tasks.RunTask(notifications.QueueNotifications, scheduled[0].ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the failed try", func() bool {
		info, err := l.tasks.GetTaskInfo(notifications.QueueNotifications, scheduled[0].ID)
		return err == nil && info.State == asynq.TaskStateRetry && info.LastFailedAt.After(prev.Add(-time.Minute))
	})
	l.now = l.now.Add(time.Minute)
	l.hook.setFail(false)
	l.raise(t.Context(), l.d, "", "user_login", "v", 62)
	if err := l.tasks.RunTask(notifications.QueueNotifications, scheduled[0].ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the summary", func() bool { return len(l.hook.at("/hook", true)) == 1 })
	if got := fmt.Sprint(counts(l.hook.at("/hook", true))); got != "[4]" {
		t.Errorf("summaries %s", got)
	}
	if rows := l.heldRows(l.d, "hook"); len(rows) != 1 || !strings.HasPrefix(rows[0], "4 alerts") {
		t.Errorf("log: %q", rows)
	}
}

func TestTwoServersTakeTheRecordOnce(t *testing.T) {
	l := newHeldLab(t)
	l.webhook("hook", `["*"]`)
	l.raise(t.Context(), l.d, "", "user_login", "u", 90)
	var mu sync.Mutex
	total, batches := 0, map[string]bool{}
	var wg sync.WaitGroup
	for slot := range int64(20) {
		wg.Go(func() {
			b, _, err := notifications.TakeHeldBack(t.Context(), l.rdb, notifications.HeldBackPayload{DestinationID: "hook", Slot: slot})
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				t.Error(err)
			} else if b != nil {
				total += b.Summary(notifications.HeldBackPayload{}, "").Metadata["held_back_count"].(int)
				batches[b.ID] = true
			}
		})
	}
	wg.Wait()
	if total != 30 || len(batches) != 1 {
		t.Errorf("%d alerts in %d batches", total, len(batches))
	}
}

func TestTheSummaryInEveryFormat(t *testing.T) {
	l := newHeldLab(t)
	l.exec(l.d, `UPDATE settings SET server_url = 'https://pm.example'`)
	l.webhook("generic", `["*"]`)
	l.webhook("hooks/abcdefghijklmnopqrst", `["*"]`)
	l.destination(l.d, "push", "ntfy", `{"server_url":"`+l.url+`/ntfy","topic":"t"}`, `["*"]`)
	l.raise(t.Context(), l.d, "", "api_credential_created", "c", 61)
	l.raise(t.Context(), l.d, "", "api_credential_created", "strong", 1, "can_start_patching")
	l.raise(t.Context(), l.d, "", "user_login", "u", 1)
	l.run()

	const title = "3 alerts were held back, including 2 new API credentials, 1 of which can start patching or reboot hosts"
	lines := []string{"Held back: API credential created (2), User login (1).", "1 of which can start patching or reboot hosts: check that you expected each of them.", "that alert is sent or counted again."}
	check := func(name, body string) {
		t.Helper()
		for _, want := range append([]string{title}, lines...) {
			if !strings.Contains(body, want) {
				t.Errorf("%s has no %q:\n%s", name, want, body)
			}
		}
		if !strings.Contains(body, "https://pm.example/reporting?tab=log") {
			t.Errorf("%s has no link:\n%s", name, body)
		}
		t.Logf("%s:\n%s", name, body)
	}
	generic := l.hook.at("/generic", true)
	if len(generic) != 1 || generic[0]["severity"] != "warning" {
		t.Fatalf("generic: %v", generic)
	}
	check("generic", fmt.Sprint(generic[0]))
	for name, path := range map[string]string{"slack": "/hooks/abcdefghijklmnopqrst", "ntfy": "/ntfy"} {
		found := 0
		for _, m := range l.hook.at(path, false) {
			if s := fmt.Sprint(m); strings.Contains(s, "were held back") {
				found++
				check(name, s)
			}
		}
		if found != 1 {
			t.Errorf("%s: %d summaries", name, found)
		}
	}
	p := notifications.NotificationDeliverPayload{EventType: "alerts_held_back", Severity: "warning", Title: generic[0]["title"].(string), Message: generic[0]["message"].(string), Metadata: generic[0]["metadata"].(map[string]any)}
	discord, err := discordWebhookBody(p)
	if err != nil {
		t.Fatal(err)
	}
	check("discord", string(discord))
	check("email", buildEmailHTML(p))
}
