package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/alicebob/miniredis/v2"
	"github.com/gorilla/websocket"
	goredis "github.com/redis/go-redis/v9"
)

type movingSource struct {
	mu    sync.Mutex
	entry hostctx.Entry
}

func (s *movingSource) set(e hostctx.Entry) {
	s.mu.Lock()
	s.entry = e
	s.mu.Unlock()
}

func (s *movingSource) Entries(context.Context) ([]*hostctx.Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.entry
	return []*hostctx.Entry{&e}, nil
}

func (s *movingSource) CustomDomains(context.Context) ([]hostctx.CustomDomain, []string, error) {
	return nil, nil, nil
}

func TestAgentsOfTheOldContextAreDisconnectedWhenAHostnameMoves(t *testing.T) {
	const host = "acme.example"
	for k, v := range map[string]string{"ENV_FILE": "/nonexistent", "DATABASE_URL": pgtest.URL(t), "JWT_SECRET": "router-test-secret-0123456789abcdef",
		"AI_ENCRYPTION_KEY": "router-test-encryption-key-0123456", "APP_ENV": "development"} {
		t.Setenv(k, v)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	d := pgtest.OpenEmpty(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: miniredis.RunT(t).Addr()})
	defer func() { _ = rdb.Close() }()
	src := &movingSource{}
	src.set(hostctx.Entry{ID: "a", Host: host, DatabaseURL: "db-a"})
	ctx := context.Background()
	reg, err := hostctx.NewRegistryFromSource(ctx, src, nil)
	if err != nil {
		t.Fatal(err)
	}
	pools := hostctxtest.PoolCache(reg, map[string]*database.DB{host: d})
	agents := agentregistry.New()
	NewRouter(ctx, cfg, d, rdb, agents, nil, nil, reg, pools, nil, nil, nil, nil, nil)

	conns := make(chan *websocket.Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil); err == nil {
			conns <- c
		}
	}))
	defer srv.Close()
	agent, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = agent.Close() }()
	agents.Register("api-a", true, host)
	agents.SetConnection("api-a", <-conns)

	if _, err := pools.GetOrCreate(ctx, host); err != nil {
		t.Fatal(err)
	}
	src.set(hostctx.Entry{ID: "b", Host: host, DatabaseURL: "db-b"})
	if err := reg.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := pools.GetOrCreate(ctx, host); err != nil {
		t.Fatal(err)
	}
	_ = agent.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, _, err := agent.ReadMessage(); err == nil || strings.Contains(err.Error(), "timeout") {
		t.Fatalf("the old context's agent is still connected: %v", err)
	}
}
