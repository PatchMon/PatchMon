package store

import (
	"context"

	"github.com/redis/go-redis/v9"
)

// Not GETDEL: that needs Redis 6.2.
var takeOnceScript = redis.NewScript(`
local v = redis.call('GET', KEYS[1])
if v then
	redis.call('DEL', KEYS[1])
end
return v
`)

// takeOnce reads and deletes key in one step, so only one caller gets the value. A missing key is redis.Nil.
func takeOnce(ctx context.Context, rdb *redis.Client, key string) (string, error) {
	return takeOnceScript.Run(ctx, rdb, []string{key}).Text()
}
