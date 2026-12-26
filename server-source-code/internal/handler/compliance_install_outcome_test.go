package handler

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"
)

type installRig struct {
	t            *testing.T
	d            *database.DB
	inspector    *asynq.Inspector
	reg          *agentregistry.Registry
	compliance   *ComplianceHandler
	integrations *IntegrationsHandler
	host         *models.Host
	apiKey       string
}

func newInstallRig(t *testing.T) *installRig {
	t.Helper()
	ctx := context.Background()
	d := pgtest.Open(t)
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client := asynq.NewClient(opt)
	inspector := asynq.NewInspector(opt)
	rc := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close(); _ = rc.Close() })

	hosts := store.NewHostsStore(d)
	jobs := store.NewJobHistoryStore(d)
	status := store.NewIntegrationStatusStore(&hostctx.RedisResolver{Default: rc})
	reg := agentregistry.New()
	r := &installRig{t: t, d: d, inspector: inspector, reg: reg, apiKey: "test-api-key",
		compliance:   (&ComplianceHandler{hostsStore: hosts, queueClient: client, queueInspector: inspector, integrationStatus: status, registry: reg}).WithJobHistory(jobs),
		integrations: NewIntegrationsHandler(hosts, nil, status, d, nil, nil, jobs),
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(r.apiKey), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	r.host = newPendingHost("install-"+uuid.NewString()[:8], "pending-"+uuid.NewString(), "patchmon_"+uuid.NewString()[:16], string(hash))
	r.host.ID = uuid.NewString()
	if err := hosts.Create(ctx, r.host); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(ctx, `DELETE FROM job_history WHERE host_id = $1`, r.host.ID)
		_, _ = d.Exec(ctx, `DELETE FROM hosts WHERE id = $1`, r.host.ID)
	})
	connectFakeAgent(t, reg, r.host.ApiID)

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	mux := asynq.NewServeMux()
	mux.Handle(queue.TypeInstallComplianceTools, queue.NewInstallComplianceToolsHandler(reg, d, nil, rc, nil, log))
	srv := asynq.NewServer(opt, asynq.Config{Concurrency: 1, Queues: map[string]int{queue.QueueCompliance: 1}, LogLevel: asynq.FatalLevel, ShutdownTimeout: time.Second})
	if err := srv.Start(mux); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Shutdown)
	return r
}

func (r *installRig) call(fn http.HandlerFunc) (int, map[string]any) {
	r.t.Helper()
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("hostId", r.host.ID)
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	rec := httptest.NewRecorder()
	fn(rec, req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx)))
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		r.t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	return rec.Code, body
}

func (r *installRig) install() string {
	r.t.Helper()
	code, body := r.call(r.compliance.InstallScanner)
	id, _ := body["jobId"].(string)
	if code != http.StatusOK || id == "" {
		r.t.Fatalf("install: %d %v", code, body)
	}
	deadline := time.Now().Add(6 * time.Second)
	for {
		info, err := r.inspector.GetTaskInfo(queue.QueueCompliance, id)
		if err == nil && info.State == asynq.TaskStateCompleted {
			return id
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("the install job still holds a worker 6 seconds after it was queued: %+v (%v)", info, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (r *installRig) report(jobID, status, message string) {
	r.t.Helper()
	body, _ := json.Marshal(map[string]any{
		"integration": "compliance", "enabled": true, "status": "ready", "install_job_id": jobID,
		"install_events": []map[string]string{{"step": "complete", "status": status, "message": message}},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/hosts/integration-status", strings.NewReader(string(body)))
	req.Header.Set("X-API-ID", r.host.ApiID)
	req.Header.Set("X-API-KEY", r.apiKey)
	rec := httptest.NewRecorder()
	r.integrations.ReceiveIntegrationStatus(rec, req)
	if rec.Code != http.StatusOK {
		r.t.Fatalf("report: %d %s", rec.Code, rec.Body.String())
	}
}

func (r *installRig) wantRow(jobID, status, message string) {
	r.t.Helper()
	var gotStatus, gotMessage string
	if err := r.d.RawQueryRow(context.Background(), `SELECT status, COALESCE(error_message, '') FROM job_history WHERE job_id = $1`, jobID).Scan(&gotStatus, &gotMessage); err != nil {
		r.t.Fatal(err)
	}
	if gotStatus != status || gotMessage != message {
		r.t.Fatalf("history row = %q %q, want %q %q", gotStatus, gotMessage, status, message)
	}
}

func (r *installRig) sweepAfter(age string) {
	r.t.Helper()
	ctx := context.Background()
	if _, err := r.d.Exec(ctx, `UPDATE job_history SET updated_at = NOW() - $2::interval WHERE host_id = $1 AND status = 'active'`, r.host.ID, age); err != nil {
		r.t.Fatal(err)
	}
	sweep := queue.NewComplianceScanCleanupHandler(r.d, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := sweep.ProcessTask(ctx, asynq.NewTask(queue.TypeComplianceScanCleanup, nil)); err != nil {
		r.t.Fatal(err)
	}
}

func TestInstallJobEndsOnceTheCommandIsSentAndTheAgentSettlesIt(t *testing.T) {
	for _, tc := range []struct {
		name, tag, status, message, wantStatus, wantMessage string
	}{
		{"done", "job", "done", "Installation complete", "completed", ""},
		{"failed", "job", "failed", "apt is locked", "failed", "apt is locked"},
		{"an agent that sends no job ID", "", "done", "Installation complete", "completed", ""},
		{"another job's report", "other", "done", "Installation complete", "active", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newInstallRig(t)
			id := r.install()
			r.wantRow(id, "active", "")
			if _, body := r.call(r.compliance.GetInstallJobStatus); body["status"] != "active" {
				t.Errorf("page status while the agent works = %v", body)
			}
			if code, _ := r.call(r.compliance.InstallScanner); code != http.StatusConflict {
				t.Errorf("a second install while one runs: %d, want 409", code)
			}
			tag := tc.tag
			if tag == "job" {
				tag = id
			}
			r.report(tag, tc.status, tc.message)
			r.wantRow(id, tc.wantStatus, tc.wantMessage)
		})
	}
}

func TestAnInstallCancelledAfterSendingIsRecordedAndStaysCancelled(t *testing.T) {
	r := newInstallRig(t)
	id := r.install()
	if code, body := r.call(r.compliance.CancelInstall); code != http.StatusOK {
		t.Fatalf("cancel: %d %v", code, body)
	}
	r.wantRow(id, "failed", store.JobCancelledMessage)
	r.report(id, "done", "Installation complete")
	r.wantRow(id, "failed", store.JobCancelledMessage)
	if next := r.install(); next == id {
		t.Fatal("a new install reused the cancelled job")
	}
}

func TestCancellingAFinishedInstallKeepsItsOutcome(t *testing.T) {
	r := newInstallRig(t)
	id := r.install()
	r.report(id, "done", "Installation complete")
	if code, body := r.call(r.compliance.CancelInstall); code != http.StatusOK {
		t.Fatalf("cancel: %d %v", code, body)
	}
	r.wantRow(id, "completed", "")
}

func TestAnInstallTheAgentNeverAnswersEndsAsFailed(t *testing.T) {
	r := newInstallRig(t)
	id := r.install()
	r.sweepAfter("19 minutes")
	r.wantRow(id, "active", "")
	r.sweepAfter("21 minutes")
	r.wantRow(id, "failed", queue.InstallNotReported)
	r.report(id, "done", "Installation complete")
	r.wantRow(id, "completed", "")
}

func TestAgentActivityShowsWhatBecameOfAnInstall(t *testing.T) {
	r := newInstallRig(t)
	h := NewDashboardHandler(store.NewDashboardStore(r.d), store.NewHostsStore(r.d), nil, nil, nil, store.NewAgentActivityStore(r.d), r.inspector)
	want := func(step, job, status, message string) {
		t.Helper()
		for page, c := range map[string]struct {
			fn      http.HandlerFunc
			rows    string
			message string
		}{"activity": {h.HostActivity, "items", "error_message"}, "queue": {h.HostQueue, "jobHistory", "error_message"}} {
			code, body := r.call(c.fn)
			if data, ok := body["data"].(map[string]any); ok {
				body = data
			}
			rows, _ := body[c.rows].([]any)
			found := 0
			for _, row := range rows {
				m, _ := row.(map[string]any)
				if m["job_id"] != job {
					continue
				}
				found++
				got, _ := m[c.message].(string)
				if m["status"] != status || got != message {
					t.Errorf("%s, %s: %v %q, want %s %q", step, page, m["status"], got, status, message)
				}
			}
			if code != http.StatusOK || found != 1 {
				t.Errorf("%s, %s: status %d, %d rows of the job: %v", step, page, code, found, body)
			}
		}
	}
	job := r.install()
	r.wantRow(job, "active", "")
	want("still installing", job, "active", "")
	r.report(job, "failed", "apt is locked")
	want("failed", job, "failed", "apt is locked")

	job = r.install()
	r.wantRow(job, "active", "")
	r.sweepAfter("21 minutes")
	want("never answered", job, "failed", queue.InstallNotReported)
}
