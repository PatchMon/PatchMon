package mcpserver

import (
	"context"

	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
)

const eventClientAdded = "mcp_client_added"

// EventRaiser sends an event in the background, for the context of ctx. build runs there too, with the name of the user with actorID.
type EventRaiser interface {
	Raise(ctx context.Context, actorID string, build func(ctx context.Context, actor string) notifications.Event)
}

func (s *Server) SetEvents(events EventRaiser) { s.events = events }

func (s *Server) clientAdded(ctx context.Context, c Client, source, actorID string) {
	if s.events == nil {
		return
	}
	s.events.Raise(ctx, actorID, func(_ context.Context, actor string) notifications.Event {
		return clientAddedEvent(c, source, actorID, actor)
	})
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
		Title:         "MCP Client Added - " + name,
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
