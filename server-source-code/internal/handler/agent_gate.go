package handler

import (
	"context"
	"net/http"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/gorilla/websocket"
)

// AgentGate answers agents whose host the licence refuses, from memory when it can.
type AgentGate struct {
	refusals *store.AgentRefusalStore
}

func NewAgentGate(refusals *store.AgentRefusalStore) *AgentGate {
	return &AgentGate{refusals: refusals}
}

type agentGateKey struct{}

type agentGatePass struct {
	gate *AgentGate
	gen  string
}

// Middleware answers a remembered refusal before any database read, and closes the route to read-only hosts.
func (g *AgentGate) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiID, apiKey := r.Header.Get("X-API-ID"), r.Header.Get("X-API-KEY")
		ref, gen, ok := g.refusals.Get(r.Context(), apiID, apiKey)
		if ok {
			license.WriteHostRefusal(w, ref.Body, ref.RetryAfter)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), agentGateKey{}, agentGatePass{gate: g, gen: gen})))
	})
}

func gatedRoute(ctx context.Context) (agentGatePass, bool) {
	p, ok := ctx.Value(agentGateKey{}).(agentGatePass)
	return p, ok
}

// refuseAgent writes a licence refusal to an agent whose credentials were verified; on a gated route a
// refusal of the whole host is remembered.
func refuseAgent(ctx context.Context, w http.ResponseWriter, apiID, apiKey string, ref *license.Refusal) {
	out := store.AgentRefusal{Body: license.HostRefusalBody(ref), RetryAfter: int(license.RefusalRetryAfter.Seconds())}
	if p, ok := gatedRoute(ctx); ok && license.WholeHost(ref) {
		p.gate.refusals.Put(ctx, apiID, apiKey, p.gen, out)
	}
	license.WriteHostRefusal(w, out.Body, out.RetryAfter)
}

func refuseReadOnlyAgent(ctx context.Context, w http.ResponseWriter, host *models.Host, apiID, apiKey string) bool {
	if host.ReadOnlyAt == nil {
		return false
	}
	if _, gated := gatedRoute(ctx); !gated {
		return false
	}
	refuseAgent(ctx, w, apiID, apiKey, license.ReadOnlyRefusal())
	return true
}

const readOnlyCloseTimeout = 5 * time.Second

// DisconnectReadOnlyAgents closes the agent connections of hosts that became read-only.
func DisconnectReadOnlyAgents(registry *agentregistry.Registry) func(scope string, hosts []store.SeatHost) {
	return func(scope string, hosts []store.SeatHost) {
		if registry == nil {
			return
		}
		msg := websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "host is read-only")
		go func() {
			for _, h := range hosts {
				_ = registry.SendMessageScopedWithTimeout(h.ApiID, scope, websocket.CloseMessage, msg, readOnlyCloseTimeout)
			}
		}()
	}
}

func readOnlyHostBody() map[string]any {
	return map[string]any{
		"error": "This host is read-only because the plan's host limit is exceeded",
		"code":  license.CodeHostReadOnly,
	}
}
