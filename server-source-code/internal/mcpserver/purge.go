package mcpserver

import (
	"context"
	"sync"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const purgeInterval = 10 * time.Minute

type purgeThrottle struct {
	mu   sync.Mutex
	last map[string]time.Time
}

func (p *purgeThrottle) due(key string, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.last == nil {
		p.last = map[string]time.Time{}
	}
	if last, ok := p.last[key]; ok && now.Sub(last) < purgeInterval {
		return false
	}
	p.last[key] = now
	return true
}

func (s *Server) purge(ctx context.Context) {
	if !s.purges.due(hostctx.TenantHostKey(ctx), time.Now()) {
		return
	}
	if err := store.NewMCPOAuthStore(s.db).Conn(ctx).Purge(ctx); err != nil {
		s.log.Warn("MCP retention purge failed", "error", err)
	}
}
