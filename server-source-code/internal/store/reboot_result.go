package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/redis/go-redis/v9"
)

const (
	rebootResultPrefix = "reboot_result:"
	rebootResultTTL    = time.Minute
)

// RebootResult is an agent's reply to a reboot request.
type RebootResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// SetRebootResult stores an agent's reply for the process waiting on it.
func (s *IntegrationStatusStore) SetRebootResult(ctx context.Context, apiID, requestID string, result RebootResult) error {
	rdb := s.rdb.RDB(ctx)
	if rdb == nil {
		return errors.New("redis unavailable")
	}
	b, err := json.Marshal(result)
	if err != nil {
		return err
	}
	return rdb.Set(ctx, hostctx.TenantKey(ctx, rebootResultPrefix+apiID+":"+requestID), b, rebootResultTTL).Err()
}

// TakeRebootResult returns and removes an agent's reply, or nil when there is none yet.
func (s *IntegrationStatusStore) TakeRebootResult(ctx context.Context, apiID, requestID string) (*RebootResult, error) {
	rdb := s.rdb.RDB(ctx)
	if rdb == nil {
		return nil, errors.New("redis unavailable")
	}
	val, err := rdb.GetDel(ctx, hostctx.TenantKey(ctx, rebootResultPrefix+apiID+":"+requestID)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out RebootResult
	if err := json.Unmarshal(val, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
