package queue

import (
	"errors"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestTheDeliveryLogKeepsAShortAnswer(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	if _, err := d.Exec(t.Context(), `INSERT INTO notification_destinations (id, channel_type, display_name, config_encrypted) VALUES ('d', 'webhook', 'd', '')`); err != nil {
		t.Fatal(err)
	}
	h := &NotificationDeliverHandler{}
	p := notifications.NotificationDeliverPayload{DestinationID: "d", EventType: "test"}
	h.logDelivery(t.Context(), d, p, "failed", errors.New(strings.Repeat("é", 50000)), "")
	h.logDelivery(t.Context(), d, p, "sent", nil, "")
	var rows, bytes int
	if err := d.RawQueryRow(t.Context(), `SELECT COUNT(*), MAX(octet_length(error_message)) FROM notification_delivery_log`).Scan(&rows, &bytes); err != nil || rows != 2 || bytes != 1024 {
		t.Errorf("%d rows, %d bytes, %v", rows, bytes, err)
	}
}
