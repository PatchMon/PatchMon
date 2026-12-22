package accountlink

import (
	"context"
	"encoding/json"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

type cached[T any] struct {
	AsOf  time.Time `json:"as_of"`
	Value T         `json:"value"`
}

// slot names one cached answer. Its key, row and kind are sealed into the value, so it opens nowhere else.
type cacheSlot struct {
	key, field string
	row, kind  string
	keep       time.Duration
}

func readCache[T any](ctx context.Context, s *Service, install string, at cacheSlot) *cached[T] {
	rdb := s.rdb(ctx)
	if rdb == nil {
		return nil
	}
	v, err := rdb.HGet(ctx, hostctx.TenantKey(ctx, at.key), at.field).Result()
	if err != nil {
		return nil
	}
	plain, err := unseal(s.enc, install, at.row+":"+at.field, at.kind, v)
	if err != nil {
		return nil
	}
	var c cached[T]
	if json.Unmarshal([]byte(plain), &c) != nil || s.now().Sub(c.AsOf) > at.keep {
		return nil
	}
	return &c
}

func writeCache[T any](ctx context.Context, s *Service, install string, at cacheSlot, c cached[T]) {
	rdb := s.rdb(ctx)
	b, err := json.Marshal(c)
	if err != nil || rdb == nil {
		return
	}
	sealed, err := seal(s.enc, install, at.row+":"+at.field, at.kind, string(b))
	if err != nil {
		return
	}
	key := hostctx.TenantKey(ctx, at.key)
	pipe := rdb.TxPipeline()
	pipe.HSet(ctx, key, at.field, sealed)
	pipe.Expire(ctx, key, at.keep)
	if _, err := pipe.Exec(ctx); err != nil {
		s.logWarn(ctx, "account link answer not cached", err)
	}
}

func (s *Service) dropCache(ctx context.Context, keys ...string) {
	rdb := s.rdb(ctx)
	if rdb == nil {
		return
	}
	for _, key := range keys {
		rdb.Del(context.WithoutCancel(ctx), hostctx.TenantKey(ctx, key))
	}
}

func (s *Service) dropGrant(ctx context.Context, grantID string) {
	s.dropCache(ctx, keyBilling+grantID, keyTickets+grantID)
}

func (s *Service) stamp() time.Time { return s.now().UTC().Truncate(time.Second) }
