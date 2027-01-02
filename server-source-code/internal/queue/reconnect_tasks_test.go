package queue

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
)

func TestHostSSGUpdateCheckPayloadKeepsContextAndHost(t *testing.T) {
	task, err := NewHostSSGUpdateCheckTask("tenant.example.com", "host-1", 45*time.Second)
	if err != nil {
		t.Fatalf("NewHostSSGUpdateCheckTask: %v", err)
	}
	if task.Type() != TypeSSGUpdateCheck {
		t.Errorf("type = %q, want %q", task.Type(), TypeSSGUpdateCheck)
	}
	var p SSGUpdateCheckPayload
	if err := json.Unmarshal(task.Payload(), &p); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if p.Host != "tenant.example.com" || p.HostID != "host-1" {
		t.Errorf("payload = %+v", p)
	}
	if got := tenantHostFromPayload(task.Payload()); got != "tenant.example.com" {
		t.Errorf("tenantHostFromPayload = %q, want the context host so the check runs against that context's database", got)
	}
}

func TestReconnectAgentUpdateHonoursAutoUpdateSettings(t *testing.T) {
	task, err := NewReconnectAgentUpdateTask("patchmon_abc", "tenant.example.com", 0)
	if err != nil {
		t.Fatalf("NewReconnectAgentUpdateTask: %v", err)
	}
	if task.Type() != TypeUpdateAgent {
		t.Errorf("type = %q, want %q", task.Type(), TypeUpdateAgent)
	}
	var p UpdateAgentPayload
	if err := json.Unmarshal(task.Payload(), &p); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if p.BypassSettings {
		t.Error("BypassSettings = true; a reconnect would update hosts with auto-update switched off")
	}
	if p.ApiID != "patchmon_abc" || p.Host != "tenant.example.com" {
		t.Errorf("payload = %+v", p)
	}
}

func newMiniredisClient(t *testing.T) (*miniredis.Miniredis, *asynq.Client, *asynq.Inspector) {
	t.Helper()
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	c := asynq.NewClient(opt)
	in := asynq.NewInspector(opt)
	t.Cleanup(func() { _ = c.Close(); _ = in.Close() })
	return mr, c, in
}

func TestSSGUpgradeDedupesWhilePendingAndAnArchivedTaskExpires(t *testing.T) {
	mr, client, inspector := newMiniredisClient(t)
	p := SSGUpgradePayload{HostID: "host-1", ApiID: "patchmon_abc", SSGVersion: "0.1.82"}

	first, err := NewSSGUpgradeTask(p)
	if err != nil {
		t.Fatal(err)
	}
	info, err := client.Enqueue(first)
	if err != nil {
		t.Fatalf("first enqueue: %v", err)
	}
	again, _ := NewSSGUpgradeTask(p)
	if _, err := client.Enqueue(again); !errors.Is(err, asynq.ErrDuplicateTask) && !errors.Is(err, asynq.ErrTaskIDConflict) {
		t.Fatalf("second enqueue while pending: err = %v, want it deduplicated", err)
	}

	if err := inspector.ArchiveTask(QueueCompliance, info.ID); err != nil {
		t.Fatalf("archive: %v", err)
	}
	mr.FastForward(SSGUpgradeUniqueTTL + time.Second)

	later, _ := NewSSGUpgradeTask(p)
	if _, err := client.Enqueue(later); err != nil {
		t.Fatalf("enqueue after the earlier task was archived: %v; the host would be locked out of SSG upgrades", err)
	}
}

func TestReconnectNudgesDedupePerHost(t *testing.T) {
	_, client, _ := newMiniredisClient(t)
	for _, mk := range []func(string) (*asynq.Task, error){
		func(id string) (*asynq.Task, error) {
			return NewReconnectAgentUpdateTask(id, "tenant.example.com", time.Minute)
		},
		func(id string) (*asynq.Task, error) {
			return NewHostSSGUpdateCheckTask("tenant.example.com", id, time.Minute)
		},
	} {
		a, _ := mk("one")
		if _, err := client.Enqueue(a); err != nil {
			t.Fatalf("enqueue: %v", err)
		}
		dup, _ := mk("one")
		if _, err := client.Enqueue(dup); !errors.Is(err, asynq.ErrDuplicateTask) {
			t.Errorf("repeat reconnect: err = %v, want ErrDuplicateTask", err)
		}
		other, _ := mk("two")
		if _, err := client.Enqueue(other); err != nil {
			t.Errorf("a second host was suppressed: %v", err)
		}
	}
}

func TestAnArchivedStatusRefreshDoesNotBlockTheNext(t *testing.T) {
	mr, client, inspector := newMiniredisClient(t)
	enqueue := func() (*asynq.TaskInfo, error) {
		task, err := NewRefreshIntegrationStatusTask("patchmon_abc", "ctx-a.example.com")
		if err != nil {
			t.Fatal(err)
		}
		return client.Enqueue(task)
	}
	info, err := enqueue()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := enqueue(); !errors.Is(err, asynq.ErrDuplicateTask) && !errors.Is(err, asynq.ErrTaskIDConflict) {
		t.Fatalf("second refresh while the first is pending: %v", err)
	}
	if err := inspector.ArchiveTask(QueueAgentCommands, info.ID); err != nil {
		t.Fatal(err)
	}
	mr.FastForward(refreshStatusUniqueTTL + time.Second)
	if _, err := enqueue(); err != nil {
		t.Fatalf("refresh after an archived one: %v", err)
	}
}
