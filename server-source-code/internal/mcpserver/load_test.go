package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

func (f *fixture) batch(token, tool string, size int) *httptest.ResponseRecorder {
	calls := make([]string, size)
	for i := range calls {
		calls[i] = fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"%s","arguments":{}}}`, i+1, tool)
	}
	req := httptest.NewRequest("POST", "/mcp", strings.NewReader("["+strings.Join(calls, ",")+"]"))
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
	for i := range 200 {
		wg.Go(func() {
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
		})
	}
	wg.Wait()
	if most.Load() > 5 || len(s.contexts) != 0 {
		t.Errorf("%d at once, %d contexts left", most.Load(), len(s.contexts))
	}
}
