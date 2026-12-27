package notifications

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// unsentLimit is how long a message at most waits for the one before it.
const unsentLimit = 30 * time.Minute

func unsentKey(deliveryID string) string { return "notif:unsent:" + deliveryID }

// orderKey names what a message of a pair (such as host_down and host_recovered) is about, or "" for other messages.
func orderKey(ev Event, destinationID string) string {
	subject := ""
	for ends, begins := range cancelPairs {
		if ev.Type == ends || ev.Type == begins {
			subject = begins
		}
	}
	refID := eventRefID(ev)
	if subject == "" || refID == "" {
		return ""
	}
	return fmt.Sprintf("notif:last:%s:%s:%s", subject, refID, destinationID)
}

// takeTurn puts p behind the last message about the same thing to the same destination.
func (e *Emitter) takeTurn(ctx context.Context, ev Event, p *NotificationDeliverPayload) {
	key := orderKey(ev, p.DestinationID)
	if e.rdb == nil || key == "" {
		return
	}
	key = tenantRedisKey(p.Host, key)
	id := uuid.NewString()
	pipe := e.rdb.TxPipeline()
	last := pipe.Get(ctx, key)
	pipe.Set(ctx, key, id, unsentLimit)
	pipe.Set(ctx, unsentKey(id), "1", unsentLimit)
	_, _ = pipe.Exec(ctx)
	p.DeliveryID, p.After, p.QueuedAt = id, last.Val(), time.Now().Unix()
}

// MustWait reports whether the message before p is still to be sent.
func MustWait(ctx context.Context, rdb *redis.Client, p NotificationDeliverPayload) bool {
	if rdb == nil || p.After == "" {
		return false
	}
	n, err := rdb.Exists(ctx, unsentKey(p.After)).Result()
	return err == nil && n > 0
}

// Settled lets the message after p go: p was sent, or never will be.
func Settled(ctx context.Context, rdb *redis.Client, p NotificationDeliverPayload) {
	if rdb == nil || p.DeliveryID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = rdb.Del(ctx, unsentKey(p.DeliveryID)).Err()
}
