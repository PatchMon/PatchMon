package queue

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/hibiken/asynq"
)

type fakeRebootStore struct {
	reboot   *db.HostReboot
	busy     bool
	sent     bool
	claimErr error
	endedAs  string
	endedMsg string
}

func (f *fakeRebootStore) Get(context.Context, string) (*db.HostReboot, error) { return f.reboot, nil }
func (f *fakeRebootStore) PatchRunHold(context.Context, string) (*store.RunHold, error) {
	if f.busy {
		return &store.RunHold{RunID: "run", Status: "running"}, nil
	}
	return nil, nil
}
func (f *fakeRebootStore) HostRebootInProgress(context.Context, string) (bool, error) {
	return false, nil
}
func (f *fakeRebootStore) BatchAtLimit(context.Context, string) (bool, error) { return false, nil }
func (f *fakeRebootStore) MarkRebootSent(context.Context, string, *time.Time) (bool, error) {
	f.sent = true
	return true, nil
}
func (f *fakeRebootStore) ClaimRun(context.Context, string, *string) (bool, error) { return true, nil }
func (f *fakeRebootStore) CoordinationHold(context.Context, string, bool, time.Time) (*store.CoordinationHold, error) {
	return nil, nil
}
func (f *fakeRebootStore) Disrupt(_ context.Context, _ string, fn func(store.DisruptionTx) error) error {
	return errors.Join(fn(f), f.claimErr)
}
func (f *fakeRebootStore) UndoSent(ctx context.Context, _ string) error {
	f.sent = false
	return ctx.Err()
}
func (f *fakeRebootStore) End(_ context.Context, _, _, status, msg string) (bool, error) {
	f.endedAs, f.endedMsg = status, msg
	return true, nil
}

type fakeHosts struct{ host *models.Host }

func (f fakeHosts) GetByID(context.Context, string) (*models.Host, error) { return f.host, nil }

type fakeAgents struct {
	connected bool
	scope     string
	sent      []byte
	err       error
}

func (f *fakeAgents) IsConnected(string) bool { return f.connected }
func (f *fakeAgents) Get(string) agentregistry.ConnectionInfo {
	return agentregistry.ConnectionInfo{Connected: f.connected, Scope: f.scope}
}
func (f *fakeAgents) SendMessageScopedWithTimeout(apiID, scope string, messageType int, data []byte, timeout time.Duration) error {
	if scope != f.scope {
		return agentregistry.ErrNotConnected
	}
	return f.SendMessageWithTimeout(apiID, messageType, data, timeout)
}
func (f *fakeAgents) SendMessageWithTimeout(_ string, _ int, data []byte, _ time.Duration) error {
	f.sent = data
	return f.err
}

type fakeEnqueuer struct {
	tasks []*asynq.Task
}

func (f *fakeEnqueuer) Enqueue(t *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	f.tasks = append(f.tasks, t)
	return &asynq.TaskInfo{}, nil
}

func rebootFixture(source string, scheduled bool) (*fakeRebootStore, *models.Host) {
	r := &db.HostReboot{ID: "r1", HostID: "h1", Status: store.RebootStatusQueued, Source: source, DelaySeconds: 30}
	if scheduled {
		r.ScheduledAt = pgtime.From(time.Now())
	}
	return &fakeRebootStore{reboot: r}, &models.Host{ID: "h1", ApiID: "api-1", FriendlyName: "web-1"}
}

func newTestRebootHandler(s *fakeRebootStore, host *models.Host, agents *fakeAgents, q *fakeEnqueuer) *RebootHostHandler {
	return &RebootHostHandler{reboots: s, gate: s, hosts: fakeHosts{host: host}, registry: agents, queue: q, log: slog.Default()}
}

func TestRebootDispatchSendsToConnectedAgent(t *testing.T) {
	s, host := rebootFixture(store.RebootSourceManual, false)
	agents := &fakeAgents{connected: true}
	h := newTestRebootHandler(s, host, agents, &fakeEnqueuer{})
	if err := h.dispatch(context.Background(), nil, RebootHostPayload{RebootID: "r1"}); err != nil {
		t.Fatal(err)
	}
	if !s.sent || s.endedAs != "" {
		t.Fatalf("sent=%v ended=%q", s.sent, s.endedAs)
	}
	var msg map[string]any
	if err := json.Unmarshal(agents.sent, &msg); err != nil {
		t.Fatal(err)
	}
	if msg["type"] != "reboot_host" || msg["reboot_id"] != "r1" || msg["delay_seconds"] != float64(30) || msg["reason"] == "" {
		t.Fatalf("message = %v", msg)
	}
}

func TestARebootWithAnUnknownClaimGoesBackToItsQueue(t *testing.T) {
	s, host := rebootFixture(store.RebootSourcePolicy, false)
	s.claimErr = context.DeadlineExceeded
	agents := &fakeAgents{connected: true}
	h := newTestRebootHandler(s, host, agents, &fakeEnqueuer{})
	if err := h.dispatch(context.Background(), nil, RebootHostPayload{RebootID: "r1"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("dispatch = %v, want the claim's error so the task is tried again", err)
	}
	if s.sent || agents.sent != nil || s.endedAs != "" {
		t.Fatalf("sent=%v message=%s ended=%q", s.sent, agents.sent, s.endedAs)
	}
}

func TestRebootDispatchOffline(t *testing.T) {
	cases := []struct {
		name      string
		source    string
		scheduled bool
		attempt   int
		wantRetry bool
	}{
		{"manual now fails at once", store.RebootSourceManual, false, 0, false},
		{"manual scheduled waits", store.RebootSourceManual, true, 0, true},
		{"after a patch run waits", store.RebootSourcePatchRun, false, 0, true},
		{"policy gives up after the last attempt", store.RebootSourcePolicy, false, maxRebootDispatchAttempts - 1, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, host := rebootFixture(tc.source, tc.scheduled)
			q := &fakeEnqueuer{}
			h := newTestRebootHandler(s, host, &fakeAgents{}, q)
			if err := h.dispatch(context.Background(), nil, RebootHostPayload{RebootID: "r1", Attempt: tc.attempt}); err != nil {
				t.Fatal(err)
			}
			if s.sent {
				t.Fatal("an offline host must not be marked sent")
			}
			if tc.wantRetry {
				if len(q.tasks) != 1 || s.endedAs != "" {
					t.Fatalf("tasks=%d ended=%q, want one retry", len(q.tasks), s.endedAs)
				}
				var p RebootHostPayload
				if err := json.Unmarshal(q.tasks[0].Payload(), &p); err != nil || p.Attempt != tc.attempt+1 {
					t.Fatalf("retry payload %+v %v", p, err)
				}
				return
			}
			if len(q.tasks) != 0 || s.endedAs != store.RebootStatusFailed || s.endedMsg == "" {
				t.Fatalf("tasks=%d ended=%q msg=%q, want failed", len(q.tasks), s.endedAs, s.endedMsg)
			}
		})
	}
}

func TestRebootDispatchWaitsForActivePatchRun(t *testing.T) {
	s, host := rebootFixture(store.RebootSourcePatchRun, false)
	s.busy = true
	q := &fakeEnqueuer{}
	agents := &fakeAgents{connected: true}
	h := newTestRebootHandler(s, host, agents, q)
	if err := h.dispatch(context.Background(), nil, RebootHostPayload{RebootID: "r1"}); err != nil {
		t.Fatal(err)
	}
	if s.sent || agents.sent != nil || len(q.tasks) != 1 || s.endedAs != "" {
		t.Fatalf("sent=%v msg=%s tasks=%d ended=%q", s.sent, agents.sent, len(q.tasks), s.endedAs)
	}
	var p RebootHostPayload
	if err := json.Unmarshal(q.tasks[0].Payload(), &p); err != nil || p.Attempt != 0 || p.Wait != 1 {
		t.Fatalf("a gate hold must not count as an offline retry: %+v %v", p, err)
	}
	s.busy = true
	q.tasks = nil
	if err := h.dispatch(context.Background(), nil, RebootHostPayload{RebootID: "r1", Attempt: maxRebootDispatchAttempts - 1}); err != nil || s.endedAs != "" || len(q.tasks) != 1 {
		t.Fatalf("a held reboot must keep waiting, not fail: ended=%q tasks=%d %v", s.endedAs, len(q.tasks), err)
	}
}

func TestRebootDispatchSkipsInactiveReboots(t *testing.T) {
	for _, status := range []string{store.RebootStatusCancelled, store.RebootStatusSent, store.RebootStatusCompleted} {
		s, host := rebootFixture(store.RebootSourceManual, false)
		s.reboot.Status = status
		agents := &fakeAgents{connected: true}
		h := newTestRebootHandler(s, host, agents, &fakeEnqueuer{})
		if err := h.dispatch(context.Background(), nil, RebootHostPayload{RebootID: "r1"}); err != nil {
			t.Fatal(err)
		}
		if s.sent || agents.sent != nil || s.endedAs != "" {
			t.Fatalf("%s: a reboot that is not queued must be left alone", status)
		}
	}
}

func TestRebootDispatchSendFailureFailsTheReboot(t *testing.T) {
	s, host := rebootFixture(store.RebootSourceManual, false)
	h := newTestRebootHandler(s, host, &fakeAgents{connected: true, err: errors.New("closed")}, &fakeEnqueuer{})
	if err := h.dispatch(context.Background(), nil, RebootHostPayload{RebootID: "r1"}); err != nil {
		t.Fatal(err)
	}
	if s.endedAs != store.RebootStatusFailed {
		t.Fatalf("ended=%q, want failed", s.endedAs)
	}
}

func TestRebootHostTaskIDsAreDistinctPerAttempt(t *testing.T) {
	ids := map[string]bool{}
	for _, id := range []string{RebootHostTaskID("r1", 0, 0), RebootHostTaskID("r1", 1, 0), RebootHostTaskID("r1", 2, 0), RebootHostTaskID("r1", 0, 1), RebootHostTaskID("r1", 1, 1)} {
		ids[id] = true
	}
	if len(ids) != 5 {
		t.Fatal("each retry needs its own task ID so a running task can enqueue the next")
	}
}

func TestRebootDispatchRefusesWhenRebootsAreTurnedOff(t *testing.T) {
	s, host := rebootFixture(store.RebootSourcePatchRun, false)
	agents := &fakeAgents{connected: true}
	h := newTestRebootHandler(s, host, agents, &fakeEnqueuer{})
	h.enabled = func(context.Context) (bool, error) { return false, nil }
	if err := h.dispatch(context.Background(), nil, RebootHostPayload{RebootID: "r1"}); err != nil {
		t.Fatal(err)
	}
	if s.sent || agents.sent != nil || s.endedAs != store.RebootStatusFailed || s.endedMsg != store.RebootsDisabledMessage {
		t.Fatalf("a reboot queued before REBOOTS_ENABLED went false was sent: sent=%v ended=%q %q", s.sent, s.endedAs, s.endedMsg)
	}

	s, host = rebootFixture(store.RebootSourcePatchRun, false)
	agents = &fakeAgents{connected: true}
	h = newTestRebootHandler(s, host, agents, &fakeEnqueuer{})
	h.enabled = func(context.Context) (bool, error) { return false, errors.New("settings unavailable") }
	if err := h.dispatch(context.Background(), nil, RebootHostPayload{RebootID: "r1"}); err == nil {
		t.Fatal("a settings read error must return an error so the task retries")
	}
	if s.sent || agents.sent != nil || s.endedAs != "" {
		t.Fatalf("a settings read error must neither send nor end the reboot: sent=%v ended=%q", s.sent, s.endedAs)
	}
}

func (f *fakeRebootStore) GuestIsPatching(context.Context, string) (bool, error) { return false, nil }

func (f *fakeRebootStore) NodeIsBusy(context.Context, string) (bool, error) { return false, nil }

func (f *fakeRebootStore) StartActions(context.Context, string) error { return nil }
