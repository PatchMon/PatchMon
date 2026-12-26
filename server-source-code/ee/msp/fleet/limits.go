package fleet

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientip"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
)

const (
	limitWindow = 10 * time.Minute

	linksPerAddress   = 300
	reportsPerAddress = 3000
	callsPerCode      = 60
	callsPerMember    = 60
	linksPerContext   = 3000
	reportsPerContext = 30000
)

type tooManyError struct{ after time.Duration }

func (e *tooManyError) Error() string { return "fleet: too many requests" }

func (a *api) count(ctx context.Context, bucket, key string, limit int64) error {
	rdb := a.d.Redis.RDB(ctx)
	if rdb == nil {
		return errors.New("fleet: requests cannot be limited without Redis")
	}
	name := hostctx.TenantKey(ctx, "ratelimit:fleet-"+bucket+":"+key)
	n, err := middleware.RateLimitHit(ctx, rdb, name, limitWindow)
	if err != nil || n <= limit {
		return err
	}
	left, err := rdb.PTTL(ctx, name).Result()
	if err != nil || left <= 0 {
		left = limitWindow
	}
	return &tooManyError{after: left}
}

func addressKey(r *http.Request) string {
	raw := clientip.FromRequest(r)
	addr, err := netip.ParseAddr(raw)
	if err != nil {
		return raw
	}
	addr = addr.Unmap().WithZone("")
	if addr.Is4() {
		return addr.String()
	}
	network, _ := addr.Prefix(64)
	return network.String()
}

// countCode and countMember are called only for a code or token this home knows. Counting strangers would let them use up what the members share.
func (a *api) countCode(ctx context.Context, codeID string) error {
	if err := a.count(ctx, "code", codeID, callsPerCode); err != nil {
		return err
	}
	return a.count(ctx, "links", "all", linksPerContext)
}

func (a *api) countMember(ctx context.Context, memberID, shared string, limit int64) error {
	if err := a.count(ctx, "member-"+shared, memberID, callsPerMember); err != nil {
		return err
	}
	return a.count(ctx, shared, "all", limit)
}
