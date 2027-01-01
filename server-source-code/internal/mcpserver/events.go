package mcpserver

import (
	"context"
	"fmt"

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
	name, id := clean(c.Name, capName), clean(c.ID, capValue)
	msg := fmt.Sprintf("The MCP client \"%s\" was registered by %s.", name, actor)
	if source == SourceMetadataDocument {
		msg = fmt.Sprintf("The MCP client \"%s\" was added from its metadata document when %s first connected it.", name, actor)
	}
	return notifications.Event{
		Type:          eventClientAdded,
		Severity:      "warning",
		Title:         "MCP Client Added - " + name,
		Message:       msg + "\nClient ID: " + id,
		ReferenceType: "mcp_client",
		ReferenceID:   id,
		Metadata: map[string]interface{}{
			"client_id":   id,
			"client_name": name,
			"source":      source,
			"user_id":     actorID,
			"username":    actor,
		},
	}
}
