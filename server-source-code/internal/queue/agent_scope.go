package queue

import (
	"log/slog"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

type taskAgents interface {
	IsConnected(apiID string) bool
	Get(apiID string) agentregistry.ConnectionInfo
}

type taskJSONSender interface {
	taskAgents
	SendJSON(apiID string, v any) error
	SendJSONScoped(apiID, scope string, v any) error
}

type taskMessageSender interface {
	taskAgents
	SendMessage(apiID string, messageType int, data []byte) error
	SendMessageScoped(apiID, scope string, messageType int, data []byte) error
}

var multiContextEnabled = hostctx.MultiContextEnabled

var logValue = strings.NewReplacer("\n", " ", "\r", " ")

// taskAgentScope reports whether apiID's agent is connected for a task of contextHost. With enforce, sends
// must use scope. contextHost is compared as the context registry matches hosts: trimmed, case-insensitive.
func taskAgentScope(reg taskAgents, apiID, contextHost string) (scope string, enforce, ok bool) {
	if !reg.IsConnected(apiID) {
		return "", false, false
	}
	if !multiContextEnabled() {
		return "", false, true
	}
	scope = reg.Get(apiID).Scope
	if !strings.EqualFold(strings.TrimSpace(scope), strings.TrimSpace(contextHost)) {
		slog.Warn("agent command not sent: the agent is not connected in the task's context",
			"api_id", logValue.Replace(apiID), "task_context", logValue.Replace(contextHost), "connection_context", logValue.Replace(scope))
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
		return reg.SendJSON(apiID, v)
	}
	return reg.SendJSONScoped(apiID, scope, v)
}

func sendMessageInTaskScope(reg taskMessageSender, apiID, contextHost string, messageType int, data []byte) error {
	scope, enforce, ok := taskAgentScope(reg, apiID, contextHost)
	if !ok {
		return agentregistry.ErrNotConnected
	}
	if !enforce {
		return reg.SendMessage(apiID, messageType, data)
	}
	return reg.SendMessageScoped(apiID, scope, messageType, data)
}
