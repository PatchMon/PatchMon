package handler

import (
	"context"
	"log/slog"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/alerts"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
)

type eventSink interface {
	EmitEventChecked(ctx context.Context, d *database.DB, contextHost string, ev notifications.Event) bool
}

// SecurityEvents raises events about new ways into PatchMon. A nil SecurityEvents raises nothing.
type SecurityEvents struct {
	db      database.DBProvider
	sink    eventSink
	log     *slog.Logger
	pending *eventSlots
	// wait is how long Reserve waits for a place.
	wait time.Duration
}

func NewSecurityEvents(db database.DBProvider, notify *notifications.Emitter, log *slog.Logger) *SecurityEvents {
	return newSecurityEvents(db, notify, log)
}

func newSecurityEvents(db database.DBProvider, sink eventSink, log *slog.Logger) *SecurityEvents {
	return &SecurityEvents{db: db, sink: sink, log: log, pending: newEventSlots(64, 1024), wait: 3 * time.Second}
}

// Reserve takes the place of an event before the write that it reports, so that nothing is saved without its event. It may wait, so
// the caller must not hold a database connection. ok is false when no place came free: then the caller must not write.
//
// raise sends the event in the background, after the write has committed. build runs there too, with the name of the user with
// actorID, and the event's severity is replaced by the one set in Alert Lifecycle. release gives an unused place back, and does
// nothing after raise. The caller defers it, and calls both from one goroutine.
func (s *SecurityEvents) Reserve(ctx context.Context) (raise func(ctx context.Context, actorID string, build func(ctx context.Context, actor string) notifications.Event), release func(), ok bool) {
	raise, release = func(context.Context, string, func(context.Context, string) notifications.Event) {}, func() {}
	if s == nil || s.db == nil || s.sink == nil {
		return raise, release, true
	}
	host := hostctx.TenantHostKey(ctx)
	if !s.pending.acquireWithin(ctx, host, s.wait) {
		if s.log != nil {
			s.log.Warn("request refused: too many security events are pending", "host", host)
		}
		return raise, release, false
	}
	held := true
	release = func() {
		if held {
			held = false
			s.pending.release(host)
		}
	}
	raise = func(ctx context.Context, actorID string, build func(ctx context.Context, actor string) notifications.Event) {
		d := s.db.DB(ctx)
		if !held || d == nil {
			return
		}
		held = false
		ctx = context.WithoutCancel(ctx)
		go func() {
			defer s.pending.release(host)
			s.send(ctx, d, host, actorID, build)
		}()
	}
	return raise, release, true
}

func (s *SecurityEvents) send(ctx context.Context, d *database.DB, host, actorID string, build func(ctx context.Context, actor string) notifications.Event) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ev := build(ctx, actorName(ctx, d, actorID))
	ev.Severity = alerts.ResolveSeverity(ctx, d, ev.Type, ev.Severity)
	if !s.sink.EmitEventChecked(ctx, d, host, ev) {
		s.warn("security event was not sent to every destination", ev, host)
	}
}

// acquireWithin is acquire, trying again until limit has passed or ctx ends.
func (s *eventSlots) acquireWithin(ctx context.Context, host string, limit time.Duration) bool {
	if s.acquire(host) {
		return true
	}
	end := time.NewTimer(limit)
	defer end.Stop()
	again := time.NewTicker(20 * time.Millisecond)
	defer again.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-end.C:
			return s.acquire(host)
		case <-again.C:
			if s.acquire(host) {
				return true
			}
		}
	}
}

func (s *SecurityEvents) warn(msg string, ev notifications.Event, host string) {
	if s.log != nil {
		s.log.Warn(msg, "event_type", ev.Type, "reference_id", ev.ReferenceID, "host", host)
	}
}

func actorName(ctx context.Context, d *database.DB, id string) string {
	if id == "" {
		return "an unknown user"
	}
	if u, err := d.Queries.GetUserByID(ctx, id); err == nil && u.Username != "" {
		return u.Username
	}
	return "user " + id
}
