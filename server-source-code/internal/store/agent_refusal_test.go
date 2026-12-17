package store

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

func refusalStore(t *testing.T) (*AgentRefusalStore, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return NewAgentRefusalStore(&hostctx.RedisResolver{Default: rdb}), mr
}

func genOf(s *AgentRefusalStore, ctx context.Context) string {
	_, gen, _ := s.Get(ctx, "probe", "probe")
	return gen
}

func inContext(host string) context.Context {
	return hostctx.WithEntry(context.Background(), &hostctx.Entry{Host: host})
}

func TestAgentRefusalIsRememberedPerContextAndCredentials(t *testing.T) {
	s, mr := refusalStore(t)
	a, b := inContext("a.example"), inContext("b.example")
	s.Put(a, "api-1", "key-1", genOf(s, a), AgentRefusal{Body: []byte(`{"code":"host_read_only"}`), RetryAfter: 21600})

	got, _, ok := s.Get(a, "api-1", "key-1")
	if !ok || string(got.Body) != `{"code":"host_read_only"}` || got.RetryAfter != 21600 {
		t.Fatalf("remembered refusal: %v %+v", ok, got)
	}
	if _, _, ok := s.Get(a, "api-1", "wrong-key"); ok {
		t.Fatal("a wrong API key was answered from memory")
	}
	if _, _, ok := s.Get(b, "api-1", "key-1"); ok {
		t.Fatal("another context saw the refusal")
	}
	if _, _, ok := s.Get(context.Background(), "api-1", "key-1"); ok {
		t.Fatal("a request without a context saw the refusal")
	}
	if !mr.Exists("t:a.example:license:refused:api-1") {
		t.Fatalf("key not prefixed by context: %v", mr.Keys())
	}
	if ttl := mr.TTL("t:a.example:license:refused:api-1"); ttl <= 0 || ttl > AgentRefusalTTL {
		t.Fatalf("ttl: %v", ttl)
	}
}

func TestAgentRefusalResetForgetsOnlyThatContext(t *testing.T) {
	s, _ := refusalStore(t)
	a, b := inContext("a.example"), inContext("b.example")
	r := AgentRefusal{Body: []byte(`{}`), RetryAfter: 60}
	s.Put(a, "api-1", "key-1", genOf(s, a), r)
	s.Put(b, "api-2", "key-2", genOf(s, b), r)
	s.Reset(a)
	if _, _, ok := s.Get(a, "api-1", "key-1"); ok {
		t.Fatal("refusal survived the reset of its context")
	}
	if _, _, ok := s.Get(b, "api-2", "key-2"); !ok {
		t.Fatal("reset of one context forgot another context's refusal")
	}
	s.Put(a, "api-1", "key-1", genOf(s, a), r)
	if _, _, ok := s.Get(a, "api-1", "key-1"); !ok {
		t.Fatal("refusal stored after a reset was not remembered")
	}
}

func TestAgentRefusalStoredUnderAnOlderGenerationIsIgnored(t *testing.T) {
	s, _ := refusalStore(t)
	a := inContext("a.example")
	before := genOf(s, a)
	s.Reset(a)
	s.Put(a, "api-1", "key-1", before, AgentRefusal{Body: []byte(`{}`), RetryAfter: 60})
	if _, _, ok := s.Get(a, "api-1", "key-1"); ok {
		t.Fatal("a refusal read before a reset was served after it")
	}
}

func TestAgentRefusalWithoutRedisIsANoOp(t *testing.T) {
	var s *AgentRefusalStore
	s.Put(context.Background(), "a", "k", genOf(s, context.Background()), AgentRefusal{})
	s.Reset(context.Background())
	if _, _, ok := s.Get(context.Background(), "a", "k"); ok {
		t.Fatal("nil store returned a refusal")
	}
	s = NewAgentRefusalStore(&hostctx.RedisResolver{})
	s.Put(context.Background(), "a", "k", genOf(s, context.Background()), AgentRefusal{})
	if _, _, ok := s.Get(context.Background(), "a", "k"); ok {
		t.Fatal("store without a client returned a refusal")
	}
}
