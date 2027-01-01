package mcpserver

import (
	"context"
	"fmt"
	"runtime"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	toolFailedText   = "The tool failed because of an internal error in PatchMon. The server log has the details; a PatchMon administrator can check it."
	submitFailedText = "An internal error in PatchMon interrupted this submission, so its outcome is unknown. Call submit_selected_updates again with the same preview_id to find out. That is safe: one preview never starts more than one run. Do not create a new preview."
	methodFailedText = "The request failed because of an internal error in PatchMon."
)

type caller struct{ userID, clientID string }

// containPanics must be the last middleware added, so that it runs around all the others. The SDK runs methods on goroutines of its
// own, where a panic ends the process.
func (s *Server) containPanics(by caller) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (res mcp.Result, err error) {
			defer func() {
				p := recover()
				if p == nil {
					return
				}
				call, ok := req.GetParams().(*mcp.CallToolParamsRaw)
				if !ok || call == nil {
					s.logPanic("MCP method panicked", p, by, "method", method)
					res, err = nil, &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: methodFailedText}
					return
				}
				tool, text := call.Name, toolFailedText
				if _, known := toolScopes[tool]; !known {
					tool = "unknown"
				}
				if tool == "submit_selected_updates" {
					text = submitFailedText
				}
				s.logPanic("MCP tool panicked", p, by, "tool", tool)
				s.auditFailedTool(ctx, by, tool)
				res, err = &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil
			}()
			return next(ctx, method, req)
		}
	}
}

// logPanic leaves out the panic's value, which can hold arguments or tokens.
func (s *Server) logPanic(message string, p any, by caller, kind, name string) {
	defer func() { _ = recover() }()
	s.log.Error(message, kind, name, "user_id", by.userID, "client_id", by.clientID, "panic_type", fmt.Sprintf("%T", p), "stack", callStack())
}

func (s *Server) auditFailedTool(ctx context.Context, by caller, tool string) {
	defer func() {
		if p := recover(); p != nil {
			s.logPanic("MCP audit write panicked", p, by, "tool", tool)
		}
	}()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
	defer cancel()
	ip, _ := ctx.Value(requestIPKey{}).(string)
	e := store.MCPAuditEntry{UserID: by.userID, ActorID: by.userID, ClientID: by.clientID, Event: store.MCPEventToolFailed, Detail: tool, IP: ip}
	if _, err := store.NewMCPAdminStore(s.db).AuditClientOncePerDay(ctx, e); err != nil {
		s.log.Error("MCP audit write failed", "event", e.Event, "user_id", by.userID, "client_id", by.clientID, "error", err)
	}
}

// callStack is debug.Stack without the argument words.
func callStack() string {
	pcs := make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(3, pcs)])
	var b strings.Builder
	for {
		f, more := frames.Next()
		fmt.Fprintf(&b, "%s\n\t%s:%d\n", f.Function, f.File, f.Line)
		if !more {
			return b.String()
		}
	}
}
