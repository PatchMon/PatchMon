package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

func (f *fixture) batch(token, tool string, size int) *httptest.ResponseRecorder {
	return f.batchBody(token, batchOf(tool, size))
}

func batchOf(tool string, size int) string {
	calls := make([]string, size)
	for i := range calls {
		calls[i] = fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"%s","arguments":{}}}`, i+1, tool)
	}
	return "[" + strings.Join(calls, ",") + "]"
}

func (f *fixture) batchBody(token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
	for k, v := range map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/json", "Accept": "application/json, text/event-stream", "MCP-Protocol-Version": "2025-03-26"} {
		req.Header.Set(k, v)
	}
	out := httptest.NewRecorder()
	f.s.MCP(out, req)
	return out
}

func (f *fixture) activityRows() (n int) {
	f.t.Helper()
	if err := f.db.RawQueryRow(context.Background(), `SELECT count(*) FROM mcp_oauth_activity WHERE user_id=$1`, f.user).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

type slowAgents struct{ now, most atomic.Int32 }

func (a *slowAgents) GetConnectedApiIDs(string) []string {
	n := a.now.Add(1)
	defer a.now.Add(-1)
	for most := a.most.Load(); n > most && !a.most.CompareAndSwap(most, n); most = a.most.Load() {
	}
	time.Sleep(30 * time.Millisecond)
	return []string{}
}

func TestBatchesAreLimited(t *testing.T) {
	f := newToolsFixture(t)
	agents := &slowAgents{}
	f.s.SetConnectedAgents(agents)
	r := f.batch(f.token, "list_hosts", 11)
	if r.Code != 413 || !strings.Contains(r.Body.String(), "at most 10 calls") || f.activityRows() != 0 {
		t.Errorf("11 calls: %d %s, %d recorded", r.Code, r.Body.String(), f.activityRows())
	}
	for name, tail := range map[string]string{"text": " x", "NUL": "\x00", "second array": "[]", "cut off": ""} {
		body := batchOf("list_hosts", 11) + tail
		if name == "cut off" {
			body = body[:len(body)-1]
		}
		r := f.batchBody(f.token, body)
		if r.Code != 400 || !strings.Contains(r.Body.String(), "not valid JSON") || f.activityRows() != 0 {
			t.Errorf("11 calls and %s: %d %.200s, %d recorded", name, r.Code, r.Body.String(), f.activityRows())
		}
	}
	if r := f.batchBody(f.tokenFor(HostsRead), batchOf("find_package", 1)+" x"); r.Code != 400 {
		t.Errorf("a body with trailing text passed the scope check: %d %.200s", r.Code, r.Body.String())
	}
	r = f.batch(f.token, "list_hosts", 10)
	var answers []struct {
		Result struct{ IsError bool }
	}
	if err := json.Unmarshal(r.Body.Bytes(), &answers); err != nil || len(answers) != 10 {
		t.Fatalf("10 calls: %d %v %s", r.Code, err, r.Body.String())
	}
	for _, a := range answers {
		if a.Result.IsError {
			t.Errorf("a call of the batch failed: %s", r.Body.String())
		}
	}
	_, perUser := slotLimits(f.db.MaxConns())
	if most := int(agents.most.Load()); most > perUser {
		t.Errorf("%d calls of one user ran together, %d allowed", most, perUser)
	}
}

func TestSlotLimitsKeepConnectionsFree(t *testing.T) {
	for conns, want := range map[int][2]int{0: {1, 1}, 1: {1, 1}, 2: {1, 1}, 3: {1, 1}, 4: {2, 1}, 5: {3, 2}, 10: {5, 3}, 30: {10, 5}, 500: {10, 5}} {
		if all, user := slotLimits(conns); all != want[0] || user != want[1] || conns > 2 && conns-all < 2 {
			t.Errorf("%d connections: %d for the context, %d for a user", conns, all, user)
		}
	}
}

func TestBusyContextRefusesWithoutATraceAndLeavesOthersAlone(t *testing.T) {
	f := newToolsFixture(t)
	f.s.slots.wait = 50 * time.Millisecond
	ctx := context.Background()
	all, perUser := slotLimits(f.db.MaxConns())
	var held []func()
	for i := range all {
		leave, err := f.s.slots.enter(ctx, f.db.MaxConns(), fmt.Sprint("user", i/perUser))
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, leave)
	}
	for _, tool := range []string{"list_hosts", "preview_selected_updates"} {
		if got := toolError(t, f.callWithArgs(f.token, tool, f.args(tool))); got != errBusy.Error() {
			t.Errorf("%s in a busy context: %q", tool, got)
		}
	}
	var previews int
	if err := f.db.RawQueryRow(ctx, `SELECT count(*) FROM mcp_patch_requests WHERE user_id=$1`, f.user).Scan(&previews); err != nil || previews != 0 || f.activityRows() != 0 {
		t.Errorf("a refused call left %d previews and %d activity rows, %v", previews, f.activityRows(), err)
	}
	other := hostctx.WithEntry(ctx, &hostctx.Entry{Host: "other.example"})
	leave, err := f.s.slots.enter(other, 4, "user0")
	if err != nil {
		t.Fatalf("another context has to wait: %v", err)
	}
	if _, err := f.s.slots.enter(other, 4, "user0"); err == nil {
		t.Error("one user got every place of a context")
	}
	second, err := f.s.slots.enter(other, 4, "user1")
	if err != nil {
		t.Errorf("another user has to wait: %v", err)
	}
	second()
	leave()
	for _, leave := range held {
		leave()
	}
	if n := len(f.s.slots.contexts); n != 0 {
		t.Errorf("%d contexts are still remembered", n)
	}
	patchData(t, f.callWithArgs(f.token, "list_hosts", map[string]any{"limit": 1}))
}

func TestSlotsUnderLoad(t *testing.T) {
	s := &callSlots{wait: 5 * time.Second, limits: slotLimits}
	var now, most atomic.Int32
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			for range 5 {
				leave, err := s.enter(context.Background(), 10, fmt.Sprint(i%4))
				if err != nil {
					t.Error(err)
					return
				}
				n := now.Add(1)
				for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
				}
				time.Sleep(time.Millisecond)
				now.Add(-1)
				leave()
			}
		})
	}
	wg.Wait()
	if most.Load() > 5 || len(s.contexts) != 0 {
		t.Errorf("%d at once, %d contexts left", most.Load(), len(s.contexts))
	}
}

func TestTheQueueForAPlaceIsShort(t *testing.T) {
	queue := func(t *testing.T, users, each int) (refusedAtOnce int) {
		s := &callSlots{wait: 600 * time.Millisecond, limits: func(int) (int, int) { return 3, 2 }}
		var refused atomic.Int32
		var wg sync.WaitGroup
		release := make(chan struct{})
		for u := range users {
			for range each {
				wg.Go(func() {
					start := time.Now()
					leave, err := s.enter(context.Background(), 5, fmt.Sprint(u))
					if err != nil {
						if !errors.Is(err, errBusy) {
							t.Error(err)
						}
						if time.Since(start) < 300*time.Millisecond {
							refused.Add(1)
						}
						return
					}
					<-release
					leave()
				})
			}
		}
		time.Sleep(800 * time.Millisecond)
		close(release)
		wg.Wait()
		if len(s.contexts) != 0 {
			t.Errorf("%d contexts are still remembered", len(s.contexts))
		}
		return int(refused.Load())
	}
	if n := queue(t, 1, 100); n != 100-maxUserQueue-2 {
		t.Errorf("one user: %d of 100 calls refused at once", n)
	}
	if n := queue(t, 10, 15); n != 150-maxContextQueue-3 {
		t.Errorf("ten users: %d of 150 calls refused at once", n)
	}
}

func TestAPanicInAToolStaysInItsCall(t *testing.T) {
	f := newToolsFixture(t)
	f.noFailedTools()
	logs := f.captureLog()
	original := registry
	t.Cleanup(func() { registry = original })
	registry = append(slices.Clone(original), define(tool{name: "broken_tool", title: "Broken", class: classRead, scopes: []string{HostsRead}}, nil,
		func(_ context.Context, _ *caller, _ access, in hostInput) (hostOutput, error) {
			panic("input was " + in.HostID)
		}))
	got := toolError(t, f.callWithArgs(f.token, "broken_tool", map[string]any{"host_id": "private-input"}))
	if got != toolFailedText {
		t.Errorf("answer: %q", got)
	}
	e := logs.lines(t, "MCP tool panicked")
	if len(e) != 1 || e[0]["tool"] != "broken_tool" || !strings.Contains(e[0]["stack"].(string), "load_test.go") || strings.Contains(logs.b.String(), "private-input") {
		t.Errorf("log: %v", e)
	}
	if n := len(f.s.slots.contexts); n != 0 {
		t.Error("the place was not given back")
	}
	patchData(t, f.callWithArgs(f.token, "list_hosts", map[string]any{"limit": 1}))

	id := f.preview()
	f.s.SetPatchExecutor(retryBeforeResult{f.patching, func() { panic("before the run") }, func() {}})
	if got := toolError(t, f.submit(id)); got != submitFailedText {
		t.Errorf("submit: %q", got)
	}
	f.s.SetPatchExecutor(f.patching)
	if d := patchData(t, f.submit(id)); d["submission_state"] != "submitting" || d["replayed"] != true {
		t.Errorf("retry: %v", d)
	}
	second := f.preview()
	f.s.SetPatchExecutor(retryBeforeResult{f.patching, func() {}, func() { panic("after the run") }})
	toolError(t, f.submit(second))
	f.s.SetPatchExecutor(f.patching)
	if d := patchData(t, f.submit(second)); d["submission_state"] != "submitted" || d["replayed"] != true {
		t.Errorf("retry after the run was created: %v", d)
	}
	var runs int
	if err := f.db.RawQueryRow(context.Background(), `SELECT count(*) FROM patch_runs WHERE host_id=$1`, f.host).Scan(&runs); err != nil || runs != 1 {
		t.Errorf("runs = %d, %v", runs, err)
	}
}

func TestPanicsInTheToolListAreContainedToo(t *testing.T) {
	f := newToolsFixture(t)
	original := registry
	t.Cleanup(func() { registry = original })
	c := &caller{s: f.s, userID: f.user, clientID: "test", granted: scopes, settings: ContextSettings{Enabled: true}}
	server := c.newToolServer(db.RolePermission{CanViewHosts: true})
	registry = []tool{{name: "list_hosts", scopes: []string{HostsRead}, permissions: []string{"can_view_hosts"}}}
	rolePermissions["can_view_hosts"] = func(db.RolePermission) bool { panic("in the filter") }
	defer func() { rolePermissions["can_view_hosts"] = func(p db.RolePermission) bool { return p.CanViewHosts } }()
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	r := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), methodFailedText) {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
}

func (f *patchFixture) submitWhileWaiting(id string, change func()) *httptest.ResponseRecorder {
	f.t.Helper()
	all, _ := slotLimits(f.db.MaxConns())
	var held []func()
	for i := range all {
		leave, err := f.s.slots.enter(context.Background(), f.db.MaxConns(), fmt.Sprint("other", i))
		if err != nil {
			f.t.Fatal(err)
		}
		held = append(held, leave)
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- f.submit(id) }()
	for start := time.Now(); ; time.Sleep(5 * time.Millisecond) {
		f.s.slots.mu.Lock()
		waiting := f.s.slots.contexts[""].held > all
		f.s.slots.mu.Unlock()
		if waiting {
			break
		}
		if time.Since(start) > 5*time.Second {
			f.t.Fatal("the submit does not wait")
		}
	}
	change()
	for _, leave := range held {
		leave()
	}
	return <-done
}

func TestAWaitingSubmitFollowsWhatChangedMeanwhile(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*patchFixture)
		runs   int
	}{
		{"nothing", func(*patchFixture) {}, 1},
		{"patching switched off", func(f *patchFixture) { setSettings(f.t, f.db, true, false) }, 0},
		{"MCP switched off", func(f *patchFixture) { setSettings(f.t, f.db, false, true) }, 0},
		{"connection revoked", func(f *patchFixture) {
			f.exec(`UPDATE mcp_oauth_grants SET revoked_at=now() WHERE user_id=$1`, f.user)
		}, 0},
		{"connection expired", func(f *patchFixture) {
			f.exec(`UPDATE mcp_oauth_grants SET expires_at=now() WHERE user_id=$1`, f.user)
		}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPatchFixture(t)
			t.Cleanup(func() { setSettings(t, f.db, true, true) })
			id := f.preview()
			r := f.submitWhileWaiting(id, func() { tc.change(f) })
			if tc.runs == 1 {
				patchData(t, r)
			} else if got := toolError(t, r); got != errDenied.Error() {
				t.Errorf("answer: %q", got)
			}
			var runs int
			var state string
			var allowed bool
			if err := f.db.RawQueryRow(context.Background(), `SELECT (SELECT count(*) FROM patch_runs WHERE host_id=$1), (SELECT state FROM mcp_patch_requests WHERE id=$2),
				(SELECT allowed FROM mcp_oauth_activity WHERE user_id=$3 AND tool='submit_selected_updates' ORDER BY id DESC LIMIT 1)`, f.host, id, f.user).Scan(&runs, &state, &allowed); err != nil {
				t.Fatal(err)
			}
			if runs != tc.runs || (state == "preview") != (tc.runs == 0) || allowed != (tc.runs == 1) {
				t.Errorf("%d runs, preview %s, recorded as allowed %v", runs, state, allowed)
			}
		})
	}
}

type deadlineExecutor struct {
	PatchExecutor
	left time.Duration
}

func (e *deadlineExecutor) PreviewSelectedPatch(ctx context.Context, hostID string, names []string) (map[string]interface{}, error) {
	if at, ok := ctx.Deadline(); ok {
		e.left = time.Until(at)
	}
	return e.PatchExecutor.PreviewSelectedPatch(ctx, hostID, names)
}

func TestAPreviewHasATimeLimit(t *testing.T) {
	f := newPatchFixture(t)
	e := &deadlineExecutor{PatchExecutor: f.patching}
	f.s.SetPatchExecutor(e)
	f.preview()
	if e.left <= 0 || e.left > readTimeout {
		t.Errorf("the preview may take %v", e.left)
	}
}
