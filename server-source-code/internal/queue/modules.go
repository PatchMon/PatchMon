package queue

import (
	"slices"
	"time"

	"github.com/hibiken/asynq"
)

// ModuleTask is a task type an Enterprise module handles, on its own queue or one of queueTable.
type ModuleTask struct {
	Type  string
	Queue string
	// Pool serves the module's own queue; empty means PoolSlow. Tasks sharing a queue must agree.
	Pool    Pool
	Weight  int
	Handler func(MuxOpts) asynq.Handler
	Cron    string
	Unique  time.Duration
}

func (t ModuleTask) pool() Pool {
	if t.Pool == "" {
		return PoolSlow
	}
	return t.Pool
}

var moduleTasks []ModuleTask

// ModuleTasks returns the registered module tasks.
func ModuleTasks() []ModuleTask { return slices.Clone(moduleTasks) }

// RegisterModuleTask adds a module task; only ee.Register calls it, before NewWorkers and Mux.
func RegisterModuleTask(t ModuleTask) {
	moduleTasks = append(moduleTasks, t)
}

// ResolveDBForHost returns the context-scoped ctx and database for a module task's host.
var ResolveDBForHost = resolveDBForHost

func registerModuleSchedules(scheduler interface {
	Register(cronspec string, task *asynq.Task, opts ...asynq.Option) (string, error)
}) error {
	for _, t := range moduleTasks {
		if t.Cron == "" {
			continue
		}
		opts := []asynq.Option{asynq.Queue(t.Queue), asynq.MaxRetry(0), asynq.Retention(AutomationRetention)}
		if t.Unique > 0 {
			opts = append(opts, asynq.Unique(t.Unique))
		}
		if _, err := scheduler.Register(t.Cron, asynq.NewTask(t.Type, nil), opts...); err != nil {
			return err
		}
	}
	return nil
}
