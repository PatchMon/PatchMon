package handler

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/hibiken/asynq"
)

// #698: asynq returns completed tasks oldest first, so reading page one made
// "Last Run" freeze at the first retained completion while the total-runs
// counter kept climbing. The newest completion lives on the final page.
func TestLastCompletedPage(t *testing.T) {
	tests := []struct {
		name      string
		completed int
		pageSize  int
		want      int
	}{
		{"empty", 0, 100, 1},
		{"single task", 1, 100, 1},
		{"exactly one full page", 100, 100, 1},
		{"one past a full page", 101, 100, 2},
		{"several pages", 752, 100, 8},
		{"exact multiple", 300, 100, 3},
		{"guards zero page size", 50, 0, 1},
		{"guards negative count", -5, 100, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := lastCompletedPage(tt.completed, tt.pageSize); got != tt.want {
				t.Errorf("lastCompletedPage(%d, %d) = %d, want %d",
					tt.completed, tt.pageSize, got, tt.want)
			}
		})
	}
}

func TestNewestByCompletedAt(t *testing.T) {
	base := time.Date(2026, 8, 8, 12, 0, 0, 0, time.UTC)
	mk := func(offset time.Duration) *asynq.TaskInfo {
		return &asynq.TaskInfo{CompletedAt: base.Add(offset)}
	}

	t.Run("picks the latest regardless of position", func(t *testing.T) {
		// Retention differences mean expiry order need not match completion
		// order, so the newest is not reliably last.
		tasks := []*asynq.TaskInfo{
			mk(10 * time.Minute),
			mk(45 * time.Minute),
			mk(5 * time.Minute),
		}
		got := newestByCompletedAt(tasks)
		if got == nil || !got.CompletedAt.Equal(base.Add(45*time.Minute)) {
			t.Errorf("got %v, want %v", got, base.Add(45*time.Minute))
		}
	})

	t.Run("empty page yields nil", func(t *testing.T) {
		if got := newestByCompletedAt(nil); got != nil {
			t.Errorf("got %v, want nil", got)
		}
	})

	t.Run("skips nil entries", func(t *testing.T) {
		got := newestByCompletedAt([]*asynq.TaskInfo{nil, mk(time.Minute), nil})
		if got == nil || !got.CompletedAt.Equal(base.Add(time.Minute)) {
			t.Errorf("got %v, want %v", got, base.Add(time.Minute))
		}
	})
}

func TestNextRunIsTheSameMomentInEveryZone(t *testing.T) {
	at := time.Date(2027, 1, 1, 23, 30, 0, 0, time.UTC)
	for _, tt := range []struct{ spec, want string }{
		{"0 0 * * *", "2027-01-02T00:00:00Z"},
		{"0 2 * * *", "2027-01-02T02:00:00Z"},
		{"0 * * * *", "2027-01-02T00:00:00Z"},
		{"*/10 * * * *", "2027-01-01T23:40:00Z"},
	} {
		want, _ := time.Parse(time.RFC3339, tt.want)
		for _, hours := range []int{-5, 0, 9} {
			if got := nextRunTs(tt.spec, at.In(time.FixedZone("", hours*3600))); got != want.UnixMilli() {
				t.Errorf("%s on a server at UTC%+d: %s, want %s", tt.spec, hours, time.UnixMilli(got).UTC(), tt.want)
			}
		}
	}
	if got := nextRunTs("", at); got != 0 {
		t.Errorf("no schedule: %d", got)
	}
}

func TestScheduleTextFollowsTheInterval(t *testing.T) {
	for spec, want := range map[string]string{
		"*/1 * * * *": "Every minute", "*/5 * * * *": "Every 5 minutes", "0 */1 * * *": "Every hour", "0 */2 * * *": "Every 2 hours",
		"0 */24 * * *": "Daily at midnight UTC", "0 3 * * *": "as written", "": "as written",
	} {
		if got := scheduleText(spec, "as written"); got != want {
			t.Errorf("%q: %q, want %q", spec, got, want)
		}
	}
}

func TestAutomationReadsTheSchedulerAndAMissingQueue(t *testing.T) {
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	inspector := asynq.NewInspector(opt)
	t.Cleanup(func() { _ = inspector.Close() })
	h := &AutomationHandler{inspector: inspector}

	r := chi.NewRouter()
	r.Get("/automation/jobs/{queueName}", h.Jobs)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/automation/jobs/"+queue.QueueVersionUpdateCheck, nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"data":[]`) {
		t.Errorf("a queue without a first task: %d %s", rec.Code, rec.Body)
	}

	s, err := queue.NewScheduler(opt, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	var specs map[string]string
	for range 600 {
		if specs = h.cronSpecs(); len(specs) > 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	for q, want := range map[string]string{queue.QueueVersionUpdateCheck: "0 0 * * *", queue.QueueComplianceScanCleanup: "0 * * * *", queue.QueueHostStatus: "*/5 * * * *"} {
		if specs[q] != want {
			t.Errorf("%s: %q, want %q", q, specs[q], want)
		}
	}
	s.Shutdown()
	mr.Close()
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/automation/jobs/"+queue.QueueVersionUpdateCheck, nil))
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("a queue server that is down: %d", rec.Code)
	}
}
