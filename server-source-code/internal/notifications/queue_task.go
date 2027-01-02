package notifications

import (
	"encoding/json"

	"github.com/hibiken/asynq"
)

const TypeNotificationDeliver = "notification_deliver"
const QueueNotifications = "notifications"

// NotificationDeliverPayload is the asynq task payload for outbound delivery.
type NotificationDeliverPayload struct {
	Host             string `json:"host,omitempty"`
	ContextID        string `json:"context_id,omitempty"`
	DestinationID    string `json:"destination_id"`
	RouteID          string `json:"route_id"`
	ChannelType      string `json:"channel_type"`
	EventType        string `json:"event_type"`
	Severity         string `json:"severity"`
	Title            string `json:"title"`
	Message          string `json:"message"`
	ReferenceType    string `json:"reference_type"`
	ReferenceID      string `json:"reference_id"`
	EventFingerprint string `json:"event_fingerprint"`
	Delayed          bool   `json:"delayed,omitempty"`
	CancelKey        string `json:"cancel_key,omitempty"`
	EmittedAt        int64  `json:"emitted_at,omitempty"`
	// DeliveryID and After keep the messages about one thing to one destination in order.
	DeliveryID string                 `json:"delivery_id,omitempty"`
	After      string                 `json:"after,omitempty"`
	QueuedAt   int64                  `json:"queued_at,omitempty"`
	Metadata   map[string]interface{} `json:"metadata,omitempty"`
}

// NewNotificationDeliverTask builds the asynq task.
func NewNotificationDeliverTask(p NotificationDeliverPayload) (*asynq.Task, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeNotificationDeliver, b), nil
}
