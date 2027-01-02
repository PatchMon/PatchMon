package ee

import (
	"slices"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
)

func TestEveryModuleQueueIsInExactlyOnePool(t *testing.T) {
	Register(nil)
	tasks := queue.ModuleTasks()
	if len(tasks) < 4 {
		t.Fatalf("only %d module tasks registered", len(tasks))
	}
	critical, slow := queue.PoolQueues(queue.PoolCritical), queue.PoolQueues(queue.PoolSlow)
	for _, task := range tasks {
		if strings.Contains(task.Type, "workspace") {
			t.Errorf("%s: a server without workspaces would have this job too", task.Type)
		}
		_, inCritical := critical[task.Queue]
		_, inSlow := slow[task.Queue]
		if inCritical == inSlow {
			t.Errorf("%s: queue %q is in the critical pool: %v, in the slow pool: %v; want exactly one", task.Type, task.Queue, inCritical, inSlow)
		}
		if !slices.Contains([]queue.Pool{queue.PoolCritical, queue.PoolSlow, ""}, task.Pool) {
			t.Errorf("%s: unknown pool %q", task.Type, task.Pool)
		}
		if served := map[queue.Pool]bool{queue.PoolCritical: inCritical, queue.PoolSlow: inSlow}; task.Pool != "" && !served[task.Pool] {
			t.Errorf("%s asks for the %s pool, but another pool serves its queue %q", task.Type, task.Pool, task.Queue)
		}
	}
}
