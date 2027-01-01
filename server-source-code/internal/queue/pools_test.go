package queue

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/hibiken/asynq"
)

// jobQueues names the queues every task type may be put on. queueTable in pools.go says which pool serves each queue.
var jobQueues = map[string][]string{
	TypePolicyScheduler:        {QueuePolicyScheduler},
	TypePolicySchedulerContext: {QueuePolicyScheduler},
	TypePolicyHostCheck:        {QueuePolicyHostCheck},
	TypeRunPatch:               {QueuePatching},
	TypeRebootHost:             {QueuePatching},
	TypePatchRunCleanup:        {QueuePatchRunCleanup},
	TypeHostStatusMonitor:      {QueueHostStatus},
	TypeLicenseSweep:           {QueueLicense},
	TypeLicenseRefresh:         {QueueLicense},

	TypeReportNow:                {QueueAgentCommands},
	TypeAdvanceRunSteps:          {QueueContextWork},
	TypeRefreshIntegrationStatus: {QueueAgentCommands},
	TypeDockerInventoryRefresh:   {QueueAgentCommands},
	TypeUpdateAgent:              {QueueAgentCommands},

	TypePendingApply:      {QueueContextWork},
	TypeCoordinationLoops: {QueueContextWork},
	TypePolicyVulnScan:    {QueueContextWork},
	TypeScanIntervals:     {QueueContextWork},
	TypeVulnRestate:       {QueueContextWork},
	TypeHypervisorMatch:   {QueueContextWork},

	TypeRunScan:                            {QueueCompliance},
	TypeInstallComplianceTools:             {QueueCompliance},
	TypeSSGUpgrade:                         {QueueCompliance},
	TypeSSGUpdateCheck:                     {QueueSSGUpdateCheck, QueueCompliance},
	TypeComplianceScanCleanup:              {QueueComplianceScanCleanup},
	notifications.TypeNotificationDeliver:  {notifications.QueueNotifications},
	notifications.TypeNotificationHeldBack: {notifications.QueueNotifications},
	TypeScheduledReportsDispatch:           {QueueScheduledReports},
	TypeScheduledReportRun:                 {QueueScheduledReports},
	TypeUpdateThresholdMonitor:             {QueueUpdateThresholdMonitor},
	TypeCalendarRebuild:                    {QueueCalendar},
	TypeCalendarMaintain:                   {QueueCalendar},
	TypeAccountLinkSweep:                   {QueueAccountLink},
	TypeAccountLinkOutbox:                  {QueueAccountLink},
	TypeAccountLinkContext:                 {QueueAccountLink},
	TypeAlertCleanup:                       {QueueAlertCleanup},
	TypeSessionCleanup:                     {QueueSessionCleanup},
	TypeOrphanedRepoCleanup:                {QueueOrphanedRepoCleanup},
	TypeOrphanedPkgCleanup:                 {QueueOrphanedPkgCleanup},
	TypeDockerInvCleanup:                   {QueueDockerInvCleanup},
	TypeSystemStatistics:                   {QueueSystemStatistics},
	TypeVersionUpdateCheck:                 {QueueVersionUpdateCheck},
	TypeAgentReportsCleanup:                {QueueAgentReportsCleanup},
	TypePackageStatsRefresh:                {QueuePackageStatsRefresh},
	TypeMetricsSend:                        {QueueMetricsSend},
}

const jobQueueHelp = "add it to jobQueues in pools_test.go: a job that sends one message to one agent goes on QueueAgentCommands, " +
	"one that goes through many hosts or can take more than a few seconds goes on QueueContextWork or another queue of the slow pool"

func TestEveryQueueIsInExactlyOnePool(t *testing.T) {
	critical, slow := PoolQueues(PoolCritical), PoolQueues(PoolSlow)
	for name := range critical {
		if _, both := slow[name]; both {
			t.Errorf("queue %q is in both pools", name)
		}
	}
	names := stringConsts(t, "Queue", ".", "../notifications")
	if len(names) < 25 {
		t.Fatalf("found only %d queue names in the source: %v", len(names), names)
	}
	for ident, name := range names {
		_, inCritical := critical[name]
		_, inSlow := slow[name]
		if !inCritical && !inSlow {
			t.Errorf("no worker serves %s (%q): add it to queueTable in pools.go with PoolCritical or PoolSlow", ident, name)
		}
	}
}

func TestEveryJobHasAQueue(t *testing.T) {
	types := reflect.ValueOf(Mux(MuxOpts{Log: discardLog()})).Elem().FieldByName("m")
	if types.Kind() != reflect.Map || types.Len() < 30 {
		t.Fatalf("cannot read the handled task types from the mux: %v", types)
	}
	for _, typ := range types.MapKeys() {
		if len(jobQueues[typ.String()]) == 0 {
			t.Errorf("task type %q has a handler but no queue chosen: %s", typ.String(), jobQueueHelp)
		}
	}
	for typ, queues := range jobQueues {
		for _, q := range queues {
			if _, ok := queueTable[q]; !ok {
				t.Errorf("%s: queue %q is not in queueTable", typ, q)
			}
		}
	}
}

func TestJobsAreQueuedWhereTheTableSays(t *testing.T) {
	types := stringConsts(t, "Type", ".", "../notifications")
	queues := stringConsts(t, "Queue", ".", "../notifications")
	seen := map[string]bool{}
	for _, dir := range []string{".", "../handler", "../../cmd/server"} {
		for _, p := range queuedJobs(t, dir) {
			if p.queue == "queueName" && filepath.Base(p.at.Filename) == "upgrading.go" {
				continue // the copy of a waiting job goes back to the queue it came from
			}
			typ, queueName := types[p.typ], queues[p.queue]
			if typ == "" || queueName == "" {
				t.Errorf("%s: cannot tell which job goes on which queue (%s on %s)", p.at, p.typ, p.queue)
				continue
			}
			seen[typ] = true
			if want := jobQueues[typ]; !slices.Contains(want, queueName) {
				t.Errorf("%s puts %q on %q, jobQueues in pools_test.go says %v", p.at, typ, queueName, want)
			}
		}
	}
	for typ := range jobQueues {
		// The emitter queues notifications through a helper that this check cannot follow.
		if !seen[typ] && typ != notifications.TypeNotificationDeliver && typ != notifications.TypeNotificationHeldBack {
			t.Errorf("no code found that queues %q; the check above does not cover it", typ)
		}
	}
}

type queuedJob struct {
	at         token.Position
	typ, queue string
}

// queuedJobs finds every asynq.Queue option in dir and the task it belongs to: the asynq.NewTask call it is in, a task
// in the same call, or, for a list of options, the only task type of the function.
func queuedJobs(t *testing.T, dir string) []queuedJob {
	t.Helper()
	var out []queuedJob
	for file, fset := range parseDir(t, dir) {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			vars, all := map[string]string{}, map[string]bool{}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if as, ok := n.(*ast.AssignStmt); ok && len(as.Rhs) == 1 {
					if typ := newTaskType(as.Rhs[0]); typ != "" {
						if id, ok := as.Lhs[0].(*ast.Ident); ok {
							vars[id.Name] = typ
						}
					}
				}
				if e, ok := n.(ast.Expr); ok {
					if typ := newTaskType(e); typ != "" {
						all[typ] = true
					}
				}
				return true
			})
			add := func(at ast.Node, typ string, queueArg ast.Expr) {
				if q := name(queueArg); q != "" {
					out = append(out, queuedJob{at: fset.Position(at.Pos()), typ: typ, queue: q})
				}
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				var elems []ast.Expr
				typ := ""
				switch n := n.(type) {
				case *ast.CallExpr:
					elems, typ = n.Args, newTaskType(n)
				case *ast.CompositeLit:
					elems = n.Elts
				}
				for _, e := range elems {
					if typ == "" {
						typ = newTaskType(e)
					}
					if id, ok := e.(*ast.Ident); ok && typ == "" {
						typ = vars[id.Name]
					}
				}
				for _, e := range elems {
					if call, ok := e.(*ast.CallExpr); ok && isAsynq(call, "Queue") && len(call.Args) == 1 {
						if typ == "" && len(all) == 1 {
							typ = slices.Collect(maps.Keys(all))[0]
						}
						add(call, typ, call.Args[0])
					}
				}
				return true
			})
		}
	}
	return out
}

func isAsynq(call *ast.CallExpr, fn string) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == fn && name(sel.X) == "asynq"
}

func newTaskType(e ast.Expr) string {
	if call, ok := e.(*ast.CallExpr); ok && isAsynq(call, "NewTask") && len(call.Args) > 0 {
		return name(call.Args[0])
	}
	return ""
}

func name(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		if id, ok := e.X.(*ast.Ident); ok && (id.Name == "queue" || id.Name == "notifications") {
			return e.Sel.Name
		}
	}
	return ""
}

func parseDir(t *testing.T, dir string) map[*ast.File]*token.FileSet {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[*ast.File]*token.FileSet{}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, filepath.Join(dir, e.Name()), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		out[f] = fset
	}
	return out
}

func stringConsts(t *testing.T, prefix string, dirs ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, dir := range dirs {
		for file := range parseDir(t, dir) {
			ast.Inspect(file, func(n ast.Node) bool {
				spec, ok := n.(*ast.ValueSpec)
				if !ok {
					return true
				}
				for i, id := range spec.Names {
					if !strings.HasPrefix(id.Name, prefix) || i >= len(spec.Values) {
						continue
					}
					if lit, ok := spec.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
						out[id.Name], _ = strconv.Unquote(lit.Value)
					}
				}
				return true
			})
		}
	}
	return out
}

func quietWorkers(t *testing.T, addr string, h asynq.Handler) *Workers {
	t.Helper()
	w := NewWorkers(asynq.RedisClientOpt{Addr: addr})
	if err := w.Start(h); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Shutdown)
	return w
}

func TestACriticalJobStartsWhileSlowJobsFillTheirPool(t *testing.T) {
	mr, client, _ := newMiniredisClient(t)
	release := make(chan struct{})
	started := make(chan string, 64)
	quietWorkers(t, mr.Addr(), asynq.HandlerFunc(func(_ context.Context, task *asynq.Task) error {
		started <- task.Type()
		if task.Type() == TypeRunScan {
			<-release
		}
		return nil
	}))
	defer close(release)
	for i := range 3 * poolWorkers[PoolSlow] {
		if _, err := client.Enqueue(asynq.NewTask(TypeRunScan, fmt.Appendf(nil, `{"host":"ctx-%d.example.com"}`, i)), asynq.Queue(QueueCompliance)); err != nil {
			t.Fatal(err)
		}
	}
	for range poolWorkers[PoolSlow] {
		waitStarted(t, started, TypeRunScan)
	}
	critical := map[string]string{TypeRunPatch: QueuePatching, TypeRebootHost: QueuePatching, TypeReportNow: QueueAgentCommands,
		TypePolicySchedulerContext: QueuePolicyScheduler, TypeHostStatusMonitor: QueueHostStatus, TypeLicenseRefresh: QueueLicense}
	for typ, q := range critical {
		if _, err := client.Enqueue(asynq.NewTask(typ, []byte(`{"host":"ctx-b.example.com"}`)), asynq.Queue(q)); err != nil {
			t.Fatal(err)
		}
		waitStarted(t, started, typ)
	}
}

func waitStarted(t *testing.T, started <-chan string, want string) {
	t.Helper()
	select {
	case got := <-started:
		if got != want {
			t.Fatalf("%s started, want %s", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not start within 5 seconds", want)
	}
}

func TestShutdownDrainsBothPoolsAtTheSameTime(t *testing.T) {
	mr, client, inspector := newMiniredisClient(t)
	var mu sync.Mutex
	ended := map[string]int{}
	started := make(chan string, 8)
	w := quietWorkers(t, mr.Addr(), asynq.HandlerFunc(func(_ context.Context, task *asynq.Task) error {
		started <- task.Type()
		time.Sleep(2 * time.Second)
		mu.Lock()
		defer mu.Unlock()
		ended[task.Type()]++
		return nil
	}))
	jobs := map[string]string{TypeRunPatch: QueuePatching, TypeRunScan: QueueCompliance}
	for typ, q := range jobs {
		if _, err := client.Enqueue(asynq.NewTask(typ, nil), asynq.Queue(q)); err != nil {
			t.Fatal(err)
		}
	}
	for range jobs {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("the jobs did not start")
		}
	}
	stopped := make(chan struct{})
	go func() { w.Shutdown(); close(stopped) }()
	time.Sleep(300 * time.Millisecond)
	for typ, q := range jobs {
		if _, err := client.Enqueue(asynq.NewTask(typ, nil), asynq.Queue(q)); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the shutdown did not end")
	}
	mu.Lock()
	defer mu.Unlock()
	for typ, q := range jobs {
		if ended[typ] != 1 {
			t.Errorf("%s ended %d times before the shutdown returned, want 1", typ, ended[typ])
		}
		if info, err := inspector.GetQueueInfo(q); err != nil || info.Pending != 1 || info.Active != 0 {
			t.Errorf("%s was still served while the other pool stopped: %+v (%v)", q, info, err)
		}
	}
}

func TestWorkersUseTheRetryDelayOfEachJob(t *testing.T) {
	mr, client, inspector := newMiniredisClient(t)
	quietWorkers(t, mr.Addr(), asynq.HandlerFunc(func(context.Context, *asynq.Task) error { return ErrRetryLater }))
	if _, err := client.Enqueue(asynq.NewTask(TypeRunScan, nil), asynq.Queue(QueueCompliance), asynq.MaxRetry(3)); err != nil {
		t.Fatal(err)
	}
	var tasks []*asynq.TaskInfo
	waitFor(t, "the retry", func() bool { tasks, _ = inspector.ListRetryTasks(QueueCompliance); return len(tasks) == 1 })
	if wait := time.Until(tasks[0].NextProcessAt); wait < complianceScanRetryDelay-5*time.Second || wait > complianceScanRetryDelay {
		t.Errorf("next try in %s, want %s", wait, complianceScanRetryDelay)
	}
}

func TestJobsQueuedForASinglePoolRunOnceAfterTheUpgrade(t *testing.T) {
	mr, client, inspector := newMiniredisClient(t)
	var mu sync.Mutex
	runs := map[string]int{}
	total := 0
	handler := asynq.HandlerFunc(func(ctx context.Context, _ *asynq.Task) error {
		time.Sleep(20 * time.Millisecond)
		id, _ := asynq.GetTaskID(ctx)
		mu.Lock()
		defer mu.Unlock()
		runs[id]++
		total++
		return nil
	})
	done := func() int { mu.Lock(); defer mu.Unlock(); return total }

	all := map[string]int{}
	for _, pool := range []Pool{PoolCritical, PoolSlow} {
		for q, weight := range PoolQueues(pool) {
			if q != QueueContextWork {
				all[q] = weight
			}
		}
	}
	var ids []string
	enqueue := func(typ, q string, i int) {
		t.Helper()
		info, err := client.Enqueue(asynq.NewTask(typ, fmt.Appendf(nil, `{"n":%d}`, i)), asynq.Queue(q))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, info.ID)
	}
	for q := range all {
		for i := range 10 {
			enqueue("job", q, i)
		}
	}
	for i := range 10 {
		enqueue(TypePendingApply, QueueAgentCommands, i)
	}

	old := asynq.NewServer(asynq.RedisClientOpt{Addr: mr.Addr()}, asynq.Config{Concurrency: 10, Queues: all, LogLevel: asynq.FatalLevel})
	if err := old.Start(handler); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the old server to run some jobs", func() bool { return done() >= 40 })
	old.Shutdown()
	before := done()
	if before >= len(ids) {
		t.Fatalf("the old server ran all %d jobs, so nothing was left for the upgrade", before)
	}

	quietWorkers(t, mr.Addr(), handler)
	waitFor(t, "every job to run", func() bool { return done() >= len(ids) })
	for q := range all {
		if info, err := inspector.GetQueueInfo(q); err != nil || info.Pending+info.Retry+info.Scheduled+info.Archived != 0 {
			t.Errorf("%s: %+v (%v)", q, info, err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	for _, id := range ids {
		if runs[id] != 1 {
			t.Errorf("job %s ran %d times, want once", id, runs[id])
		}
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}
