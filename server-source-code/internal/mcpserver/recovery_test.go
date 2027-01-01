package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const panicSecret = "panic-value-must-not-leak"

type panicExecutor struct{ PatchExecutor }

func (panicExecutor) PreviewSelectedPatch(context.Context, string, []string) (map[string]any, error) {
	panic(panicSecret)
}

func (panicExecutor) SubmitSelectedPatch(context.Context, string, []string, string, json.RawMessage, func(map[string]any) error) (map[string]any, error) {
	panic(panicSecret)
}

// toolPanicDB panics for everything that runs in an MCP method, and works for the request around it.
type toolPanicDB struct{ database.DBProvider }

func (d toolPanicDB) DB(ctx context.Context) *database.DB {
	if strings.Contains(string(debug.Stack()), "jsonrpc2.(*Connection).handleAsync") {
		panic(panicSecret)
	}
	return d.DBProvider.DB(ctx)
}

func TestPanickingToolLeavesTheProcessRunning(t *testing.T) {
	const child = "MCP_PANIC_CHILD"
	if os.Getenv(child) == "" {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestPanickingToolLeavesTheProcessRunning$", "-test.v")
		cmd.Env = append(os.Environ(), child+"=1")
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "--- PASS: TestPanickingToolLeavesTheProcessRunning") {
			t.Fatalf("the child process: %v\n%s", err, out[:min(len(out), 3000)])
		}
		return
	}
	f := newPatchFixture(t)
	f.s.SetPatchExecutor(panicExecutor{})
	r := f.callWithArgs(f.token, "preview_selected_updates", map[string]any{"host_id": f.host, "package_names": []string{f.names}})
	if r.Code != 200 || !strings.Contains(r.Body.String(), `"isError":true`) {
		t.Fatalf("%d %s", r.Code, r.Body.String())
	}
	patchData(t, f.call(f.token, "list_hosts"))
}

func (f *fixture) captureLog() *syncBuffer {
	b := &syncBuffer{}
	f.s.log = slog.New(slog.NewJSONHandler(b, nil))
	return b
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) lines(t *testing.T, msg string) []map[string]any {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []map[string]any
	for line := range strings.Lines(s.b.String()) {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatal(err)
		}
		if m["msg"] == msg {
			out = append(out, m)
		}
	}
	return out
}

func failedText(t *testing.T, r *httptest.ResponseRecorder) string {
	t.Helper()
	var out struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil || r.Code != 200 || !out.Result.IsError || len(out.Result.Content) != 1 {
		t.Fatalf("not a failed tool: %d %s", r.Code, r.Body.String())
	}
	return out.Result.Content[0].Text
}

func (f *fixture) noFailedTools() {
	f.t.Helper()
	if _, err := f.db.Exec(context.Background(), `DELETE FROM mcp_oauth_audit WHERE event='tool_failed'`); err != nil {
		f.t.Fatal(err)
	}
}

func TestPanickingToolIsLoggedAndAudited(t *testing.T) {
	f := newPatchFixture(t)
	f.noFailedTools()
	logs := f.captureLog()
	f.s.SetPatchExecutor(panicExecutor{})
	for range 2 {
		r := f.callWithArgs(f.token, "preview_selected_updates", map[string]any{"host_id": f.host, "package_names": []string{f.names}})
		if text := failedText(t, r); text != toolFailedText {
			t.Errorf("answer: %s", text)
		}
	}
	got := logs.lines(t, "MCP tool panicked")
	if len(got) != 2 {
		t.Fatalf("%d log lines", len(got))
	}
	e := got[0]
	stack, _ := e["stack"].(string)
	if e["level"] != "ERROR" || e["tool"] != "preview_selected_updates" || e["user_id"] != f.user || e["client_id"] != "test" || e["panic_type"] != "string" || !strings.Contains(stack, "panicExecutor.PreviewSelectedPatch") {
		t.Errorf("log entry: %v", e)
	}
	raw := logs.b.String()
	for what, secret := range map[string]string{"panic value": panicSecret, "host": f.host, "package": f.names, "token": f.token} {
		if strings.Contains(raw, secret) {
			t.Errorf("the log holds the %s", what)
		}
	}
	var n int
	var user, actor, client, detail string
	if err := f.db.RawQueryRow(context.Background(), `SELECT count(*), max(user_id), max(actor_id), max(client_id), max(detail) FROM mcp_oauth_audit WHERE event='tool_failed'`).Scan(&n, &user, &actor, &client, &detail); err != nil {
		t.Fatal(err)
	}
	if n != 1 || user != f.user || actor != f.user || client != "test" || detail != "preview_selected_updates" {
		t.Errorf("audit: %d %s %s %s %s", n, user, actor, client, detail)
	}
}

func TestEveryToolAnswersAfterAPanicAlsoWithoutItsAuditRow(t *testing.T) {
	f := newPatchFixture(t)
	f.noFailedTools()
	logs := f.captureLog()
	f.s.db = toolPanicDB{f.db}
	q := f.authorizeQuery()
	q.Set("scope", strings.Join(scopes, " "))
	token := f.fixture.token(q)
	args := map[string]map[string]any{
		"get_host": {"host_id": f.host}, "list_host_packages": {"host_id": f.host}, "list_host_updates": {"host_id": f.host}, "list_host_repositories": {"host_id": f.host},
		"preview_selected_updates": {"host_id": f.host, "package_names": []string{f.names}}, "submit_selected_updates": {"preview_id": uuid.NewString()}, "get_patch_run": {"run_id": uuid.NewString()},
	}
	for tool := range toolScopes {
		in := args[tool]
		if in == nil {
			in = map[string]any{}
		}
		want := toolFailedText
		if tool == "submit_selected_updates" {
			want = submitFailedText
		}
		if text := failedText(t, f.callWithArgs(token, tool, in)); text != want {
			t.Errorf("%s: %s", tool, text)
		}
	}
	if n, audits := len(logs.lines(t, "MCP tool panicked")), len(logs.lines(t, "MCP audit write panicked")); n != len(toolScopes) || audits != len(toolScopes) {
		t.Errorf("%d tools and %d audit writes in the log", n, audits)
	}
}

func TestPanickingToolAnswersWhenTheAuditRowCannotBeWritten(t *testing.T) {
	f := newPatchFixture(t)
	f.noFailedTools()
	f.s.SetPatchExecutor(panicExecutor{})
	ctx := context.Background()
	call := func() {
		t.Helper()
		logs := f.captureLog()
		r := f.callWithArgs(f.token, "preview_selected_updates", map[string]any{"host_id": f.host, "package_names": []string{f.names}})
		if text := failedText(t, r); text != toolFailedText {
			t.Errorf("answer: %s", text)
		}
		if len(logs.lines(t, "MCP audit write failed")) != 1 {
			t.Error("the failed audit write is not in the log")
		}
	}
	t.Run("error", func(t *testing.T) {
		f.exec(`ALTER TABLE mcp_oauth_audit RENAME TO mcp_oauth_audit_away`)
		defer f.exec(`ALTER TABLE mcp_oauth_audit_away RENAME TO mcp_oauth_audit`)
		call()
	})
	t.Run("lock held elsewhere", func(t *testing.T) {
		tx, err := f.db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('tool_failed', 0))`); err != nil {
			t.Fatal(err)
		}
		call()
	})
}

func TestPanickingMethodsAnswer(t *testing.T) {
	f := newFixture(t)
	f.noFailedTools()
	logs := f.captureLog()
	panicky := func(mcp.MethodHandler) mcp.MethodHandler {
		return func(context.Context, string, mcp.Request) (mcp.Result, error) { panic(panicSecret) }
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	server.AddReceivingMiddleware(panicky)
	server.AddReceivingMiddleware(f.s.containPanics(caller{userID: f.user, clientID: "test"}))
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	post := func(version, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("MCP-Protocol-Version", version)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	type answer struct {
		ID    int `json:"id"`
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		Result map[string]any `json:"result"`
	}
	methods := []string{"ping", "tools/list", "resources/list", "prompts/list", "initialize"}
	for _, method := range methods {
		params := `{}`
		if method == "initialize" {
			params = `{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"t","version":"1"}}`
		}
		w := post("2025-11-25", `{"jsonrpc":"2.0","id":7,"method":"`+method+`","params":`+params+`}`)
		var a answer
		if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil || a.ID != 7 || a.Error.Code != jsonrpc.CodeInternalError || a.Error.Message != methodFailedText {
			t.Errorf("%s: %d %s", method, w.Code, w.Body.String())
		}
	}
	guarded := f.s.containPanics(caller{userID: f.user, clientID: "test"})(panicky(nil))
	if res, err := guarded(context.Background(), "notifications/initialized", &mcp.InitializedRequest{}); res != nil || err == nil {
		t.Errorf("notification: %v, %v", res, err)
	}
	w := post("2025-03-26", `[{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_host","arguments":{}}},{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"`+panicSecret+`"}},{"jsonrpc":"2.0","id":3,"method":"ping"}]`)
	var batch []answer
	if err := json.Unmarshal(w.Body.Bytes(), &batch); err != nil || len(batch) != 3 {
		t.Fatalf("batch: %d %s", w.Code, w.Body.String())
	}
	for _, a := range batch {
		if (a.ID == 3) != (a.Error.Message == methodFailedText) || (a.ID != 3) != (a.Result["isError"] == true) {
			t.Errorf("batch: %+v", a)
		}
	}
	if strings.Contains(logs.b.String(), panicSecret) {
		t.Error("the log holds the panic value or a name chosen by the caller")
	}
	if n := len(logs.lines(t, "MCP method panicked")); n != len(methods)+2 {
		t.Errorf("%d methods in the log", n)
	}
}

func TestPanickingSubmitResolvesWithTheSamePreview(t *testing.T) {
	never := func() {}
	boom := func() { panic(panicSecret) }
	for _, tc := range []struct {
		name          string
		before, after func()
		runs          int
	}{{"before the run exists", boom, never, 0}, {"after the run is queued", never, boom, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPatchFixture(t)
			id := f.preview()
			f.s.SetPatchExecutor(retryBeforeResult{f.patching, tc.before, tc.after})
			if text := failedText(t, f.submit(id)); text != submitFailedText {
				t.Errorf("answer: %s", text)
			}
			var state string
			if err := f.db.RawQueryRow(context.Background(), `SELECT state FROM mcp_patch_requests WHERE id=$1`, id).Scan(&state); err != nil || state != "submitting" {
				t.Fatalf("state %s %v", state, err)
			}
			f.s.SetPatchExecutor(f.patching)
			again := patchData(t, f.submit(id))
			if tc.runs == 1 {
				if again["submission_state"] != "submitted" || again["replayed"] != true {
					t.Errorf("second call: %v", again)
				}
			} else {
				if again["submission_state"] != "submitting" {
					t.Errorf("second call: %v", again)
				}
				f.exec(`UPDATE mcp_patch_requests SET updated_at = updated_at - interval '1 minute' WHERE id=$1`, id)
				if text := failedText(t, f.submit(id)); !strings.Contains(text, "no job was created") {
					t.Errorf("later call: %s", text)
				}
			}
			var runs int
			if err := f.db.RawQueryRow(context.Background(), `SELECT count(*) FROM patch_runs WHERE host_id=$1`, f.host).Scan(&runs); err != nil || runs != tc.runs {
				t.Errorf("%d runs, %v", runs, err)
			}
			tasks, err := f.inspector.ListPendingTasks(queue.QueuePatching)
			if tc.runs == 0 && errors.Is(err, asynq.ErrQueueNotFound) {
				err = nil
			}
			if err != nil || len(tasks) != tc.runs {
				t.Errorf("%d jobs, %v", len(tasks), err)
			}
		})
	}
}

// txPanicPolicies panics when the real submit reads the approval rule inside the run's transaction.
type txPanicPolicies struct{ windowPolicies }

func (p txPanicPolicies) ForHost(ctx context.Context, hostID string) (*policy.Effective, error) {
	if strings.Contains(string(debug.Stack()), "store.recheckApproval") {
		panic(panicSecret)
	}
	return p.windowPolicies.ForHost(ctx, hostID)
}

// lockingExecutor panics while its transaction holds the host's row.
type lockingExecutor struct {
	PatchExecutor
	f *patchFixture
}

func (e lockingExecutor) PreviewSelectedPatch(ctx context.Context, hostID string, _ []string) (map[string]any, error) {
	id := uuid.NewString()
	_, err := store.NewPatchRunsStore(e.f.db).CreateRun(ctx, id, hostID, "patch-run-"+id, "patch_all", nil, nil, &e.f.user, false, nil, nil, nil, nil, &store.CreateRunOpts{ApprovalRecheck: func(ctx context.Context, q *db.Queries) error {
		if _, err := q.LockHostForPatchRunWrite(ctx, hostID); err != nil {
			return err
		}
		panic(panicSecret)
	}})
	return nil, err
}

func TestPanicInsideATransactionReleasesIt(t *testing.T) {
	f := newPatchFixture(t)
	ctx := context.Background()
	released := func(what string) {
		t.Helper()
		tx, err := f.db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		var free bool
		if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(hashtext('policies_write'))`).Scan(&free); err != nil || !free {
			t.Errorf("%s: the policy lock is still held, %v", what, err)
		}
		if _, err := tx.Exec(ctx, `SELECT 1 FROM hosts WHERE id=$1 FOR UPDATE NOWAIT`, f.host); err != nil {
			t.Errorf("%s: the host's row is still locked: %v", what, err)
			return
		}
		var open, runs int
		if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND state LIKE 'idle in transaction%'), (SELECT count(*) FROM patch_runs WHERE host_id=$1)`, f.host).Scan(&open, &runs); err != nil || open != 0 || runs != 0 {
			t.Errorf("%s: %d open transactions, %d runs, %v", what, open, runs, err)
		}
	}

	f.patching.WithPolicies(txPanicPolicies{windowPolicies{host: f.host, schedule: scheduleOf("manual")}})
	id := f.preview()
	logs := f.captureLog()
	if text := failedText(t, f.submit(id)); text != submitFailedText {
		t.Errorf("submit: %s", text)
	}
	if got := logs.lines(t, "MCP tool panicked"); len(got) != 1 || !strings.Contains(got[0]["stack"].(string), "store.(*PatchRunsStore).CreateRun") {
		t.Errorf("the submit did not panic inside the run's transaction: %v", got)
	}
	released("submit")

	f.s.SetPatchExecutor(lockingExecutor{f.patching, f})
	for range f.db.MaxConns() + 2 {
		r := f.callWithArgs(f.token, "preview_selected_updates", map[string]any{"host_id": f.host, "package_names": []string{f.names}})
		if text := failedText(t, r); text != toolFailedText {
			t.Fatalf("preview: %s", text)
		}
	}
	released("preview")
}
