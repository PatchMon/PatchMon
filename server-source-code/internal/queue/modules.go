package queue

import "github.com/hibiken/asynq"

// ModuleTask is a task type an Enterprise module handles on its own queue.
type ModuleTask struct {
	Type    string
	Queue   string
	Weight  int
	Handler func(MuxOpts) asynq.Handler
}

var moduleTasks []ModuleTask

// RegisterModuleTask adds a module task; only ee.Register calls it, before NewServer and Mux.
func RegisterModuleTask(t ModuleTask) {
	moduleTasks = append(moduleTasks, t)
}

// ResolveDBForHost returns the context-scoped ctx and database for a module task's host.
var ResolveDBForHost = resolveDBForHost
