package store

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

const (
	agentRefusalPrefix = "license:refused:"
	agentRefusalGenKey = "license:refusal-gen"
)

// AgentRefusalTTL bounds how long a remembered refusal is served before the database is read again.
const AgentRefusalTTL = time.Hour

// AgentRefusal is a licence refusal remembered for one agent.
type AgentRefusal struct {
	Body       []byte
	RetryAfter int
}

type agentRefusalEntry struct {
	KeyHash    string          `json:"k"`
	Gen        string          `json:"g"`
	Body       json.RawMessage `json:"b"`
	RetryAfter int             `json:"r"`
}

// AgentRefusalStore remembers licence refusals per agent in the context's Redis keyspace.
type AgentRefusalStore struct {
	rdb *hostctx.RedisResolver
}

// NewAgentRefusalStore creates an agent refusal store.
func NewAgentRefusalStore(rdb *hostctx.RedisResolver) *AgentRefusalStore {
	return &AgentRefusalStore{rdb: rdb}
}

func agentKeyHash(apiID, apiKey string) string {
	sum := sha256.Sum256([]byte(apiID + "\x00" + apiKey))
	return hex.EncodeToString(sum[:])
}

func genString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return "0"
}

// Get returns the refusal remembered for these credentials, if it is still current.
func (s *AgentRefusalStore) Get(ctx context.Context, apiID, apiKey string) (AgentRefusal, bool) {
	if s == nil || s.rdb == nil || apiID == "" || apiKey == "" {
		return AgentRefusal{}, false
	}
	rdb := s.rdb.RDB(ctx)
	if rdb == nil {
		return AgentRefusal{}, false
	}
	vals, err := rdb.MGet(ctx, hostctx.TenantKey(ctx, agentRefusalGenKey), hostctx.TenantKey(ctx, agentRefusalPrefix+apiID)).Result()
	if err != nil || len(vals) != 2 {
		return AgentRefusal{}, false
	}
	raw, ok := vals[1].(string)
	if !ok {
		return AgentRefusal{}, false
	}
	var e agentRefusalEntry
	if json.Unmarshal([]byte(raw), &e) != nil || e.Gen != genString(vals[0]) {
		return AgentRefusal{}, false
	}
	if subtle.ConstantTimeCompare([]byte(e.KeyHash), []byte(agentKeyHash(apiID, apiKey))) != 1 {
		return AgentRefusal{}, false
	}
	return AgentRefusal{Body: e.Body, RetryAfter: e.RetryAfter}, true
}

// Put remembers a refusal for credentials the caller has already verified.
func (s *AgentRefusalStore) Put(ctx context.Context, apiID, apiKey string, r AgentRefusal) {
	if s == nil || s.rdb == nil || apiID == "" || apiKey == "" {
		return
	}
	rdb := s.rdb.RDB(ctx)
	if rdb == nil {
		return
	}
	gen, err := rdb.Get(ctx, hostctx.TenantKey(ctx, agentRefusalGenKey)).Result()
	if err != nil {
		gen = "0"
	}
	b, err := json.Marshal(agentRefusalEntry{KeyHash: agentKeyHash(apiID, apiKey), Gen: gen, Body: r.Body, RetryAfter: r.RetryAfter})
	if err != nil {
		return
	}
	_ = rdb.Set(ctx, hostctx.TenantKey(ctx, agentRefusalPrefix+apiID), b, AgentRefusalTTL).Err()
}

// Reset forgets every refusal remembered for the context.
func (s *AgentRefusalStore) Reset(ctx context.Context) {
	if s == nil || s.rdb == nil {
		return
	}
	rdb := s.rdb.RDB(ctx)
	if rdb == nil {
		return
	}
	_ = rdb.Incr(ctx, hostctx.TenantKey(ctx, agentRefusalGenKey)).Err()
}
