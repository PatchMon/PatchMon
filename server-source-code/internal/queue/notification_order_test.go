package queue

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	goredis "github.com/redis/go-redis/v9"
)

func alertFixture(t *testing.T, hook http.HandlerFunc) *database.DB {
	t.Helper()
	srv := httptest.NewServer(hook)
	t.Cleanup(srv.Close)
	prev := outboundClient
	outboundClient = func(_ context.Context, d time.Duration) *http.Client { return &http.Client{Timeout: d} }
	t.Cleanup(func() { outboundClient = prev })
	d := pgtest.OpenEmpty(t)
	for _, q := range []string{
		`INSERT INTO notification_destinations (id, channel_type, display_name, config_encrypted, enabled, created_at, updated_at) VALUES ('hook', 'webhook', 'hook', '{"url":"` + srv.URL + `"}', true, now(), now())`,
		`INSERT INTO notification_routes (id, destination_id, event_types, min_severity, host_group_ids, host_ids, enabled, created_at, updated_at) VALUES ('route', 'hook', '["host_down", "host_recovered"]', 'informational', '[]', '[]', true, now(), now())`,
		`UPDATE alert_config SET is_enabled = true, alert_delay_seconds = NULL WHERE alert_type IN ('host_down', 'host_recovered')`,
	} {
		if _, err := d.Exec(context.Background(), q); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func hostEvent(typ, host string) notifications.Event {
	return notifications.Event{Type: typ, Severity: "critical", Title: typ + " " + host, ReferenceType: "host", ReferenceID: host, Metadata: map[string]any{"host_id": host}}
}

func TestARecoveryIsSentAfterItsAlert(t *testing.T) {
	setMultiContext(t, true)
	release := make(chan struct{})
	var mu sync.Mutex
	var sent []string
	d := alertFixture(t, func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		for _, m := range []string{"host_down h1", "host_recovered h1", "host_down h2"} {
			if !strings.Contains(string(b), m) {
				continue
			}
			if m == "host_down h1" {
				<-release
			}
			mu.Lock()
			sent = append(sent, m)
			mu.Unlock()
		}
	})
	got := func() string {
		mu.Lock()
		defer mu.Unlock()
		return strings.Join(sent, ", ")
	}
	mr, client, _ := newMiniredisClient(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	quietWorkers(t, mr.Addr(), NewNotificationDeliverHandler(d, nil, nil, rdb, discardLog()))
	letGo := sync.OnceFunc(func() { close(release) })
	t.Cleanup(letGo)
	emit := notifications.NewEmitter(client, rdb, discardLog())
	for _, ev := range []notifications.Event{hostEvent("host_down", "h1"), hostEvent("host_recovered", "h1"), hostEvent("host_down", "h2")} {
		if !emit.EmitEventChecked(t.Context(), d, "", ev) {
			t.Fatalf("%s was not queued", ev.Title)
		}
	}
	waitFor(t, "the message about the other host", func() bool { return got() == "host_down h2" })
	time.Sleep(2500 * time.Millisecond)
	if got() != "host_down h2" {
		t.Fatalf("sent %q while the first alert was still on its way", got())
	}
	letGo()
	waitFor(t, "the recovery", func() bool { return got() == "host_down h2, host_down h1, host_recovered h1" })
}

func TestARecoveryGoesOutWhenItsAlertGaveUp(t *testing.T) {
	d := alertFixture(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) })
	mr, client, inspector := newMiniredisClient(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	emit := notifications.NewEmitter(client, rdb, discardLog())
	emit.EmitEvent(t.Context(), d, "", hostEvent("host_down", "h1"))
	emit.EmitEvent(t.Context(), d, "", hostEvent("host_recovered", "h1"))
	tasks, err := inspector.ListPendingTasks(notifications.QueueNotifications)
	if err != nil {
		t.Fatal(err)
	}
	var down, up notifications.NotificationDeliverPayload
	for _, task := range tasks {
		var p notifications.NotificationDeliverPayload
		if err := json.Unmarshal(task.Payload, &p); err != nil {
			t.Fatal(err)
		}
		switch {
		case p.DestinationID != "hook":
		case p.EventType == "host_down":
			down = p
		default:
			up = p
		}
	}
	if !notifications.MustWait(t.Context(), rdb, up) || notifications.MustWait(t.Context(), rdb, down) {
		t.Fatalf("only the recovery waits: %+v, %+v", down, up)
	}
	task, _ := notifications.NewNotificationDeliverTask(down)
	if err := NewNotificationDeliverHandler(d, nil, nil, rdb, discardLog()).ProcessTask(t.Context(), task); err == nil {
		t.Fatal("the destination refuses every message")
	}
	if notifications.MustWait(t.Context(), rdb, up) {
		t.Error("the recovery waits for an alert that is out of tries")
	}
}
