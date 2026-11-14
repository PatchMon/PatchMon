package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/gorilla/websocket"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

type stallConn struct {
	net.Conn
	writes *stallStats
	mu     sync.Mutex
	dl     time.Time
	done   chan struct{}
	ready  atomic.Bool
}

type stallStats struct {
	inFlight, peak, total atomic.Int64
}

func (c *stallConn) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	c.dl = t
	c.mu.Unlock()
	return c.Conn.SetWriteDeadline(t)
}

func (c *stallConn) Write(b []byte) (int, error) {
	if !c.ready.Load() {
		return c.Conn.Write(b)
	}
	n := c.writes.inFlight.Add(1)
	defer c.writes.inFlight.Add(-1)
	c.writes.total.Add(1)
	for p := c.writes.peak.Load(); n > p && !c.writes.peak.CompareAndSwap(p, n); p = c.writes.peak.Load() {
	}
	c.mu.Lock()
	dl := c.dl
	c.mu.Unlock()
	wait := time.After(time.Until(dl))
	if dl.IsZero() {
		wait = nil
	}
	select {
	case <-wait:
	case <-c.done:
	}
	return 0, os.ErrDeadlineExceeded
}

func stalledAgents(t *testing.T, f *applyFixture, ids []string) *stallStats {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil); err == nil {
			t.Cleanup(func() { _ = c.Close() })
		}
	}))
	t.Cleanup(srv.Close)
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	stats := &stallStats{}
	for _, id := range ids {
		var sc *stallConn
		d := websocket.Dialer{NetDialContext: func(ctx context.Context, n, a string) (net.Conn, error) {
			c, err := (&net.Dialer{}).DialContext(ctx, n, a)
			if err != nil {
				return nil, err
			}
			sc = &stallConn{Conn: c, writes: stats, done: done}
			return sc, nil
		}}
		conn, _, err := d.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
		if err != nil {
			t.Fatal(err)
		}
		sc.ready.Store(true)
		f.reg.Register("api-"+id, false, "")
		f.reg.SetConnection("api-"+id, conn)
	}
	return stats
}

func withShortApplyTimes(t *testing.T, send, bulk, task time.Duration) {
	t.Helper()
	s, b, k := applySendTimeout, bulkApplyBudget, taskApplyBudget
	applySendTimeout, bulkApplyBudget, taskApplyBudget = send, bulk, task
	t.Cleanup(func() { applySendTimeout, bulkApplyBudget, taskApplyBudget = s, b, k })
}

func applyFixtureWithRedis(t *testing.T, n int) (*applyFixture, *miniredis.Miniredis, []string) {
	t.Helper()
	d := pgtest.OpenEmpty(t)
	f := newApplyFixture(t, d, d)
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	f.ctx = hostctx.WithRedis(f.ctx, rdb)
	on := true
	var ids []string
	for i := range n {
		id := fmt.Sprintf("s%03d", i)
		f.host(id)
		f.pend(id, store.PendingConfigFields{DockerEnabled: &on})
		ids = append(ids, id)
	}
	return f, mr, ids
}

func TestBulkApplyWithStalledAgentsQueuesEachHostOnceAndCapsSends(t *testing.T) {
	withShortApplyTimes(t, 200*time.Millisecond, 500*time.Millisecond, time.Second)
	f, mr, ids := applyFixtureWithRedis(t, 60)
	stats := stalledAgents(t, f, ids)
	q := &recordingApplyQueue{}
	f.h.WithApplyQueue(q)
	b, _ := json.Marshal(map[string]any{"host_ids": ids})

	var wg sync.WaitGroup
	results := make([]BulkApplyResult, 10)
	for i := range results {
		wg.Go(func() {
			rec := f.post(f.h.BulkApplyPending, string(b))
			if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &results[i]) != nil {
				t.Errorf("request %d: %d %s", i, rec.Code, rec.Body.String())
			}
		})
	}
	wg.Wait()
	if p := stats.peak.Load(); p > maxContextSends {
		t.Errorf("at most %d sends at once in a context, saw %d", maxContextSends, p)
	}
	seen := map[string]int{}
	for _, id := range q.hosts {
		if seen[id]++; seen[id] > 1 {
			t.Errorf("host %s handed to the queue %d times", id, seen[id])
		}
	}
	if len(q.hosts) == 0 {
		t.Fatal("hosts past the budget go to the queue")
	}
	for _, r := range results {
		if r.Sent+r.Queued+r.Failed+r.Deferred+r.NothingPending != len(ids) {
			t.Errorf("every host is accounted for: %+v", r)
		}
	}
	for _, id := range q.hosts {
		if !mr.Exists(applyMarkKey(f.ctx, id)) {
			t.Errorf("queued host %s carries its mark", id)
		}
	}

	timedOut := 0
	for _, id := range ids {
		if mr.Exists(applyBackoffKey(f.ctx, id)) {
			timedOut++
		}
	}
	if timedOut == 0 || int64(timedOut) > stats.total.Load() {
		t.Errorf("every timed-out send backs its host off: %d marked, %d sends", timedOut, stats.total.Load())
	}
	before := stats.total.Load()
	f.h.WithApplyQueue(nil)
	res, _ := f.h.applyPendingFor(f.ctx, ids, bulkApplyOpts{budget: 0})
	if stats.total.Load()-before > int64(len(ids)-timedOut) {
		t.Errorf("backed-off hosts are not sent to again: %d new sends", stats.total.Load()-before)
	}
	if res.Queued < timedOut {
		t.Errorf("backed-off hosts wait for their next check-in: %+v", res)
	}
}

func TestQueuedApplyTaskStopsSendingAtItsBudget(t *testing.T) {
	withShortApplyTimes(t, 300*time.Millisecond, time.Second, 700*time.Millisecond)
	f, mr, ids := applyFixtureWithRedis(t, 80)
	stats := stalledAgents(t, f, ids)
	claimed, already := f.h.claimApplyMarks(f.ctx, ids)
	if len(claimed) != len(ids) || len(already) != 0 {
		t.Fatalf("claim %d %d", len(claimed), len(already))
	}
	start := time.Now()
	if err := f.h.RunPendingApply(f.ctx, queue.PendingApplyPayload{HostIDs: ids, JobID: "j"}); err != nil {
		t.Fatal(err)
	}
	unbounded := time.Duration(len(ids)/taskApplyWorkers) * applySendTimeout
	if el := time.Since(start); el > unbounded/2 {
		t.Errorf("the task took %v, as if it ignored its budget (%v unbounded)", el, unbounded)
	}
	maxSends := int64(taskApplyWorkers * (int(taskApplyBudget/applySendTimeout) + 2))
	if got := stats.total.Load(); got > maxSends {
		t.Errorf("hosts past the budget are not sent to: %d sends, at most %d fit in the budget", got, maxSends)
	}
	requested := f.count(`SELECT count(*) FROM host_pending_config WHERE apply_requested_at IS NOT NULL`)
	if requested != len(ids) {
		t.Errorf("every host not delivered waits for its next check-in: %d of %d", requested, len(ids))
	}
	for _, id := range ids {
		if mr.Exists(applyMarkKey(f.ctx, id)) {
			t.Fatalf("the task clears host %s's queued mark", id)
		}
	}
	if contextSendsHeld() != 0 {
		t.Errorf("send slots left held: %d", contextSendsHeld())
	}
}

func TestPolicyApplyDoesNotQueueAHostTwice(t *testing.T) {
	f, mr, ids := applyFixtureWithRedis(t, 3)
	q := &recordingApplyQueue{}
	f.h.WithApplyQueue(q)
	var resp struct {
		Hosts         int `json:"hosts"`
		HostsEnqueued int `json:"hosts_enqueued"`
		Already       int `json:"hosts_already_queued"`
	}
	rec := f.post(f.h.PolicyApplyPending, "", "policyId", "policy-default")
	if rec.Code != http.StatusAccepted || json.Unmarshal(rec.Body.Bytes(), &resp) != nil || resp.HostsEnqueued != 3 || resp.Already != 0 {
		t.Fatalf("first apply: %d %s", rec.Code, rec.Body.String())
	}
	rec = f.post(f.h.PolicyApplyPending, "", "policyId", "policy-default")
	if json.Unmarshal(rec.Body.Bytes(), &resp) != nil || resp.Hosts != 3 || resp.HostsEnqueued != 0 || resp.Already != 3 || len(q.hosts) != 3 {
		t.Fatalf("a second apply leaves queued hosts alone: %d %s, queued %v", rec.Code, rec.Body.String(), q.hosts)
	}
	mr.Del(applyMarkKey(f.ctx, ids[0]))
	rec = f.post(f.h.PolicyApplyPending, "", "policyId", "policy-default")
	if json.Unmarshal(rec.Body.Bytes(), &resp) != nil || resp.HostsEnqueued != 1 || resp.Already != 2 {
		t.Errorf("a host whose task took it is queued again: %s", rec.Body.String())
	}
}

func TestSendSlotsBoundPerContext(t *testing.T) {
	h := &HostsHandler{}
	a := hostctx.WithEntry(context.Background(), &hostctx.Entry{Host: "a.example"})
	b := hostctx.WithEntry(context.Background(), &hostctx.Entry{Host: "b.example"})
	var held []func()
	for range maxContextSends {
		release, ok := h.acquireSendSlot(a, time.Time{})
		if !ok {
			t.Fatal("slot refused under the cap")
		}
		held = append(held, release)
	}
	if _, ok := h.acquireSendSlot(a, time.Now().Add(50*time.Millisecond)); ok {
		t.Error("a ninth send in one context waits")
	}
	if release, ok := h.acquireSendSlot(b, time.Now().Add(50*time.Millisecond)); !ok {
		t.Error("another context has its own slots")
	} else {
		release()
	}
	for _, r := range held {
		r()
	}
	if contextSendsHeld() != 0 {
		t.Errorf("entries left: %d", contextSendsHeld())
	}
}

func TestBulkScheduledRebootStaggersEachHostWithinThirtyDays(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	mr := miniredis.RunT(t)
	client := asynq.NewClient(asynq.RedisClientOpt{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	ctx := hostctx.WithDB(context.Background(), d)
	t.Setenv("REBOOTS_ENABLED", "true")
	h := NewHostRebootsHandler(store.NewHostRebootsStore(d), store.NewHostsStore(d), client, nil, slog.Default()).WithAgents(&fakeRebootAgents{connected: true})
	var ids []string
	for range 3 {
		ids = append(ids, `"`+newAgentHost(t, d)+`"`)
	}
	post := func(at time.Time, stagger int) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		body := fmt.Sprintf(`{"host_ids":[%s],"scheduled_at":"%s","stagger_seconds":%d}`, strings.Join(ids, ","), at.UTC().Format(time.RFC3339), stagger)
		h.BulkReboot(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)).WithContext(ctx))
		return rec
	}
	if rec := post(time.Now().Add(30*24*time.Hour-time.Hour), 3600); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "scheduled_at_too_far") {
		t.Fatalf("the last staggered reboot past 30 days is refused: %d %s", rec.Code, rec.Body.String())
	}
	at := time.Now().Add(2 * time.Hour).Truncate(time.Second)
	if rec := post(at, 600); rec.Code != http.StatusOK || strings.Count(rec.Body.String(), "reboot_id") != 3 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	rows, err := d.Raw(context.Background(), `SELECT scheduled_at FROM host_reboots ORDER BY scheduled_at`)
	if err != nil {
		t.Fatal(err)
	}
	var got []time.Time
	for rows.Next() {
		var ts time.Time
		if err := rows.Scan(&ts); err != nil {
			t.Fatal(err)
		}
		got = append(got, ts)
	}
	if len(got) != 3 {
		t.Fatalf("rows %v", got)
	}
	for i, ts := range got {
		if want := at.Add(time.Duration(i*600) * time.Second); !ts.Equal(want) {
			t.Errorf("reboot %d scheduled_at %s, want %s", i, ts.UTC(), want.UTC())
		}
	}
}

type failingChunkQueue struct {
	mu    sync.Mutex
	calls int
	hosts []string
}

func (q *failingChunkQueue) EnqueueContext(_ context.Context, t *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.calls++; q.calls > 1 {
		return nil, fmt.Errorf("queue down")
	}
	var p queue.PendingApplyPayload
	_ = json.Unmarshal(t.Payload(), &p)
	q.hosts = append(q.hosts, p.HostIDs...)
	return &asynq.TaskInfo{}, nil
}

func TestBulkApplyCountsOnlyTheUnqueuedChunkAsFailed(t *testing.T) {
	withShortApplyTimes(t, time.Second, time.Nanosecond, time.Second)
	f, mr, _ := applyFixtureWithRedis(t, 0)
	n := queue.PendingApplyChunk + 20
	if _, err := f.d.Exec(context.Background(), `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key)
		SELECT 'b'||lpad(i::TEXT, 4, '0'), 'b'||i, 'linux', '1', NOW(), 'api-b'||i, 'k'||i FROM generate_series(1,$1::INT) i`, n); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for i := 1; i <= n; i++ {
		ids = append(ids, fmt.Sprintf("b%04d", i))
	}
	q := &failingChunkQueue{}
	f.h.WithApplyQueue(q)
	b, _ := json.Marshal(map[string]any{"host_ids": ids})
	rec := f.post(f.h.BulkApplyPending, string(b))
	var res BulkApplyResult
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &res) != nil {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if len(q.hosts) != queue.PendingApplyChunk || res.Deferred != queue.PendingApplyChunk || res.Failed != n-queue.PendingApplyChunk {
		t.Fatalf("only the chunk that failed to queue counts as failed: queued %d, %+v", len(q.hosts), res)
	}
	if len(res.HostIDs[applyFailed]) > bulkApplyListLimit || len(res.HostIDs[applyDeferred]) > bulkApplyListLimit {
		t.Errorf("host lists stay capped: %d failed, %d deferred", len(res.HostIDs[applyFailed]), len(res.HostIDs[applyDeferred]))
	}
	for _, id := range q.hosts[:3] {
		if !mr.Exists(applyMarkKey(f.ctx, id)) {
			t.Errorf("queued host %s keeps its mark", id)
		}
	}
	if mr.Exists(applyMarkKey(f.ctx, ids[n-1])) {
		t.Error("a host whose chunk was not queued loses its mark")
	}
}

func TestContextSendCapLeavesPoolConnections(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := hostctx.WithDB(context.Background(), d)
	want := max(1, min(maxContextSends, d.MaxConns()-2))
	if got := (&HostsHandler{}).sendCap(ctx); got != want {
		t.Errorf("cap %d for a pool of %d, want %d", got, d.MaxConns(), want)
	}
	if got := (&HostsHandler{}).sendCap(context.Background()); got != maxContextSends {
		t.Errorf("no database: %d", got)
	}
	if got := (&HostsHandler{db: d}).sendCap(context.Background()); got != want {
		t.Errorf("a request with no context database uses the server's pool: %d, want %d", got, want)
	}
}

func TestQueuedApplyTasksTakeAtMostTwoTurnsPerContext(t *testing.T) {
	withShortApplyTimes(t, time.Second, 1500*time.Millisecond, 6*time.Second)
	f, mr, ids := applyFixtureWithRedis(t, 500)
	stalledAgents(t, f, ids)
	q := &recordingApplyQueue{}
	f.h.WithApplyQueue(q)
	durs := make([]time.Duration, 10)
	var wg sync.WaitGroup
	for i := range durs {
		wg.Go(func() {
			s := time.Now()
			if err := f.h.RunPendingApply(f.ctx, queue.PendingApplyPayload{HostIDs: ids[i*50 : (i+1)*50], JobID: "j"}); err != nil {
				t.Error(err)
			}
			durs[i] = time.Since(s)
		})
	}
	wg.Wait()
	long := 0
	for _, d := range durs {
		if d > 500*time.Millisecond {
			long++
		}
		if d > taskApplyBudget+applySendTimeout+time.Second {
			t.Errorf("a task held its worker for %v", d)
		}
	}
	t.Logf("10 tasks x 50 stalled hosts in one context: %v", durs)
	if long > maxContextApplyTasks {
		t.Errorf("at most %d tasks of a context hold workers, %d did: %v", maxContextApplyTasks, long, durs)
	}
	if len(q.hosts) != 8*50 {
		t.Errorf("chunks without a turn wait in the queue: %d hosts re-queued", len(q.hosts))
	}
	if n, _ := mr.ZMembers(applyTasksKey(f.ctx)); len(n) != 0 {
		t.Errorf("turns are given back: %v", n)
	}

	var held []func()
	for range f.h.sendCap(f.ctx) {
		release, ok := f.h.acquireSendSlot(f.ctx, time.Time{})
		if !ok {
			t.Fatal("slot")
		}
		held = append(held, release)
	}
	t.Cleanup(func() {
		for _, r := range held {
			r()
		}
	})
	s := time.Now()
	if err := f.h.RunPendingApply(f.ctx, queue.PendingApplyPayload{HostIDs: ids[:50], JobID: "k"}); err != nil {
		t.Fatal(err)
	}
	t.Logf("with every slot taken: task held its worker %v", time.Since(s))
	if el := time.Since(s); el > taskSlotWait+time.Second {
		t.Errorf("with every slot taken the task gives up after one wait, not the budget: %v", el)
	}
}

func TestATaskWithNoTurnAfterItsWaitsLeavesHostsForCheckIn(t *testing.T) {
	f, mr, ids := applyFixtureWithRedis(t, 5)
	f.h.WithApplyQueue(&recordingApplyQueue{})
	_, _ = f.h.claimApplyMarks(f.ctx, ids)
	for i := range maxContextApplyTasks {
		if _, err := mr.ZAdd(applyTasksKey(f.ctx), float64(time.Now().Add(time.Hour).UnixMilli()), fmt.Sprint("held", i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.h.RunPendingApply(f.ctx, queue.PendingApplyPayload{HostIDs: ids, JobID: "j", Waits: maxApplyTaskWaits}); err != nil {
		t.Fatal(err)
	}
	if n := f.count(`SELECT count(*) FROM host_pending_config WHERE apply_requested_at IS NOT NULL`); n != len(ids) {
		t.Errorf("hosts wait for their next check-in: %d", n)
	}
	for _, id := range ids {
		if mr.Exists(applyMarkKey(f.ctx, id)) {
			t.Errorf("marks are cleared: %s", id)
		}
	}
}

func TestStaleMarksDoNotSwallowAnApply(t *testing.T) {
	f, _, ids := applyFixtureWithRedis(t, 20)
	_, _ = f.h.claimApplyMarks(f.ctx, ids)
	q := &recordingApplyQueue{}
	f.h.WithApplyQueue(q)
	withShortApplyTimes(t, time.Second, time.Nanosecond, time.Second)
	b, _ := json.Marshal(map[string]any{"host_ids": ids})
	rec := f.post(f.h.BulkApplyPending, string(b))
	var res BulkApplyResult
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &res) != nil {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if res.Deferred != 0 || res.Queued != len(ids) || len(q.hosts) != 0 || len(res.HostIDs[applyQueued]) != len(ids) {
		t.Errorf("hosts with a mark already are queued for their next check-in: %+v, enqueued %d", res, len(q.hosts))
	}
	if n := f.count(`SELECT count(*) FROM host_pending_config WHERE apply_requested_at IS NOT NULL`); n != len(ids) {
		t.Errorf("an Apply is recorded for each: %d", n)
	}
}

func TestApplyLimitsUseTheServerRedisWhenTheRequestHasNone(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	f := newApplyFixture(t, d, d)
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	f.h.WithDefaultRedis(rdb)
	f.ctx = context.Background()
	on := true
	f.host("x")
	f.pend("x", store.PendingConfigFields{DockerEnabled: &on})
	q := &recordingApplyQueue{}
	f.h.WithApplyQueue(q)
	withShortApplyTimes(t, time.Second, time.Nanosecond, time.Second)
	for range 2 {
		if rec := f.post(f.h.BulkApplyPending, `{"host_ids":["x"]}`); rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
	}
	if len(q.hosts) != 1 || !mr.Exists(applyMarkKey(f.ctx, "x")) {
		t.Errorf("with no Redis in the request the server's Redis dedupes: queued %v", q.hosts)
	}
	if got, want := f.h.sendCap(f.ctx), max(1, min(maxContextSends, d.MaxConns()-2)); got != want {
		t.Errorf("and the server's pool sizes the cap: %d, want %d", got, want)
	}
}

func TestConnectedAgentsGetARequestedApplyOnTheirNextCheckIn(t *testing.T) {
	f, _, _ := applyFixtureWithRedis(t, 0)
	on := true
	var ids []string
	chans := map[string]<-chan map[string]any{}
	for i := range 6 {
		id := fmt.Sprintf("ok%02d", i)
		f.host(id)
		f.pend(id, store.PendingConfigFields{DockerEnabled: &on})
		chans[id] = connectRecordingAgent(t, f.reg, "api-"+id, "")
		ids = append(ids, id)
	}
	var held []func()
	for range f.h.sendCap(f.ctx) {
		release, ok := f.h.acquireSendSlot(f.ctx, time.Time{})
		if !ok {
			t.Fatal("slot")
		}
		held = append(held, release)
	}
	withShortApplyTimes(t, time.Second, time.Second, time.Second)
	res, _ := f.h.applyPendingFor(f.ctx, ids, bulkApplyOpts{budget: taskApplyBudget, fromTask: true, workers: taskApplyWorkers})
	if res.Queued != len(ids) {
		t.Fatalf("with every slot busy the task leaves the hosts for their next check-in: %+v", res)
	}
	f.h.DeliverOnCheckin(f.ctx, ids[0], "api-"+ids[0])
	if got := received(chans[ids[0]]); len(got) != 0 {
		t.Errorf("a check-in with no free slot waits for a later one: %v", got)
	}
	for _, r := range held {
		r()
	}
	for _, id := range ids {
		f.h.DeliverOnCheckin(f.ctx, id, "api-"+id)
		got := received(chans[id])
		if len(got) != 1 || got[0]["type"] != "apply_config" {
			t.Errorf("%s gets its config on its next check-in: %v", id, got)
		}
	}
	if n := f.count(`SELECT count(*) FROM host_pending_config WHERE apply_requested_at IS NOT NULL`); n != 0 {
		t.Errorf("the requests are settled: %d left", n)
	}
	f.h.DeliverOnCheckin(f.ctx, ids[0], "api-"+ids[0])
	if got := received(chans[ids[0]]); len(got) != 0 {
		t.Errorf("nothing is sent again: %v", got)
	}
	if contextSendsHeld() != 0 {
		t.Errorf("slots left held: %d", contextSendsHeld())
	}
}

func TestPingRunsTheCheckinHook(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := hostctx.WithDB(context.Background(), d)
	hosts := store.NewHostsStore(d)
	host := newTestHost(t, hosts, "active")
	var gotHost, gotAPI string
	h := NewInstallHandler(hosts, store.NewSettingsStore(d), nil, store.NewReportStore(d), nil).
		WithCheckinHook(func(_ context.Context, hostID, apiID string) { gotHost, gotAPI = hostID, apiID })
	rec := httptest.NewRecorder()
	h.ServePing(rec, pingRequest(ctx, host))
	if rec.Code != http.StatusOK || gotHost != host.ID || gotAPI != host.ApiID {
		t.Errorf("ping %d ran the hook with %q %q", rec.Code, gotHost, gotAPI)
	}
	gotHost = ""
	bad := pingRequest(ctx, host)
	bad.Header.Set("X-API-KEY", "wrong")
	h.ServePing(httptest.NewRecorder(), bad)
	if gotHost != "" {
		t.Error("an unauthenticated ping does not run it")
	}
}

func TestApplyGoroutinesRecoverFromAPanic(t *testing.T) {
	f, mr, ids := applyFixtureWithRedis(t, 3)
	hosts := f.h.hosts
	f.h.hosts = nil
	_, _ = f.h.claimApplyMarks(f.ctx, ids)
	res, _ := f.h.applyPendingFor(f.ctx, ids, bulkApplyOpts{budget: time.Minute, fromTask: true, workers: taskApplyWorkers})
	if res.Failed != len(ids) || contextSendsHeld() != 0 || deliveryLocksHeld() != 0 {
		t.Fatalf("a worker that panics fails its host and frees its slot and lock: %+v, slots %d, locks %d", res, contextSendsHeld(), deliveryLocksHeld())
	}
	for _, k := range mr.Keys() {
		if strings.HasPrefix(k, "pending-apply:") {
			t.Errorf("mark %s left behind", k)
		}
	}

	msgs := connectRecordingAgent(t, f.reg, "api-"+ids[0], "")
	if _, err := f.h.pendingConfig.RequestApply(f.ctx, ids[0]); err != nil {
		t.Fatal(err)
	}
	f.h.DeliverOnCheckin(f.ctx, ids[0], "api-"+ids[0])
	deadline := time.Now().Add(2 * time.Second)
	for contextSendsHeld() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if contextSendsHeld() != 0 || deliveryLocksHeld() != 0 {
		t.Fatalf("a check-in delivery that panics frees its slot and lock: %d %d", contextSendsHeld(), deliveryLocksHeld())
	}
	f.h.hosts = hosts
	f.h.DeliverOnCheckin(f.ctx, ids[0], "api-"+ids[0])
	if got := received(msgs); len(got) != 1 {
		t.Errorf("the next check-in still delivers: %v", got)
	}
}

func TestCheckInsSkipTheDatabaseOnlyWhileNoHostIsWaiting(t *testing.T) {
	f, mr, ids := applyFixtureWithRedis(t, 2)
	msgs := connectRecordingAgent(t, f.reg, "api-"+ids[0], "")
	f.h.DeliverOnCheckin(f.ctx, ids[0], "api-"+ids[0])
	if !mr.Exists(noneAwaitingKey(f.ctx)) {
		t.Fatal("a check-in that finds no host waiting records it")
	}
	if got := f.h.queueForCheckIn(f.ctx, ids[0]); got != applyQueued {
		t.Fatalf("queue: %s", got)
	}
	if mr.Exists(noneAwaitingKey(f.ctx)) {
		t.Fatal("recording an Apply for the next check-in clears the marker")
	}
	f.h.DeliverOnCheckin(f.ctx, ids[0], "api-"+ids[0])
	if got := received(msgs); len(got) != 1 {
		t.Fatalf("the next check-in delivers: %v", got)
	}

	gen, _ := mr.Get(awaitingGenKey(f.ctx))
	f.h.noteAwaitingCheckIn(f.ctx)
	rdb := f.h.applyRedis(f.ctx)
	if n, err := setNoneAwaiting.Run(f.ctx, rdb, []string{awaitingGenKey(f.ctx), noneAwaitingKey(f.ctx)}, gen, 1000).Int(); err != nil || n != 0 || mr.Exists(noneAwaitingKey(f.ctx)) {
		t.Errorf("a sweep that raced a new Apply does not set the marker: %d %v", n, err)
	}

	if got := f.h.queueForCheckIn(f.ctx, ids[1]); got != applyQueued {
		t.Fatalf("queue: %s", got)
	}
	mr.FlushAll()
	other := connectRecordingAgent(t, f.reg, "api-"+ids[1], "")
	f.h.DeliverOnCheckin(f.ctx, ids[1], "api-"+ids[1])
	if got := received(other); len(got) != 1 {
		t.Errorf("with the Redis state lost a check-in still delivers: %v", got)
	}
}

func TestTheNoneAwaitingMarkerMustMatchTheGeneration(t *testing.T) {
	f, mr, ids := applyFixtureWithRedis(t, 1)
	connectRecordingAgent(t, f.reg, "api-"+ids[0], "")
	f.h.DeliverOnCheckin(f.ctx, ids[0], "api-"+ids[0])
	marker, err := mr.Get(noneAwaitingKey(f.ctx))
	if err != nil || marker != "0" || !f.h.noneAwaitingCheckIn(f.ctx) {
		t.Fatalf("the sweep stores the generation it read: %q %v", marker, err)
	}
	if ttl := mr.TTL(noneAwaitingKey(f.ctx)); ttl <= 0 || ttl > noneAwaitingTTL {
		t.Errorf("marker TTL %v", ttl)
	}
	if _, err := mr.Incr(awaitingGenKey(f.ctx), 1); err != nil {
		t.Fatal(err)
	}
	if f.h.noneAwaitingCheckIn(f.ctx) {
		t.Error("a generation bumped while the marker's delete failed sends the check-in to the database")
	}
}

func TestPendingApplyKeysUseTheServerRedis(t *testing.T) {
	f, ctxRedis, ids := applyFixtureWithRedis(t, 2)
	server := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	f.h.WithDefaultRedis(rdb)
	_, _ = f.h.claimApplyMarks(f.ctx, ids)
	f.h.noteAwaitingCheckIn(f.ctx)
	release, ok := f.h.taskTurn(f.ctx)
	if !ok {
		t.Fatal("turn")
	}
	if !server.Exists(applyMarkKey(f.ctx, ids[0])) || !server.Exists(awaitingGenKey(f.ctx)) || !server.Exists(applyTasksKey(f.ctx)) {
		t.Errorf("coordination keys are in the server's Redis: %v", server.Keys())
	}
	if keys := ctxRedis.Keys(); len(keys) != 0 {
		t.Errorf("none in the request's Redis: %v", keys)
	}
	release()
}
