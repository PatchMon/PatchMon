package mcpserver

import (
	"context"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
)

const eventClientAdded = "mcp_client_added"

// EventRaiser takes the place of an event before the write that it reports. ok is false when there is none: then nothing may be
// written. raise sends the event in the background, with the name of the user with actorID. release gives an unused place back.
type EventRaiser interface {
	Reserve(ctx context.Context) (raise func(ctx context.Context, actorID string, build func(ctx context.Context, actor string) notifications.Event), release func(), ok bool)
}

func (s *Server) SetEvents(events EventRaiser) { s.events = events }

// reserveClientEvent takes the place of a new client's event. The caller must defer release, also when ok is false.
func (s *Server) reserveClientEvent(ctx context.Context) (added func(c Client, source string), release func(), ok bool) {
	if s.events == nil {
		return func(Client, string) {}, func() {}, true
	}
	raise, release, ok := s.events.Reserve(ctx)
	return func(c Client, source string) {
		user, _ := ctx.Value(middleware.UserIDKey).(string)
		raise(ctx, user, func(_ context.Context, actor string) notifications.Event {
			return clientAddedEvent(c, source, user, actor)
		})
	}, release, ok
}

// savingContext is for a write that an event reports: a caller who leaves during the commit must not turn a stored client into an
// error without an event.
func savingContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
}

func clientAddedEvent(c Client, source, actorID, actor string) notifications.Event {
	name, id, by := notifications.SafeName(clean(notifications.SafeName(c.Name), capName)), clean(c.ID, capValue), notifications.SafeName(actor)
	msg := `The MCP client "` + name + "\" was registered.\nRegistered by: " + by
	if source == SourceMetadataDocument {
		msg = `The MCP client "` + name + "\" was added from its metadata document.\n" +
			`It was added when "` + by + `" opened its sign-in page. This does not mean that access was approved.`
	}
	return notifications.Event{
		Type:          eventClientAdded,
		Severity:      "warning",
		Title:         "MCP client added - " + name,
		Message:       msg + "\nClient ID: " + notifications.SafeName(id),
		ReferenceType: "mcp_client",
		ReferenceID:   id,
		Metadata: map[string]interface{}{
			"client_id":   id,
			"client_name": name,
			"source":      source,
			"user_id":     actorID,
			"username":    by,
		},
	}
}
