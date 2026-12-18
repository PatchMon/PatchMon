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

// Get returns the refusal remembered for these credentials, if it is still current, and the
// generation it was read at; gen is empty when Redis could not be read.
func (s *AgentRefusalStore) Get(ctx context.Context, apiID, apiKey string) (r AgentRefusal, gen string, ok bool) {
	if s == nil || s.rdb == nil || apiID == "" || apiKey == "" {
		return AgentRefusal{}, "", false
	}
	rdb := s.rdb.RDB(ctx)
	if rdb == nil {
		return AgentRefusal{}, "", false
	}
	vals, err := rdb.MGet(ctx, hostctx.TenantKey(ctx, agentRefusalGenKey), hostctx.TenantKey(ctx, agentRefusalPrefix+apiID)).Result()
	if err != nil || len(vals) != 2 {
		return AgentRefusal{}, "", false
	}
	gen = genString(vals[0])
	raw, isString := vals[1].(string)
	if !isString {
		return AgentRefusal{}, gen, false
	}
	var e agentRefusalEntry
	if json.Unmarshal([]byte(raw), &e) != nil || e.Gen != gen {
		return AgentRefusal{}, gen, false
	}
	if subtle.ConstantTimeCompare([]byte(e.KeyHash), []byte(agentKeyHash(apiID, apiKey))) != 1 {
		return AgentRefusal{}, gen, false
	}
	return AgentRefusal{Body: e.Body, RetryAfter: e.RetryAfter}, gen, true
}

// Put remembers a refusal for credentials the caller has already verified, under the generation
// Get returned before the host was read, so a reset in between leaves the entry stale.
func (s *AgentRefusalStore) Put(ctx context.Context, apiID, apiKey, gen string, r AgentRefusal) {
	if s == nil || s.rdb == nil || apiID == "" || apiKey == "" || gen == "" {
		return
	}
	rdb := s.rdb.RDB(ctx)
	if rdb == nil {
		return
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
