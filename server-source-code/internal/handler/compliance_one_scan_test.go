package handler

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
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

type scanLab struct {
	*queuedScanFixture
	status      *store.IntegrationStatusStore
	host, apiID string
	agent       <-chan map[string]any
	// agents and agentDB belong to the server that the agent connects to.
	agents  *agentregistry.Registry
	agentDB *database.DB
	confirm noConfirm
}

// newScanLab has a host with a connected agent, and the worker that hands scans to agents.
func newScanLab(t *testing.T) *scanLab {
	t.Helper()
	return newScanLabWithClock(t, 0)
}

// newScanLabWithClock is newScanLab on a server whose clock is ahead of the others.
func newScanLabWithClock(t *testing.T, ahead time.Duration) *scanLab {
	t.Helper()
	l := &scanLab{queuedScanFixture: newQueuedScanFixture(t)}
	rdb := redis.NewClient(&redis.Options{Addr: l.mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	l.status = store.NewIntegrationStatusStore(&hostctx.RedisResolver{Default: rdb})
	l.h.integrationStatus = l.status
	l.agents, l.agentDB = l.h.registry, l.d
	if ahead != 0 {
		d, err := l.d.Derive(t.Context(), func(c *pgxpool.Config) {
			c.AfterConnect = func(_ context.Context, conn *pgx.Conn) error {
				conn.TypeMap().RegisterType(&pgtype.Type{Name: "timestamp", OID: pgtype.TimestampOID, Codec: aheadCodec{&pgtype.TimestampCodec{}, ahead}})
				return nil
			}
		}, func() {})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		l.d, l.h.complianceStore, l.h.hostsStore = d, store.NewComplianceStore(d), store.NewHostsStore(d)
	}
	l.host, l.apiID = l.queuedScanFixture.host("scanned")
	if _, err := l.d.Exec(t.Context(), `UPDATE hosts SET compliance_openscap_enabled = true, compliance_scanner_status = '{"status":"ready","openscap":{"available":true}}' WHERE id = $1`, l.host); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := l.d.Exec(context.Background(), `DELETE FROM hosts WHERE id = $1`, l.host); err != nil {
			t.Error(err)
		}
	})
	l.agent = connectRecordingAgent(t, l.h.registry, l.apiID, "")
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := asynq.NewServer(asynq.RedisClientOpt{Addr: l.mr.Addr()}, asynq.Config{Concurrency: 1, Queues: map[string]int{queue.QueueCompliance: 1}, LogLevel: asynq.FatalLevel, TaskCheckInterval: 50 * time.Millisecond})
	mux := asynq.NewServeMux()
	mux.Handle(queue.TypeRunScan, queue.NewRunScanHandler(l.h.registry, l.d, nil, l.h.complianceStore, l.status, log))
	if err := srv.Start(mux); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Shutdown)
	return l
}

// aheadCodec writes every time that the server itself takes as its clock shows it.
type aheadCodec struct {
	*pgtype.TimestampCodec
	by time.Duration
}

func (c aheadCodec) PlanEncode(m *pgtype.Map, oid uint32, format int16, value any) pgtype.EncodePlan {
	plan := c.TimestampCodec.PlanEncode(m, oid, format, value)
	if plan == nil {
		return nil
	}
	return aheadPlan{plan, c.by}
}

type aheadPlan struct {
	pgtype.EncodePlan
	by time.Duration
}

func (p aheadPlan) Encode(value any, buf []byte) ([]byte, error) {
	if v, ok := value.(pgtype.TimestampValuer); ok {
		ts, err := v.TimestampValue()
		if err != nil {
			return nil, err
		}
		ts.Time = ts.Time.Add(p.by)
		value = ts
	}
	return p.EncodePlan.Encode(value, buf)
}

// beforeForward runs its function once, when the server is about to hand a message to the server that has the agent.
type beforeForward struct{ run atomic.Pointer[func()] }

func (h *beforeForward) DialHook(next redis.DialHook) redis.DialHook { return next }

func (h *beforeForward) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}

func (h *beforeForward) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if args := cmd.Args(); len(args) > 1 && args[0] == "publish" && args[1] == "agent:pod:server-b" {
			if run := h.run.Swap(nil); run != nil {
				(*run)()
			}
		}
		return next(ctx, cmd)
	}
}

// noConfirm makes a server keep quiet about the messages it wrote, as one before 2.2.0 does.
type noConfirm struct{ silent atomic.Bool }

func (h *noConfirm) DialHook(next redis.DialHook) redis.DialHook { return next }

func (h *noConfirm) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		if h.silent.Load() && slices.ContainsFunc(cmds, confirms) {
			return nil
		}
		return next(ctx, cmds)
	}
}

func (h *noConfirm) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if h.silent.Load() && confirms(cmd) {
			return nil
		}
		return next(ctx, cmd)
	}
}

func confirms(cmd redis.Cmder) bool {
	return len(cmd.Args()) > 1 && strings.HasPrefix(fmt.Sprint(cmd.Args()[1]), "agent:ack:")
}

// newTwoServerScanLab has its web page and worker on server A and the agent on server B.
func newTwoServerScanLab(t *testing.T, ahead time.Duration) (*scanLab, *beforeForward) {
	t.Helper()
	l, hook := newScanLabWithClock(t, ahead), &beforeForward{}
	l.h.registry.Unregister(l.apiID)
	l.agents, l.agentDB = agentregistry.New(), pgtest.Open(t)
	for pod, r := range map[string]*agentregistry.Registry{"server-a": l.h.registry, "server-b": l.agents} {
		rdb := redis.NewClient(&redis.Options{Addr: l.mr.Addr()})
		t.Cleanup(func() { _ = rdb.Close() })
		if pod == "server-a" {
			rdb.AddHook(hook)
		} else {
			rdb.AddHook(&l.confirm)
		}
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		if err := r.EnableDistributed(ctx, rdb, pod); err != nil {
			t.Fatal(err)
		}
	}
	for end := time.Now().Add(5 * time.Second); l.mr.PubSubNumSub("agent:pod:server-b")["agent:pod:server-b"] == 0 || l.mr.PubSubNumSub("agent:pod:server-a")["agent:pod:server-a"] == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the servers do not listen")
		}
	}
	return l, hook
}

// reaches waits until server A knows that server B has the agent.
func (l *scanLab) reaches() {
	l.t.Helper()
	for end := time.Now().Add(5 * time.Second); !l.h.registry.IsConnected(l.apiID); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			l.t.Fatal("server A does not know the agent")
		}
	}
}

func (l *scanLab) as(credential string, fn http.HandlerFunc, body string) *httptest.ResponseRecorder {
	l.t.Helper()
	ctx := hostctx.WithDB(context.Background(), l.d)
	if credential != "" {
		ctx = apiscope.WithCredential(ctx, apiscope.Credential{ID: "id-" + credential, Name: credential})
	}
	rc := chi.NewRouteContext()
	rc.URLParams.Add("hostId", l.host)
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)).WithContext(context.WithValue(ctx, chi.RouteCtxKey, rc))
	rec := httptest.NewRecorder()
	fn(rec, req)
	return rec
}

// scanning waits until the agent has the scan and the queue has forgotten it.
func (l *scanLab) scanning() {
	l.t.Helper()
	for {
		msg, ok := agentReceived(l.agent, 5*time.Second)
		if !ok {
			l.t.Fatal("the agent was not asked to scan")
		}
		if msg == "compliance_scan" {
			break
		}
	}
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if _, _, err := queue.GetRunScanTask(l.inspector, l.host); err != nil {
			return
		}
	}
	l.t.Fatal("the task did not end")
}

func (l *scanLab) scans() string {
	l.t.Helper()
	var s string
	if err := l.d.RawQueryRow(l.t.Context(), `SELECT COALESCE(string_agg(status || ':' || COALESCE(api_credential_name, '-'), ' ' ORDER BY status, started_at), '') FROM compliance_scans WHERE host_id = $1`, l.host).Scan(&s); err != nil {
		l.t.Fatal(err)
	}
	return s
}

func (l *scanLab) profile() string {
	l.t.Helper()
	p, err := l.h.complianceStore.GetOrCreateProfile(hostctx.WithDB(l.t.Context(), l.d), "OpenSCAP Scan", store.BenchmarkOpenSCAP)
	if err != nil {
		l.t.Fatal(err)
	}
	return p.ID
}

func (l *scanLab) result(kind string, took time.Duration) {
	l.t.Helper()
	end := time.Now()
	start := end.Add(-took)
	if _, err := store.NewComplianceStore(l.agentDB).SubmitScan(hostctx.WithDB(l.t.Context(), l.agentDB), l.host, kind, true, true,
		[]store.SubmittedScan{{ProfileName: "CIS", ProfileType: "openscap", StartedAt: &start, CompletedAt: &end}}); err != nil {
		l.t.Fatal(err)
	}
}

func TestAHostRunsOneScanAtATime(t *testing.T) {
	l := newScanLab(t)
	if rec := l.as("first", l.h.TriggerScan, `{}`); rec.Code != http.StatusOK {
		t.Fatalf("the first scan: %d %s", rec.Code, rec.Body)
	}
	l.scanning()
	for _, who := range []string{"second", ""} {
		if rec := l.as(who, l.h.TriggerScan, `{}`); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "A scan is already queued or running on this host") {
			t.Errorf("%q while the agent scans: %d %s", who, rec.Code, rec.Body)
		}
	}
	if rec := l.as("", l.h.TriggerBulkScan, `{"hostIds":["`+l.host+`"]}`); !strings.Contains(rec.Body.String(), `"enqueued":0`) || !strings.Contains(rec.Body.String(), "already queued or running") {
		t.Errorf("a bulk scan while the agent scans: %d %s", rec.Code, rec.Body)
	}
	l.result(store.ScanOnDemand, 0)
	if got := l.scans(); got != "completed:first" {
		t.Errorf("after the result: %s", got)
	}
}

func TestOneOfManyScanRequestsWins(t *testing.T) {
	l := newScanLab(t)
	for round := range 5 {
		if _, err := l.d.Exec(t.Context(), `DELETE FROM compliance_scans WHERE host_id = $1`, l.host); err != nil {
			t.Fatal(err)
		}
		codes := make(chan int, 20)
		for range cap(codes) {
			go func() { codes <- l.as("robot", l.h.TriggerScan, `{}`).Code }()
		}
		got := map[int]int{}
		for range cap(codes) {
			got[<-codes]++
		}
		if got[http.StatusOK] != 1 || got[http.StatusConflict] != cap(codes)-1 {
			t.Errorf("round %d: %v", round, got)
		}
		l.scanning()
	}
}

func TestARefusedScanLeavesTheCancelAlone(t *testing.T) {
	l := newScanLab(t)
	l.as("robot", l.h.TriggerScan, `{}`)
	l.scanning()
	ctx := hostctx.WithDB(t.Context(), l.d)
	if err := l.status.SetComplianceScanCancel(ctx, l.host, "under way"); err != nil {
		t.Fatal(err)
	}
	if rec := l.as("", l.h.TriggerScan, `{}`); rec.Code != http.StatusConflict || !l.status.IsComplianceScanCancelled(ctx, l.host) {
		t.Errorf("a refused scan: %d, cancel still there %v", rec.Code, l.status.IsComplianceScanCancelled(ctx, l.host))
	}
	if rec := l.as("", l.h.TriggerBulkScan, `{"hostIds":["`+l.host+`"]}`); !l.status.IsComplianceScanCancelled(ctx, l.host) {
		t.Errorf("a refused bulk scan cleared the cancel: %s", rec.Body)
	}
	if rec := l.as("", l.h.CancelScan, ``); rec.Code != http.StatusOK {
		t.Fatalf("cancel: %d %s", rec.Code, rec.Body)
	}
	if rec := l.as("", l.h.TriggerScan, `{}`); rec.Code != http.StatusOK || l.status.IsComplianceScanCancelled(ctx, l.host) {
		t.Errorf("a scan after the cancel: %d %s", rec.Code, rec.Body)
	}
}

func TestACancelledScanSaysWhoStoppedIt(t *testing.T) {
	l := newScanLab(t)
	for who, want := range map[string]string{"robot": `Stopped by API credential "robot"`, "": "Scan cancelled by user"} {
		if _, err := l.d.Exec(t.Context(), `DELETE FROM compliance_scans WHERE host_id = $1`, l.host); err != nil {
			t.Fatal(err)
		}
		l.as("", l.h.TriggerScan, `{}`)
		l.scanning()
		l.as(who, l.h.CancelScan, ``)
		var got string
		if err := l.d.RawQueryRow(t.Context(), `SELECT error_message FROM compliance_scans WHERE host_id = $1 AND status = 'cancelled'`, l.host).Scan(&got); err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", who, got, err, want)
		}
		if got := l.status.ComplianceScanCancelMessage(hostctx.WithDB(t.Context(), l.d), l.host); got != want {
			t.Errorf("the cancel flag of %q says %q", who, got)
		}
	}
}

func TestAScanWithoutAnAnswerBlocksForLongerThanAScanTakes(t *testing.T) {
	l := newScanLab(t)
	l.as("dead", l.h.TriggerScan, `{}`)
	l.scanning()
	age := func(by string) {
		if _, err := l.d.Exec(t.Context(), `UPDATE compliance_scans SET started_at = (NOW() AT TIME ZONE 'UTC') - $2::text::interval WHERE host_id = $1`, l.host, by); err != nil {
			t.Fatal(err)
		}
	}
	age("44 minutes")
	if rec := l.as("", l.h.TriggerScan, `{}`); rec.Code != http.StatusConflict {
		t.Errorf("before 45 minutes: %d %s", rec.Code, rec.Body)
	}
	age("46 minutes")
	if rec := l.as("", l.h.TriggerScan, `{}`); rec.Code != http.StatusOK {
		t.Errorf("after 45 minutes: %d %s", rec.Code, rec.Body)
	}
}

func TestAScanKeepsItsOwnCredential(t *testing.T) {
	l := newScanLab(t)
	l.as("first", l.h.TriggerScan, `{}`)
	l.scanning()
	l.result("scheduled", time.Minute)
	if got := l.scans(); got != "completed:- running:first" {
		t.Errorf("a scan of the agent's schedule next to it: %s", got)
	}
	l.as("", l.h.TriggerScan, `{}`)
	l.result(store.ScanOnDemand, 0)
	if got := l.scans(); got != "completed:first" {
		t.Errorf("after the scan itself: %s", got)
	}

	l.as("first", l.h.TriggerScan, `{}`)
	l.scanning()
	l.as("", l.h.CancelScan, ``)
	if rec := l.as("second", l.h.TriggerScan, `{}`); rec.Code != http.StatusOK {
		t.Fatalf("a scan after the cancel: %d %s", rec.Code, rec.Body)
	}
	l.scanning()
	l.result(store.ScanOnDemand, time.Minute)
	if got := l.scans(); got != "cancelled:first completed:- running:second" {
		t.Errorf("late results of the cancelled scan: %s", got)
	}
	l.result(store.ScanOnDemand, 0)
	if got := l.scans(); got != "cancelled:first completed:second" {
		t.Errorf("the results of the second scan: %s", got)
	}
}

func TestANewScanReplacesOneWithoutAnAnswer(t *testing.T) {
	l := newScanLab(t)
	l.as("dead", l.h.TriggerScan, `{}`)
	l.scanning()
	if _, err := l.d.Exec(t.Context(), `UPDATE compliance_scans SET started_at = started_at - INTERVAL '46 minutes' WHERE host_id = $1`, l.host); err != nil {
		t.Fatal(err)
	}
	if rec := l.as("fresh", l.h.TriggerScan, `{}`); rec.Code != http.StatusOK {
		t.Fatalf("a scan after 45 minutes: %d %s", rec.Code, rec.Body)
	}
	l.scanning()
	if got := l.scans(); got != "failed:dead running:fresh" {
		t.Errorf("while the new scan runs: %s", got)
	}
	var message string
	if err := l.d.RawQueryRow(t.Context(), `SELECT COALESCE(string_agg(error_message, ''), '') FROM compliance_scans WHERE host_id = $1 AND status = 'failed' AND completed_at IS NOT NULL`, l.host).Scan(&message); err != nil || message != "The agent sent no result within 45 minutes" {
		t.Errorf("the dead scan says %q %v", message, err)
	}
	l.result(store.ScanOnDemand, 46*time.Minute)
	if got := l.scans(); got != "completed:- failed:dead running:fresh" {
		t.Errorf("after the late result of the dead scan: %s", got)
	}
	l.result(store.ScanOnDemand, 0)
	if got := l.scans(); !strings.Contains(got, "completed:fresh") || strings.Contains(got, "running") {
		t.Errorf("after the result: %s", got)
	}
	if rec := l.as("", l.h.TriggerScan, `{}`); rec.Code != http.StatusOK {
		t.Errorf("the next scan: %d %s", rec.Code, rec.Body)
	}
}

func TestAFailedScanAfterACancelEndsItsRecord(t *testing.T) {
	ago := func(d time.Duration) *time.Time { at := time.Now().Add(-d); return &at }
	for name, scans := range map[string]func() []store.SubmittedScan{
		"no end": func() []store.SubmittedScan {
			return []store.SubmittedScan{{ProfileName: "level1_server", ProfileType: "openscap", Status: "failed", StartedAt: ago(0)}}
		},
		"no end, a slow clock": func() []store.SubmittedScan {
			return []store.SubmittedScan{{ProfileName: "level1_server", ProfileType: "openscap", Status: "failed", StartedAt: ago(20 * time.Minute)}}
		},
		"no times": func() []store.SubmittedScan {
			return []store.SubmittedScan{{ProfileName: "level1_server", ProfileType: "openscap", Status: "failed"}}
		},
		"the end of another scan, a wrong clock": func() []store.SubmittedScan {
			return []store.SubmittedScan{
				{ProfileName: "level1_server", ProfileType: "openscap", Status: "failed", StartedAt: ago(5 * time.Hour)},
				{ProfileName: "Docker Bench for Security", ProfileType: "docker-bench", StartedAt: ago(5 * time.Hour), CompletedAt: ago(5 * time.Hour)},
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := newScanLab(t)
			l.as("first", l.h.TriggerScan, `{}`)
			l.scanning()
			l.as("", l.h.CancelScan, ``)
			l.as("second", l.h.TriggerScan, `{}`)
			l.scanning()
			sent := scans()
			if _, err := l.h.complianceStore.SubmitScan(hostctx.WithDB(t.Context(), l.d), l.host, store.ScanOnDemand, true, true, sent); err != nil {
				t.Fatal(err)
			}
			if got := l.scans(); strings.Contains(got, "running") || strings.Count(got, ":second") != len(sent) {
				t.Errorf("after the second scan failed: %s", got)
			}
			if rec := l.as("", l.h.TriggerScan, `{}`); rec.Code != http.StatusOK {
				t.Errorf("the next scan: %d %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestAScanThatComesBackAfterTheServerStoppedLeavesNoRecord(t *testing.T) {
	for name, set := range map[string]string{"offline": "", "not ready": `{"components":{"openscap":"installing"}}`} {
		t.Run(name, func(t *testing.T) {
			l := newScanLab(t)
			ctx := hostctx.WithDB(t.Context(), l.d)
			if _, err := l.h.complianceStore.RecordRunningScans(ctx, l.host, []string{l.profile()}, nil, nil); err != nil {
				t.Fatal(err)
			}
			agents := l.h.registry
			if set == "" {
				agents = agentregistry.New()
			} else if _, err := l.d.Exec(ctx, `UPDATE hosts SET compliance_scanner_status = $2::text::jsonb WHERE id = $1`, l.host, set); err != nil {
				t.Fatal(err)
			}
			payload, _ := json.Marshal(queue.RunScanPayload{HostID: l.host, ApiID: l.apiID, ProfileType: "all"})
			worker := queue.NewRunScanHandler(agents, l.d, nil, l.h.complianceStore, l.status, slog.New(slog.DiscardHandler))
			_ = worker.ProcessTask(ctx, asynq.NewTask(queue.TypeRunScan, payload))
			if got := l.scans(); got != "" {
				t.Errorf("left behind: %s", got)
			}
		})
	}
}

func TestAResultOfAScannerTurnedOffEndsTheScan(t *testing.T) {
	l := newScanLab(t)
	l.as("first", l.h.TriggerScan, `{}`)
	l.scanning()
	if _, err := l.h.complianceStore.SubmitScan(hostctx.WithDB(t.Context(), l.d), l.host, store.ScanOnDemand, false, true,
		[]store.SubmittedScan{{ProfileName: "CIS", ProfileType: "openscap"}}); err != nil {
		t.Fatal(err)
	}
	if got := l.scans(); got != "" {
		t.Errorf("after the result: %s", got)
	}
	if rec := l.as("", l.h.TriggerScan, `{}`); rec.Code != http.StatusOK {
		t.Errorf("the next scan: %d %s", rec.Code, rec.Body)
	}
}

func TestTheAgentGetsAScanOnlyOnceItIsRecorded(t *testing.T) {
	l := newScanLab(t)
	ctx := hostctx.WithDB(t.Context(), l.d)
	if _, err := l.h.complianceStore.GetOrCreateProfile(ctx, "OpenSCAP Scan", "openscap"); err != nil {
		t.Fatal(err)
	}
	tx, err := l.d.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM compliance_profiles WHERE name = 'OpenSCAP Scan' FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	l.as("quick", l.h.TriggerScan, `{}`)
	if msg, ok := agentReceived(l.agent, time.Second); ok {
		t.Errorf("the agent got %v before the scan was recorded", msg)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	l.scanning()
	l.result(store.ScanOnDemand, 0)
	if got := l.scans(); got != "completed:quick" {
		t.Errorf("after the result: %s", got)
	}
}

func TestAScanThatCannotBeRecordedIsNotSent(t *testing.T) {
	l := newScanLab(t)
	exec := func(ctx context.Context, q string) {
		t.Helper()
		if _, err := l.d.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	exec(t.Context(), `CREATE FUNCTION refuse_running() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RAISE EXCEPTION ''no''; END'`)
	t.Cleanup(func() { exec(context.Background(), `DROP FUNCTION refuse_running() CASCADE`) })
	exec(t.Context(), `CREATE TRIGGER refuse_running BEFORE INSERT ON compliance_scans FOR EACH ROW WHEN (NEW.status = 'running') EXECUTE FUNCTION refuse_running()`)
	l.as("robot", l.h.TriggerScan, `{}`)
	if msg, ok := agentReceived(l.agent, time.Second); ok {
		t.Errorf("the agent got %v", msg)
	}
	info, _, err := l.h.ownRunScanTask(hostctx.WithDB(t.Context(), l.d), l.host)
	if err != nil || info.State != asynq.TaskStateRetry {
		t.Errorf("the task does not wait for a retry: %+v %v", info, err)
	}
}

func TestAScanThatTheAgentDidNotGetLeavesNoRecord(t *testing.T) {
	l := newScanLab(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = (&websocket.Upgrader{}).Upgrade(w, r, nil)
	}))
	defer srv.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	l.h.registry.SetConnection(l.apiID, conn)
	l.as("robot", l.h.TriggerScan, `{}`)
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		info, _, err := l.h.ownRunScanTask(hostctx.WithDB(t.Context(), l.d), l.host)
		if err == nil && info.State == asynq.TaskStateRetry {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("the task does not wait for a retry: %v %v", info, err)
		}
	}
	if got := l.scans(); got != "" {
		t.Errorf("after a failed send: %s", got)
	}
	if body := l.as("", l.h.GetActiveScans, ``).Body.String(); strings.Count(body, `"hostId":"`+l.host) != 1 || !strings.Contains(body, `"id":"`+queue.RunScanTaskID(l.host)+`"`) {
		t.Errorf("the page: %s", body)
	}

	if _, err := l.h.complianceStore.RecordRunningScans(hostctx.WithDB(t.Context(), l.d), l.host, []string{l.profile()}, nil, nil); err != nil {
		t.Fatal(err)
	}
	l.agent = connectRecordingAgent(t, l.h.registry, l.apiID, "")
	if err := l.inspector.RunTask(queue.QueueCompliance, queue.RunScanTaskID(l.host)); err != nil {
		t.Fatal(err)
	}
	l.scanning()
	if got := l.scans(); got != "running:robot" {
		t.Errorf("after the retry: %s", got)
	}
}

func TestWaitingScanRequestsLeaveThePoolFree(t *testing.T) {
	l := newScanLab(t)
	ctx := hostctx.WithDB(t.Context(), l.d)
	release, holds := make(chan struct{}), make(chan struct{})
	first := make(chan error, 1)
	go func() {
		first <- l.h.complianceStore.StartScan(ctx, l.host, func() (bool, error) { close(holds); <-release; return false, nil }, func() error { return nil })
	}()
	<-holds
	others := make(chan error, 2*l.d.MaxConns())
	for range cap(others) {
		go func() {
			others <- l.h.complianceStore.StartScan(ctx, l.host, func() (bool, error) { return false, nil }, func() error { return nil })
		}()
	}
	for range cap(others) {
		select {
		case err := <-others:
			if !errors.Is(err, store.ErrScanRunning) {
				t.Errorf("a second request: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Error("a second request waits for the first")
		}
	}
	close(release)
	if err := <-first; err != nil {
		t.Errorf("the first request: %v", err)
	}
}

func TestAnImageCheckNeedsTheDockerIntegration(t *testing.T) {
	l := newScanLab(t)
	hosts := &HostsHandler{hosts: l.h.hostsStore, registry: l.h.registry}
	if rec := l.as("", hosts.DockerImageCheck, ``); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Docker integration is turned off") {
		t.Errorf("without Docker: %d %s", rec.Code, rec.Body)
	}
	if _, err := l.d.Exec(t.Context(), `UPDATE hosts SET docker_enabled = true WHERE id = $1`, l.host); err != nil {
		t.Fatal(err)
	}
	if rec := l.as("", hosts.DockerImageCheck, ``); rec.Code != http.StatusOK {
		t.Errorf("with Docker: %d %s", rec.Code, rec.Body)
	}
}

// connect opens the agent's WebSocket as the agent does, saying scan about its compliance scans.
func (l *scanLab) connect(scan string) <-chan map[string]any {
	l.t.Helper()
	got := make(chan map[string]any, 16)
	secret, err := bcrypt.GenerateFromPassword([]byte("secret"), bcrypt.MinCost)
	if err != nil {
		l.t.Fatal(err)
	}
	if _, err := l.d.Exec(l.t.Context(), `UPDATE hosts SET api_key = $2 WHERE id = $1`, l.host, string(secret)); err != nil {
		l.t.Fatal(err)
	}
	ready := make(chan struct{}, 1)
	ws := NewAgentWSHandler(store.NewHostsStore(l.agentDB), l.agents, nil, WithLostScans(store.NewComplianceStore(l.agentDB)),
		WithOnAgentConnect(func(context.Context, string) { ready <- struct{}{} }))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws.ServeWS(w, r.WithContext(hostctx.WithDB(r.Context(), l.agentDB)))
	}))
	l.t.Cleanup(srv.Close)
	header := http.Header{"X-Api-Id": {l.apiID}, "X-Api-Key": {"secret"}}
	if scan != "" {
		header.Set("X-Agent-Compliance-Scan", scan)
	}
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), header)
	if err != nil {
		l.t.Fatal(err)
	}
	l.t.Cleanup(func() { _ = conn.Close() })
	go func() {
		for {
			m := map[string]any{}
			if conn.ReadJSON(&m) != nil {
				return
			}
			got <- m
		}
	}()
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		l.t.Fatal("the agent did not connect")
	}
	return got
}

func TestAnAgentThatLostItsScanFreesTheHost(t *testing.T) {
	l := newScanLab(t)
	l.as("lost", l.h.TriggerScan, `{}`)
	l.scanning()
	l.agent = l.connect("none")
	if got := l.scans(); got != "failed:lost" {
		t.Errorf("after the agent came back without its scan: %s", got)
	}
	var message string
	if err := l.d.RawQueryRow(t.Context(), `SELECT COALESCE(error_message, '') FROM compliance_scans WHERE host_id = $1`, l.host).Scan(&message); err != nil || message != "The agent stopped during the scan" {
		t.Errorf("the lost scan says %q %v", message, err)
	}
	if rec := l.as("second", l.h.TriggerScan, `{}`); rec.Code != http.StatusOK {
		t.Fatalf("the next scan: %d %s", rec.Code, rec.Body)
	}
	l.scanning()
	l.result(store.ScanOnDemand, time.Minute)
	if got := l.scans(); got != "completed:- failed:lost running:second" {
		t.Errorf("a late result of the lost scan: %s", got)
	}
	l.result(store.ScanOnDemand, 0)
	if got := l.scans(); got != "completed:second failed:lost" {
		t.Errorf("after the second scan: %s", got)
	}
}

func TestALateResultOfALostScanIsStored(t *testing.T) {
	l := newScanLab(t)
	l.as("lost", l.h.TriggerScan, `{}`)
	l.scanning()
	l.agent = l.connect("none")
	l.result(store.ScanOnDemand, time.Minute)
	if got := l.scans(); got != "completed:- failed:lost" {
		t.Errorf("got %s", got)
	}
}

func TestAReconnectDuringAScanKeepsIt(t *testing.T) {
	for _, says := range []string{"running", ""} {
		l := newScanLab(t)
		l.as("robot", l.h.TriggerScan, `{}`)
		l.scanning()
		l.agent = l.connect(says)
		if got := l.scans(); got != "running:robot" {
			t.Errorf("the agent said %q: %s", says, got)
		}
		if rec := l.as("", l.h.TriggerScan, `{}`); rec.Code != http.StatusConflict {
			t.Errorf("the agent said %q, the next scan: %d", says, rec.Code)
		}
		l.result(store.ScanOnDemand, time.Minute)
		if got := l.scans(); got != "completed:robot" {
			t.Errorf("the agent said %q, after the result: %s", says, got)
		}
	}
}

func TestAScanSentWhileItsAgentConnectsSurvives(t *testing.T) {
	l := newScanLab(t)
	ctx := hostctx.WithDB(t.Context(), l.d)
	ids, err := l.h.complianceStore.RecordRunningScans(ctx, l.host, []string{l.profile()}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	arrived := time.Now()
	for range 2 {
		if err := l.h.complianceStore.EndLostScans(ctx, l.host, arrived); err != nil {
			t.Fatal(err)
		}
		if err := l.h.complianceStore.KeepSentScans(ctx, ids, time.Now()); err != nil {
			t.Fatal(err)
		}
		if got := l.scans(); got != "running:-" {
			t.Fatalf("got %s", got)
		}
	}
	if err := l.h.complianceStore.EndLostScans(ctx, l.host, arrived); err != nil {
		t.Fatal(err)
	}
	if got := l.scans(); got != "running:-" {
		t.Errorf("the handler of the same connection, after the send: %s", got)
	}

	if _, err := l.d.Exec(ctx, `DELETE FROM compliance_scans WHERE host_id = $1`, l.host); err != nil {
		t.Fatal(err)
	}
	other, err := pgtest.Conn(ctx, pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close(context.Background()) })
	exec := func(ctx context.Context, q string) {
		t.Helper()
		if _, err := other.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	exec(ctx, `CREATE FUNCTION wait_to_record() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN PERFORM pg_advisory_xact_lock(4711); RETURN NEW; END'`)
	t.Cleanup(func() { exec(context.Background(), `DROP FUNCTION wait_to_record() CASCADE`) })
	exec(ctx, `CREATE TRIGGER wait_to_record BEFORE INSERT ON compliance_scans FOR EACH ROW EXECUTE FUNCTION wait_to_record()`)
	exec(ctx, `SELECT pg_advisory_lock(4711)`)
	l.as("robot", l.h.TriggerScan, `{}`)
	time.Sleep(300 * time.Millisecond)
	arrived = time.Now()
	l.agent = l.connect("none")
	exec(ctx, `SELECT pg_advisory_unlock(4711)`)
	l.scanning()
	if err := l.h.complianceStore.EndLostScans(ctx, l.host, arrived); err != nil {
		t.Fatal(err)
	}
	if got := l.scans(); got != "running:robot" {
		t.Errorf("sent to the agent that connected while the scan was recorded: %s", got)
	}
}

func TestAScanGoesToAnAgentOnAnotherServer(t *testing.T) {
	for _, ahead := range []time.Duration{0, 2 * time.Minute, -2 * time.Minute} {
		t.Run(ahead.String(), func(t *testing.T) {
			l, forward := newTwoServerScanLab(t, ahead)
			l.connect("none")
			l.reaches()
			var agent <-chan map[string]any
			reconnect := func() { agent = l.connect("none") }
			forward.run.Store(&reconnect)
			time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(1200 * time.Millisecond)))
			if rec := l.as("first", l.h.TriggerScan, `{}`); rec.Code != http.StatusOK {
				t.Fatalf("the first scan: %d %s", rec.Code, rec.Body)
			}
			for end := time.Now().Add(10 * time.Second); forward.run.Load() != nil && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
				continue
			}
			for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
				if _, _, err := queue.GetRunScanTask(l.inspector, l.host); err != nil {
					break
				}
			}
			if msg, ok := agentReceived(agent, 5*time.Second); !ok || msg != "compliance_scan" {
				t.Fatalf("the agent got %v", msg)
			}
			if got := l.scans(); got != "running:first" {
				t.Errorf("while the agent scans: %s", got)
			}
			if rec := l.as("second", l.h.TriggerScan, `{}`); rec.Code != http.StatusConflict {
				t.Errorf("a second scan: %d %s", rec.Code, rec.Body)
			}
			l.result(store.ScanOnDemand, 0)
			if got := l.scans(); got != "completed:first" {
				t.Errorf("after the result: %s", got)
			}
		})
	}
}

func TestAnAgentOnAnotherServerLosesItsScan(t *testing.T) {
	for _, ahead := range []time.Duration{0, 2 * time.Minute, -2 * time.Minute} {
		t.Run(ahead.String(), func(t *testing.T) {
			l, _ := newTwoServerScanLab(t, ahead)
			l.agent = l.connect("none")
			l.reaches()
			l.as("lost", l.h.TriggerScan, `{}`)
			l.scanning()
			for _, says := range []string{"running", ""} {
				l.agent = l.connect(says)
				if got := l.scans(); got != "running:lost" {
					t.Errorf("the agent said %q: %s", says, got)
				}
			}
			l.agent = l.connect("none")
			if got := l.scans(); got != "failed:lost" {
				t.Errorf("after the agent came back without its scan: %s", got)
			}
			if rec := l.as("next", l.h.TriggerScan, `{}`); rec.Code != http.StatusOK {
				t.Fatalf("the next scan: %d %s", rec.Code, rec.Body)
			}
			l.scanning()
			l.result(store.ScanOnDemand, time.Minute)
			if got := l.scans(); got != "completed:- failed:lost running:next" {
				t.Errorf("a late result of the lost scan: %s", got)
			}
			l.result(store.ScanOnDemand, 0)
			if got := l.scans(); got != "completed:next failed:lost" {
				t.Errorf("after the next scan: %s", got)
			}
		})
	}
}

func TestAScanAfterACancelledOneGetsItsResultWithoutAConfirmation(t *testing.T) {
	for _, ahead := range []time.Duration{0, 2 * time.Minute, -2 * time.Minute} {
		t.Run(ahead.String(), func(t *testing.T) {
			l, _ := newTwoServerScanLab(t, ahead)
			l.agent = l.connect("none")
			l.reaches()
			l.as("first", l.h.TriggerScan, `{}`)
			l.scanning()
			if rec := l.as("", l.h.CancelScan, ``); rec.Code != http.StatusOK {
				t.Fatalf("cancel: %d %s", rec.Code, rec.Body)
			}
			l.confirm.silent.Store(true)
			if rec := l.as("second", l.h.TriggerScan, `{}`); rec.Code != http.StatusOK {
				t.Fatalf("the second scan: %d %s", rec.Code, rec.Body)
			}
			for {
				msg, ok := agentReceived(l.agent, 5*time.Second)
				if !ok {
					t.Fatal("the agent was not asked to scan")
				}
				if msg == "compliance_scan" {
					break
				}
			}
			began := time.Now()
			for end := began.Add(15 * time.Second); ; time.Sleep(10 * time.Millisecond) {
				if _, _, err := queue.GetRunScanTask(l.inspector, l.host); err != nil {
					break
				}
				if time.Now().After(end) {
					t.Fatal("the task did not end")
				}
			}
			if waited := time.Since(began); waited < 2*time.Second {
				t.Fatalf("the server got a confirmation after %s", waited)
			}
			l.result(store.ScanOnDemand, time.Since(began))
			if got := l.scans(); got != "cancelled:first completed:second" {
				t.Errorf("after the result: %s", got)
			}
			if rec := l.as("third", l.h.TriggerScan, `{}`); rec.Code != http.StatusOK {
				t.Errorf("the next scan: %d %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestAScanThatWasNotSentIsNotLost(t *testing.T) {
	l := newScanLab(t)
	ctx := hostctx.WithDB(t.Context(), l.d)
	ids, err := l.h.complianceStore.RecordRunningScans(ctx, l.host, []string{l.profile()}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	if err := l.h.complianceStore.EndLostScans(ctx, l.host, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := l.scans(); got != "failed:-" {
		t.Fatalf("the agent connected before the send: %s", got)
	}
	if err := l.h.complianceStore.RemoveRunningScans(ctx, ids); err != nil {
		t.Fatal(err)
	}
	if got := l.scans(); got != "" {
		t.Errorf("after the failed send: %s", got)
	}
}
