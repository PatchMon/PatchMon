package server

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"

	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
)

// deliverAlert waits for the one notification in the queue, delivers it and returns the alert it became.
func (r *signInRig) deliverAlert() (alertType, title, message string) {
	r.t.Helper()
	var tasks []*asynq.TaskInfo
	for end := time.Now().Add(10 * time.Second); len(tasks) == 0 && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		tasks, _ = r.queue.ListPendingTasks(notifications.QueueNotifications)
	}
	if len(tasks) != 1 {
		r.t.Fatalf("%d notifications in the queue", len(tasks))
	}
	if err := queue.NewNotificationDeliverHandler(r.d, nil, nil, nil, nil).ProcessTask(context.Background(), asynq.NewTask(tasks[0].Type, tasks[0].Payload)); err != nil {
		r.t.Fatal(err)
	}
	if err := r.queue.DeleteTask(notifications.QueueNotifications, tasks[0].ID); err != nil {
		r.t.Fatal(err)
	}
	if err := r.d.RawQueryRow(context.Background(), `DELETE FROM alerts RETURNING type, title, message`).Scan(&alertType, &title, &message); err != nil {
		r.t.Fatal(err)
	}
	return alertType, title, message
}

func TestANewCredentialReachesTheAlertsPageThroughTheRouter(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{link: "off", notify: true})
	r.exec(`INSERT INTO role_permissions (id, role, can_manage_settings, updated_at, can_view_hosts, can_view_packages) VALUES ($1, 'settings', true, NOW(), true, true)`, uuid.NewString())
	_, admin := r.signedIn(account{name: "adam", role: "admin"})
	_, settings := r.signedIn(account{name: "sam", role: "settings"})
	r.exec(`DELETE FROM notification_routes WHERE NOT event_types @> '["api_credential_created"]'`)
	for _, c := range []struct {
		scopes              map[string]any
		title, first, scope string
	}{
		{map[string]any{"patching": []string{"get", "run"}}, "API credential that can start patching created - api", "This credential can start patching.\n", "patching: get, run"},
		{map[string]any{"reboot": []string{"run"}}, "API credential that can reboot hosts created - api", "This credential can reboot hosts.\n", "reboot: run"},
		{map[string]any{"patching": []string{"run"}, "reboot": []string{"run"}}, "API credential that can start patching and reboot hosts created - api", "This credential can start patching and reboot hosts.\n", "patching: run; reboot: run"},
		{map[string]any{"patching": []string{"get", "dry_run", "stop"}}, "API Credential Created - api", "", "patching: dry_run, get, stop"},
	} {
		if _, code, body := settings.issueToken("api", map[string]any{"scopes": c.scopes}); code != http.StatusForbidden {
			t.Errorf("%v by a role that may not patch or reboot: %d %s", c.scopes, code, body)
		}
		if _, code, body := admin.issueToken("api", map[string]any{"scopes": c.scopes}); code != http.StatusCreated {
			t.Fatalf("%v: %d %s", c.scopes, code, body)
		}
		kind, title, message := r.deliverAlert()
		want := c.first + "The scoped API credential \"api\" was created.\nCreated by: adam\nAccess: " + c.scope + "\nReaches all hosts.\n"
		if kind != "api_credential_created" || title != c.title || !strings.HasPrefix(message, want) {
			t.Errorf("%v: %s %q %q, want %q %q", c.scopes, kind, title, message, c.title, want)
		}
	}
}

func TestARegisteredMCPClientReachesTheAlertsPageThroughTheRouter(t *testing.T) {
	t.Setenv("MCP_ENABLED", "true")
	t.Setenv("MCP_ISSUER_URL", "https://example.com")
	t.Setenv("MCP_SECRET", strings.Repeat("s", 48))
	r := newSignInRig(t, signInRigOptions{link: "off", notify: true})
	_, admin := r.signedIn(account{name: "adam", role: "admin"})
	r.exec(`DELETE FROM notification_routes WHERE NOT event_types @> '["mcp_client_added"]'`)
	if rec := admin.do(http.MethodPost, "/api/v1/mcp/clients", map[string]any{"id": "codex", "name": "Codex", "redirect_uris": []string{"http://localhost/callback"}}); rec.Code != http.StatusCreated {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if kind, title, message := r.deliverAlert(); kind != "mcp_client_added" || title != "MCP Client Added - Codex" || message != "The MCP client \"Codex\" was registered.\nRegistered by: adam\nClient ID: codex" {
		t.Errorf("%s %q %q", kind, title, message)
	}
}
