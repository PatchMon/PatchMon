package handler

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/logref"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/gorilla/websocket"
)

// OnSshProxyMessage is called when agent sends ssh_proxy_* messages.
type OnSshProxyMessage func(apiID string, msg []byte)

// OnAgentDisconnect is called when an agent's WebSocket disconnects. Used for host_down alerting.
type OnAgentDisconnect func(ctx context.Context, apiID string)

// OnAgentConnect is called when an agent's WebSocket connects. Used to resolve host_down alerts.
type OnAgentConnect func(ctx context.Context, apiID string)

// AgentWSHandler handles WebSocket connections from agents.
type AgentWSHandler struct {
	hosts             *store.HostsStore
	registry          *agentregistry.Registry
	onSshProxyMessage OnSshProxyMessage
	onDisconnect      OnAgentDisconnect
	onConnect         OnAgentConnect
	current           func(context.Context) bool
	releaseRuns       func(ctx context.Context, hostID string, active []string) (int64, error)
	upgrader          websocket.Upgrader
}

// WithRunRelease sets what is called with the active patch runs an agent names when it connects.
func WithRunRelease(f func(ctx context.Context, hostID string, active []string) (int64, error)) AgentWSHandlerOption {
	return func(h *AgentWSHandler) {
		h.releaseRuns = f
	}
}

// AgentWSHandlerOption configures AgentWSHandler.
type AgentWSHandlerOption func(*AgentWSHandler)

// WithOnAgentDisconnect sets the callback invoked when an agent disconnects.
func WithOnAgentDisconnect(f OnAgentDisconnect) AgentWSHandlerOption {
	return func(h *AgentWSHandler) {
		h.onDisconnect = f
	}
}

// WithOnAgentConnect sets the callback invoked when an agent connects.
func WithOnAgentConnect(f OnAgentConnect) AgentWSHandlerOption {
	return func(h *AgentWSHandler) {
		h.onConnect = f
	}
}

// WithCurrentContext refuses a connection whose hostname changed context while it was being set up.
func WithCurrentContext(f func(context.Context) bool) AgentWSHandlerOption {
	return func(h *AgentWSHandler) {
		h.current = f
	}
}

// NewAgentWSHandler creates a new agent WebSocket handler.
func NewAgentWSHandler(hosts *store.HostsStore, registry *agentregistry.Registry, onSshProxy OnSshProxyMessage, opts ...AgentWSHandlerOption) *AgentWSHandler {
	h := &AgentWSHandler{
		hosts:             hosts,
		registry:          registry,
		onSshProxyMessage: onSshProxy,
		upgrader: websocket.Upgrader{
			ReadBufferSize:  1024,
			WriteBufferSize: 1024,
			CheckOrigin: func(r *http.Request) bool {
				return true // Agents connect from various origins
			},
		},
	}
	for _, opt := range opts {
		opt(h)
	}
	return h
}

// Mirrors the agent's own settings in serve.go.
const (
	agentWSPongWait   = 90 * time.Second
	agentWSPingPeriod = 30 * time.Second
	agentWSWriteWait  = 10 * time.Second
)

// ServeWS handles GET /api/v1/agents/ws - upgrades to WebSocket with API key auth.
func (h *AgentWSHandler) ServeWS(w http.ResponseWriter, r *http.Request) {
	apiID := r.Header.Get("X-API-ID")
	apiKey := r.Header.Get("X-API-KEY")
	if apiID == "" || apiKey == "" {
		http.Error(w, "Missing API credentials", http.StatusUnauthorized)
		return
	}

	host := AuthenticateAgentKey(r.Context(), w, h.hosts, apiID, apiKey)
	if host == nil {
		return
	}

	// Capture request context for onConnect/onDisconnect so host DB is preserved.
	connCtx := r.Context()

	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		slog.Warn("agent ws upgrade failed", "host_id", host.ID, "error", err)
		return
	}

	// Detect secure (wss) from TLS or X-Forwarded-Proto
	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	// Label the connection with the context that owns it, so registry lookups
	// can be scoped without a database round-trip. Empty in single-context mode.
	h.registry.Register(apiID, secure, hostctx.TenantHostKey(connCtx), agentCapabilitiesHeader(r.Header.Get("X-Agent-Capabilities"))...)
	h.registry.SetConnection(apiID, conn)
	if h.current != nil && !h.current(connCtx) {
		h.registry.UnregisterConn(apiID, conn)
		_ = conn.Close()
		return
	}
	if _, gated := gatedRoute(connCtx); gated {
		if now, err := h.hosts.GetByApiID(connCtx, apiID); err == nil && now != nil && now.ReadOnlyAt != nil {
			h.registry.UnregisterConn(apiID, conn)
			_ = conn.Close()
			return
		}
	}
	if active, ok := activeRunsHeader(r.Header.Get("X-Agent-Active-Runs")); ok && h.releaseRuns != nil {
		h.releaseUnnamedRuns(connCtx, host.ID, active)
	}
	if h.onConnect != nil {
		h.onConnect(connCtx, apiID)
	}
	defer func() {
		// Registry teardown FIRST, and identity-aware. onDisconnect does up to
		// 5s of real database work while agent reconnect backoff starts at ~1s,
		// so doing the registry update afterwards let a stale teardown delete
		// the connection a reconnect had already installed. UnregisterConn
		// returns false when a newer connection owns the slot — in that case
		// the agent is demonstrably live and the disconnect side effects
		// (host_down alert, marking patch runs agent_disconnected) must not run.
		ownsTeardown := h.registry.UnregisterConn(apiID, conn)
		_ = conn.Close()
		if !ownsTeardown {
			slog.Debug("agent ws teardown superseded by reconnect", "host_id", host.ID)
			return
		}
		if h.onDisconnect != nil {
			h.onDisconnect(connCtx, apiID)
		}
	}()

	slog.Info("agent ws connected", "host_id", host.ID, logref.AgentKey, logref.Agent(apiID))

	// Configure connection
	conn.SetReadLimit(512 * 1024) // 512KB max message

	// The deadline must be armed here: a pong handler alone never fires, since
	// the server has to ping first. Cadence mirrors the agent side.
	_ = conn.SetReadDeadline(time.Now().Add(agentWSPongWait))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(agentWSPongWait))
	})
	// Chain to the default handler so the pong reply still goes out.
	defaultPingHandler := conn.PingHandler()
	conn.SetPingHandler(func(appData string) error {
		_ = conn.SetReadDeadline(time.Now().Add(agentWSPongWait))
		return defaultPingHandler(appData)
	})

	// WriteControl is the one write method gorilla documents as concurrency-safe,
	// so this need not take the registry write mutex. Registered after the
	// teardown defer so it stops first.
	pingStop := make(chan struct{})
	defer close(pingStop)
	go func() {
		t := time.NewTicker(agentWSPingPeriod)
		defer t.Stop()
		for {
			select {
			case <-pingStop:
				return
			case <-t.C:
				if err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(agentWSWriteWait)); err != nil {
					return
				}
			}
		}
	}()

	// Read loop - process messages from agent
	for {
		_, message, err := conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseAbnormalClosure) {
				slog.Debug("agent ws read error", "host_id", host.ID, "error", err)
			}
			break
		}
		_ = conn.SetReadDeadline(time.Now().Add(agentWSPongWait))

		// Forward SSH proxy messages to SSH terminal handler
		if h.onSshProxyMessage != nil {
			var msg struct {
				Type string `json:"type"`
			}
			if err := json.Unmarshal(message, &msg); err == nil {
				switch msg.Type {
				case "ssh_proxy_data", "ssh_proxy_connected", "ssh_proxy_error", "ssh_proxy_closed":
					h.onSshProxyMessage(apiID, message)
					continue
				}
			}
		}
	}
	slog.Info("agent ws disconnected", "host_id", host.ID)
}

func (h *AgentWSHandler) releaseUnnamedRuns(ctx context.Context, hostID string, active []string) {
	ctx, cancel := context.WithTimeout(ctx, agentDisconnectDBTimeout)
	defer cancel()
	switch n, err := h.releaseRuns(ctx, hostID, active); {
	case err != nil:
		slog.Warn("agent ws: could not release the patch runs the agent no longer has", "host_id", hostID, "error", err)
	case n > 0:
		slog.Info("agent ws: the agent no longer has patch runs the server waited for", "host_id", hostID, "runs", n)
	}
}

const maxNamedRuns = 32

// activeRunsHeader parses the active patch runs an agent names when it connects; "none" is an empty list. An agent
// that cannot tell sends nothing, and anything unexpected counts as nothing.
func activeRunsHeader(v string) ([]string, bool) {
	if v == "none" {
		return nil, true
	}
	ids := strings.Split(v, ",")
	if len(ids) > maxNamedRuns || slices.ContainsFunc(ids, func(id string) bool { return !isValidPatchUUID(id) }) {
		return nil, false
	}
	return ids, true
}

var agentCapabilityRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// agentCapabilitiesHeader parses the comma-separated capabilities an agent announces when it connects.
func agentCapabilitiesHeader(v string) []string {
	var out []string
	for _, c := range strings.Split(v, ",") {
		c = strings.TrimSpace(c)
		if agentCapabilityRe.MatchString(c) && !slices.Contains(out, c) && len(out) < 32 {
			out = append(out, c)
		}
	}
	return out
}
