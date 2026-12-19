package queue

import (
	"time"

	"github.com/hibiken/asynq"
)

// ModuleTask is a task type an Enterprise module handles on its own queue.
type ModuleTask struct {
	Type    string
	Queue   string
	Weight  int
	Handler func(MuxOpts) asynq.Handler
	Cron    string
	Unique  time.Duration
}

var moduleTasks []ModuleTask

// RegisterModuleTask adds a module task; only ee.Register calls it, before NewServer and Mux.
func RegisterModuleTask(t ModuleTask) {
	moduleTasks = append(moduleTasks, t)
}

// ResolveDBForHost returns the context-scoped ctx and database for a module task's host.
var ResolveDBForHost = resolveDBForHost

// ForEachDB runs fn for the default database and then every context database, with ctx scoped to each.
var ForEachDB = forEachDB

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
