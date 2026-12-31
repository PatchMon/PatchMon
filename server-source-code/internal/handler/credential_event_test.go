package handler

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

type sentEvent struct {
	ctxErr error
	host   string
	ev     notifications.Event
}

type sinkFunc func(sentEvent)

func (f sinkFunc) EmitEvent(ctx context.Context, _ *database.DB, host string, ev notifications.Event) {
	f(sentEvent{ctx.Err(), host, ev})
}

type hangingSink struct {
	release chan struct{}
	events  chan sentEvent
}

func (s hangingSink) EmitEvent(ctx context.Context, _ *database.DB, host string, ev notifications.Event) {
	<-s.release
	s.events <- sentEvent{ctx.Err(), host, ev}
}

func credentialHandler(p database.DBProvider, events *SecurityEvents) *AutoEnrollmentHandler {
	return NewAutoEnrollmentHandler(store.NewAutoEnrollmentStore(p), store.NewHostGroupsStore(p), store.NewHostsStore(p), store.NewSettingsStore(p), nil, slog.New(slog.DiscardHandler), nil).
		WithPermissions(store.NewPermissionsStore(p)).WithSecurityEvents(events)
}

func createCredential(ctx context.Context, h *AutoEnrollmentHandler, userID, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	ctx = context.WithValue(context.WithValue(ctx, middleware.UserIDKey, userID), middleware.UserRoleKey, "superadmin")
	h.Create(rec, req.WithContext(ctx))
	return rec
}

func nextEvent(t *testing.T, events <-chan sentEvent) sentEvent {
	t.Helper()
	select {
	case e := <-events:
		return e
	case <-time.After(10 * time.Second):
		t.Fatal("no event")
		return sentEvent{}
	}
}

func noEvent(t *testing.T, events <-chan sentEvent) {
	t.Helper()
	select {
	case e := <-events:
		t.Fatalf("unexpected event %+v", e.ev)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestANewCredentialRaisesOneEvent(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	admin := seedEditUser(t, store.NewUsersStore(d), "admin")
	events := make(chan sentEvent, 8)
	h := credentialHandler(d, newSecurityEvents(d, sinkFunc(func(e sentEvent) { events <- e }), nil))

	for name, tc := range map[string]struct{ body, title, message string }{
		"api": {`{"token_name":"Ansible\ninventory","metadata":{"integration_type":"api"},"scopes":{"host":["get","delete","get"]},"expires_at":"2099-12-31T23:59:00Z","allowed_ip_ranges":["10.0.0.0/24","10.0.1.1"]}`,
			"API Credential Created - Ansible inventory",
			`The scoped API credential "Ansible inventory" was created by ` + admin.Username + ".\nAccess: host: delete, get\nExpires: 31 December 2099, 23:59 UTC\nAllowed IP addresses: 10.0.0.0/24, 10.0.1.1"},
		"api without scopes": {`{"token_name":"a","metadata":{"integration_type":"api"}}`, "API Credential Created - a",
			`The scoped API credential "a" was created by ` + admin.Username + ".\nAccess: none\nExpires: never"},
		"gethomepage": {`{"token_name":"b","metadata":{"integration_type":"gethomepage"}}`, "API Credential Created - b",
			`The GetHomepage credential "b" was created by ` + admin.Username + ".\nAccess: dashboard statistics (read only)\nExpires: never"},
		"proxmox": {`{"token_name":"c","allowed_ip_ranges":["1","2","3","4","5","6","7"]}`, "API Credential Created - c",
			`The Proxmox LXC enrolment token "c" was created by ` + admin.Username + ".\nAccess: enrol up to 100 hosts a day\nExpires: never\nAllowed IP addresses: 1, 2, 3, 4, 5 and 2 more"},
		"direct": {`{"token_name":"d","max_hosts_per_day":7,"metadata":{"integration_type":"direct-host"}}`, "API Credential Created - d",
			`The direct host enrolment token "d" was created by ` + admin.Username + ".\nAccess: enrol up to 7 hosts a day\nExpires: never"},
	} {
		t.Run(name, func(t *testing.T) {
			rec := createCredential(context.Background(), h, admin.ID, tc.body)
			if rec.Code != http.StatusCreated {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}
			var out struct {
				Token struct {
					ID     string `json:"id"`
					Key    string `json:"token_key"`
					Secret string `json:"token_secret"`
				} `json:"token"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
			ev := nextEvent(t, events).ev
			if ev.Type != "api_credential_created" || ev.Severity != "warning" || ev.ReferenceType != "api_credential" || ev.ReferenceID != out.Token.ID {
				t.Errorf("event %+v", ev)
			}
			if ev.Title != tc.title || ev.Message != tc.message {
				t.Errorf("title %q\nmessage %q\nwant %q\n%q", ev.Title, ev.Message, tc.title, tc.message)
			}
			raw, err := json.Marshal(ev)
			if err != nil {
				t.Fatal(err)
			}
			var hash string
			if err := d.RawQueryRow(context.Background(), `SELECT token_secret FROM auto_enrollment_tokens WHERE id = $1`, out.Token.ID).Scan(&hash); err != nil {
				t.Fatal(err)
			}
			key := strings.TrimPrefix(out.Token.Key, "patchmon_ae_")
			if len(key) < 8 || len(out.Token.Secret) < 8 {
				t.Fatalf("key %d and secret %d characters", len(key), len(out.Token.Secret))
			}
			for _, private := range []string{"patchmon_ae_", key[:8], key[len(key)-8:], out.Token.Secret[:8], out.Token.Secret[len(out.Token.Secret)-8:], hash} {
				if strings.Contains(string(raw), private) {
					t.Errorf("the event holds part of the credential: %s", raw)
				}
			}
			noEvent(t, events)
		})
	}
}

func TestACredentialThatIsNotCreatedRaisesNoEvent(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	events := make(chan sentEvent, 8)
	h := credentialHandler(d, newSecurityEvents(d, sinkFunc(func(e sentEvent) { events <- e }), nil))
	if rec := createCredential(context.Background(), h, "no-such-user", `{"token_name":"a"}`); rec.Code != http.StatusInternalServerError {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := createCredential(context.Background(), h, "", `{"token_name":""}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	noEvent(t, events)
}

func TestACredentialIsCreatedWhateverHappensToItsEvent(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	hang := hangingSink{make(chan struct{}), make(chan sentEvent, 1)}
	h := credentialHandler(d, newSecurityEvents(d, hang, nil))
	ctx, cancel := context.WithCancel(context.Background())
	if rec := createCredential(ctx, h, "", `{"token_name":"a"}`); rec.Code != http.StatusCreated {
		t.Fatalf("while the notification hangs: %d %s", rec.Code, rec.Body)
	}
	cancel()
	close(hang.release)
	if e := nextEvent(t, hang.events); e.ctxErr != nil {
		t.Error("the end of the request cancelled the event")
	}
	for name, none := range map[string]*SecurityEvents{"no events": nil, "no emitter": NewSecurityEvents(d, nil, nil)} {
		if rec := createCredential(context.Background(), credentialHandler(d, none), "", `{"token_name":"a"}`); rec.Code != http.StatusCreated {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
}

func TestACredentialAlertFollowsItsSettingsAndStaysInItsContext(t *testing.T) {
	a, b := &hostctx.Entry{ID: "a", Host: "a.example", DatabaseURL: "db-a"}, &hostctx.Entry{ID: "b", Host: "b.example", DatabaseURL: "db-b"}
	dbs := map[*hostctx.Entry]*database.DB{a: pgtest.OpenEmpty(t), b: pgtest.OpenEmpty(t)}
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client, inspector := asynq.NewClient(opt), asynq.NewInspector(opt)
	defer func() { _, _ = client.Close(), inspector.Close() }()
	resolver := &hostctx.DBResolver{}
	events := NewSecurityEvents(resolver, notifications.NewEmitter(client, nil, nil), nil)
	h := credentialHandler(resolver, events)
	create := func(e *hostctx.Entry) []*asynq.TaskInfo {
		t.Helper()
		mr.FlushAll()
		ctx := hostctx.WithDB(hostctx.WithEntry(context.Background(), e), dbs[e])
		if rec := createCredential(ctx, h, "", `{"token_name":"a"}`); rec.Code != http.StatusCreated {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		for end := time.Now().Add(10 * time.Second); events.pending.pending(e.Host) > 0; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("the event is still pending")
			}
		}
		tasks, err := inspector.ListPendingTasks(notifications.QueueNotifications)
		if err != nil && !strings.Contains(err.Error(), "NOT_FOUND") && !strings.Contains(err.Error(), "not found") {
			t.Fatal(err)
		}
		return tasks
	}
	exec := func(e *hostctx.Entry, sql string) {
		t.Helper()
		if _, err := dbs[e].Exec(context.Background(), sql); err != nil {
			t.Fatal(err)
		}
	}

	for e, set := range map[*hostctx.Entry]string{a: "true, 'critical'", b: "false, 'warning'"} {
		exec(e, `DELETE FROM alert_config WHERE alert_type = 'api_credential_created'; DELETE FROM notification_routes;
			INSERT INTO alert_config (alert_type, is_enabled, default_severity, updated_at) VALUES ('api_credential_created', `+set+`, NOW());
			INSERT INTO notification_routes (destination_id, event_types) VALUES ('internal-alerts', '["api_credential_created"]')`)
	}
	if tasks := create(b); len(tasks) != 0 {
		t.Errorf("a disabled alert type sent %d notifications", len(tasks))
	}
	tasks := create(a)
	if len(tasks) != 1 {
		t.Fatalf("%d notifications", len(tasks))
	}
	pools := hostctxtest.PoolCache(hostctxtest.Registry(t, a, b), map[string]*database.DB{a.Host: dbs[a], b.Host: dbs[b]})
	if err := queue.NewNotificationDeliverHandler(nil, pools, nil, nil, nil).ProcessTask(context.Background(), asynq.NewTask(tasks[0].Type, tasks[0].Payload)); err != nil {
		t.Fatal(err)
	}
	for e, want := range map[*hostctx.Entry]string{a: "api_credential_created critical API Credential Created - a", b: ""} {
		var got string
		if err := dbs[e].RawQueryRow(context.Background(), `SELECT coalesce(string_agg(concat_ws(' ', type, severity, title), '|'), '') FROM alerts`).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("alerts of %s: %q, want %q", e.ID, got, want)
		}
	}
}
