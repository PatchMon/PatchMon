package queue

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
)

func TestQueuedContentStaysInItsContext(t *testing.T) {
	const host = "acme.example"
	d := pgtest.OpenEmpty(t)
	reg := hostctxtest.Registry(t, &hostctx.Entry{ID: "b", Host: host, DatabaseURL: "db-b"})
	pools := hostctxtest.PoolCache(reg, map[string]*database.DB{host: d})
	ctx := context.Background()
	h := NewNotificationDeliverHandler(nil, pools, nil, nil, nil)
	for id, want := range map[string]int{"a": 0, "b": 1, "": 1} {
		title := "from context " + id
		task, err := notifications.NewNotificationDeliverTask(notifications.NotificationDeliverPayload{
			Host: host, ContextID: id, DestinationID: "internal-alerts", EventType: "moved_" + id, Severity: "warning", Title: title, Message: "m",
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := h.ProcessTask(ctx, task); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := d.RawQueryRow(ctx, `SELECT count(*) FROM alerts WHERE title = $1`, title).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != want {
			t.Errorf("queued by %q: %d alerts, want %d", id, n, want)
		}
	}

	for id, want := range map[string]bool{"a": false, "b": true, "": true} {
		ran := false
		apply := NewPendingApplyHandler(nil, pools, nil, nil, func(context.Context, PendingApplyPayload) error { ran = true; return nil }, nil)
		b, _ := json.Marshal(PendingApplyPayload{Host: host, ContextID: id, ActorID: "u", IPAddress: "192.0.2.1"})
		if err := apply.ProcessTask(ctx, asynq.NewTask(TypePendingApply, b)); err != nil {
			t.Fatal(err)
		}
		if ran != want {
			t.Errorf("pending apply queued by %q: ran = %v, want %v", id, ran, want)
		}
	}
}

func TestWebhookFailureStoresNoURL(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = c.Write([]byte("SSH-2.0-banner\r\n"))
			_ = c.Close()
		}
	}()
	prev := outboundClient
	defer func() { outboundClient = prev }()

	d := pgtest.OpenEmpty(t)
	ctx := context.Background()
	add := func(id, channel, cfg string) {
		t.Helper()
		var got string
		if err := d.RawQueryRow(ctx, `INSERT INTO notification_destinations (id, channel_type, display_name, config_encrypted, enabled, created_at, updated_at)
			VALUES ($1, $2, $1, $3, true, now(), now()) RETURNING id`, id, channel, cfg).Scan(&got); err != nil {
			t.Fatal(err)
		}
	}
	base := "http://" + ln.Addr().String()
	add("hook", "webhook", `{"url":"`+base+`/services/s3cr3t?k=s3cr3t"}`)
	add("ntfy", "ntfy", `{"server_url":"`+base+`/s3cr3t","topic":"t"}`)
	for _, guarded := range []bool{false, true} {
		want := notifications.DeliveryUnreachable
		outboundClient = func(_ context.Context, d time.Duration) *http.Client { return &http.Client{Timeout: d} }
		if guarded {
			want, outboundClient = notifications.DeliveryBlocked, prev
		}
		for _, dest := range []string{"hook", "ntfy"} {
			var logs bytes.Buffer
			h := NewNotificationDeliverHandler(d, nil, nil, nil, slog.New(slog.NewTextHandler(&logs, nil)))
			task, _ := notifications.NewNotificationDeliverTask(notifications.NotificationDeliverPayload{DestinationID: dest, EventType: "x", Severity: "warning", Title: "t"})
			err := h.ProcessTask(ctx, task)
			if err == nil || err.Error() != want {
				t.Errorf("%s: task error %v", dest, err)
			}
			var stored string
			if err := d.RawQueryRow(ctx, `SELECT error_message FROM notification_delivery_log WHERE destination_id = $1 ORDER BY created_at DESC LIMIT 1`, dest).Scan(&stored); err != nil {
				t.Fatal(err)
			}
			if stored != want {
				t.Errorf("%s: stored %q, want %q", dest, stored, want)
			}
			if s := logs.String(); strings.Contains(s, "s3cr3t") || !strings.Contains(s, "127.0.0.1: ") {
				t.Errorf("%s: server log %s", dest, s)
			}
		}
		if err := sendScheduledWebhook(ctx, `{"url":"`+base+`/s3cr3t"}`, "s", "h", "c"); err == nil || err.Error() != want {
			t.Errorf("scheduled webhook: %v", err)
		}
		if err := sendScheduledNtfy(ctx, `{"server_url":"`+base+`","topic":"t"}`, "s", "h", "c"); err == nil || err.Error() != want {
			t.Errorf("scheduled ntfy: %v", err)
		}
	}
}

func TestEmittedNotificationsCarryTheirContext(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client := asynq.NewClient(opt)
	defer func() { _ = client.Close() }()
	inspector := asynq.NewInspector(opt)
	defer func() { _ = inspector.Close() }()
	emit := notifications.NewEmitter(client, nil, nil)
	ctx := hostctx.WithEntry(context.Background(), &hostctx.Entry{ID: "a", Host: "acme.example"})
	ev := notifications.Event{Type: "host_down", Severity: "critical", Title: "t", ReferenceType: "host", ReferenceID: "h"}
	emit.EmitEvent(ctx, d, "acme.example", ev)
	if err := emit.EnqueueToDestination(ctx, d, "acme.example", "internal-alerts", ev); err != nil {
		t.Fatal(err)
	}
	var tasks []*asynq.TaskInfo
	for _, list := range []func(string, ...asynq.ListOption) ([]*asynq.TaskInfo, error){inspector.ListPendingTasks, inspector.ListScheduledTasks} {
		got, err := list(notifications.QueueNotifications)
		if err != nil {
			t.Fatal(err)
		}
		tasks = append(tasks, got...)
	}
	if len(tasks) != 2 {
		t.Fatalf("%d tasks queued, want one per path", len(tasks))
	}
	for _, task := range tasks {
		var p notifications.NotificationDeliverPayload
		if err := json.Unmarshal(task.Payload, &p); err != nil || p.ContextID != "a" {
			t.Errorf("payload context %q, %v", p.ContextID, err)
		}
	}
}
