package queue

import (
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/logref"
)

type taskAgents interface {
	IsConnected(apiID string) bool
	Get(apiID string) agentregistry.ConnectionInfo
}

type taskJSONSender interface {
	taskAgents
	SendJSONWithTimeout(apiID string, v any, timeout time.Duration) error
	SendJSONScopedWithTimeout(apiID, scope string, v any, timeout time.Duration) error
}

type taskMessageSender interface {
	taskAgents
	SendMessageWithTimeout(apiID string, messageType int, data []byte, timeout time.Duration) error
	SendMessageScopedWithTimeout(apiID, scope string, messageType int, data []byte, timeout time.Duration) error
}

// taskSendTimeout bounds one send from a job, so an agent that stops reading cannot hold a worker. It must stay below
// asynq's shutdown wait of 8 seconds, or a stop returns the job to its queue while the send still goes on.
var taskSendTimeout = 5 * time.Second

// agentStalledMessage is the outcome of a job whose agent let taskSendTimeout pass.
const agentStalledMessage = "The agent did not take the message in time, so its connection was closed"

var multiContextEnabled = hostctx.MultiContextEnabled

var logValue = strings.NewReplacer("\n", " ", "\r", " ")

const (
	scopeMismatchLogEvery = 15 * time.Minute
	scopeMismatchLogKeys  = 1024
)

var scopeMismatchLogged = struct {
	sync.Mutex
	at map[string]time.Time
}{at: map[string]time.Time{}}

func warnScopeMismatch(apiID, contextHost, scope string) {
	key := apiID + "\x00" + contextHost + "\x00" + scope
	now := time.Now()
	scopeMismatchLogged.Lock()
	if last, ok := scopeMismatchLogged.at[key]; ok && now.Sub(last) < scopeMismatchLogEvery {
		scopeMismatchLogged.Unlock()
		return
	}
	if len(scopeMismatchLogged.at) >= scopeMismatchLogKeys {
		clear(scopeMismatchLogged.at)
	}
	scopeMismatchLogged.at[key] = now
	scopeMismatchLogged.Unlock()
	slog.Warn("agent command not sent: the agent is not connected in the task's context",
		logref.AgentKey, logref.Agent(apiID), "task_context", logValue.Replace(contextHost), "connection_context", logValue.Replace(scope))
}

// taskAgentScope reports whether apiID's agent is connected for a task of contextHost. With enforce, sends
// must use scope.
func taskAgentScope(reg taskAgents, apiID, contextHost string) (scope string, enforce, ok bool) {
	if !reg.IsConnected(apiID) {
		return "", false, false
	}
	if !multiContextEnabled() {
		return "", false, true
	}
	scope = reg.Get(apiID).Scope
	if !hostctx.SameContextHost(scope, contextHost) {
		warnScopeMismatch(apiID, contextHost, scope)
		return "", true, false
	}
	return scope, true, true
}

func agentInTaskScope(reg taskAgents, apiID, contextHost string) bool {
	_, _, ok := taskAgentScope(reg, apiID, contextHost)
	return ok
}

func sendJSONInTaskScope(reg taskJSONSender, apiID, contextHost string, v any) error {
	scope, enforce, ok := taskAgentScope(reg, apiID, contextHost)
	if !ok {
		return agentregistry.ErrNotConnected
	}
	if !enforce {
		return reg.SendJSONWithTimeout(apiID, v, taskSendTimeout)
	}
	return reg.SendJSONScopedWithTimeout(apiID, scope, v, taskSendTimeout)
}

func sendMessageInTaskScope(reg taskMessageSender, apiID, contextHost string, messageType int, data []byte) error {
	scope, enforce, ok := taskAgentScope(reg, apiID, contextHost)
	if !ok {
		return agentregistry.ErrNotConnected
	}
	if !enforce {
		return reg.SendMessageWithTimeout(apiID, messageType, data, taskSendTimeout)
	}
	return reg.SendMessageScopedWithTimeout(apiID, scope, messageType, data, taskSendTimeout)
}
