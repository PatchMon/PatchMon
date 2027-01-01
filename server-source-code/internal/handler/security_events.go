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
	EmitEvent(ctx context.Context, d *database.DB, contextHost string, ev notifications.Event)
}

// SecurityEvents raises events about new ways into PatchMon. A nil SecurityEvents raises nothing.
type SecurityEvents struct {
	db      database.DBProvider
	sink    eventSink
	log     *slog.Logger
	pending *eventSlots
}

func NewSecurityEvents(db database.DBProvider, notify *notifications.Emitter, log *slog.Logger) *SecurityEvents {
	return newSecurityEvents(db, notify, log)
}

func newSecurityEvents(db database.DBProvider, sink eventSink, log *slog.Logger) *SecurityEvents {
	return &SecurityEvents{db: db, sink: sink, log: log, pending: newEventSlots(64, 1024)}
}

// Raise sends the event in the background, after the caller's write has committed. build runs there too, with the name of the
// user with actorID, and the event's severity is replaced by the one set in Alert Lifecycle.
func (s *SecurityEvents) Raise(ctx context.Context, actorID string, build func(ctx context.Context, actor string) notifications.Event) {
	if s == nil || s.db == nil || s.sink == nil {
		return
	}
	d := s.db.DB(ctx)
	if d == nil {
		return
	}
	host := hostctx.TenantHostKey(ctx)
	if !s.pending.acquire(host) {
		if s.log != nil {
			s.log.Warn("security event dropped: too many pending", "host", host)
		}
		return
	}
	ctx = context.WithoutCancel(ctx)
	go func() {
		defer s.pending.release(host)
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		ev := build(ctx, actorName(ctx, d, actorID))
		ev.Severity = alerts.ResolveSeverity(ctx, d, ev.Type, ev.Severity)
		s.sink.EmitEvent(ctx, d, host, ev)
	}()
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
