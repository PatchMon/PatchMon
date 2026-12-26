package queue

import (
	"context"
	"errors"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/netguard"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
)

func TestSavedMailDestinationsUseTheOutboundGuard(t *testing.T) {
	const cfg = `{"smtp_host":"127.0.0.1","smtp_port":1,"from":"a@example.com","to":"b@example.com","tls_mode":"none"}`
	alert := (&NotificationDeliverHandler{}).sendEmail(context.Background(), cfg, notifications.NotificationDeliverPayload{})
	report := sendScheduledEmail(context.Background(), nil, cfg, "s", "<p>x</p>", "")
	for name, err := range map[string]error{"alert": alert, "scheduled report": report} {
		if !errors.Is(err, netguard.ErrBlockedAddress) {
			t.Errorf("%s: got %v, want ErrBlockedAddress", name, err)
		}
	}
}
