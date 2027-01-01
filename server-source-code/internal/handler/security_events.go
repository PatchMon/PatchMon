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
	// waiting holds the events that a request waits for because pending is full.
	waiting *eventSlots
	// fullWait is how long a request at most waits for its event when too many are pending.
	fullWait time.Duration
}

func NewSecurityEvents(db database.DBProvider, notify *notifications.Emitter, log *slog.Logger) *SecurityEvents {
	return newSecurityEvents(db, notify, log)
}

func newSecurityEvents(db database.DBProvider, sink eventSink, log *slog.Logger) *SecurityEvents {
	return &SecurityEvents{db: db, sink: sink, log: log, pending: newEventSlots(64, 1024), waiting: newEventSlots(16, 256), fullWait: 5 * time.Second}
}

// Raise sends the event in the background, after the caller's write has committed. build runs there too, with the name of the
// user with actorID, and the event's severity is replaced by the one set in Alert Lifecycle. When too many events are pending,
// the caller waits for this one for a short time. It is dropped only when too many callers wait already.
func (s *SecurityEvents) Raise(ctx context.Context, actorID string, build func(ctx context.Context, actor string) notifications.Event) {
	if s == nil || s.db == nil || s.sink == nil {
		return
	}
	d := s.db.DB(ctx)
	if d == nil {
		return
	}
	host := hostctx.TenantHostKey(ctx)
	ctx = context.WithoutCancel(ctx)
	full := !s.pending.acquire(host)
	send := func(limit time.Duration) {
		ctx, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		ev := build(ctx, actorName(ctx, d, actorID))
		if full {
			s.warn("security event: too many pending, so the request waits for this one", ev, host)
		}
		ev.Severity = alerts.ResolveSeverity(ctx, d, ev.Type, ev.Severity)
		if !s.sink.EmitEventChecked(ctx, d, host, ev) {
			s.warn("security event was not sent to every destination", ev, host)
		}
	}
	if !full {
		go func() {
			defer s.pending.release(host)
			send(30 * time.Second)
		}()
		return
	}
	if !s.waiting.acquire(host) {
		// With a cancelled context build looks nothing up, and its event still has the type and reference.
		gone, cancel := context.WithCancel(ctx)
		cancel()
		s.warn("security event dropped: too many pending", build(gone, ""), host)
		return
	}
	done := make(chan struct{})
	go func() {
		defer s.waiting.release(host)
		defer close(done)
		send(s.fullWait)
	}()
	select {
	case <-done:
	case <-time.After(s.fullWait):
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
