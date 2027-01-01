package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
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

func (f sinkFunc) EmitEventChecked(ctx context.Context, _ *database.DB, host string, ev notifications.Event) bool {
	f(sentEvent{ctx.Err(), host, ev})
	return true
}

type hangingSink struct {
	release chan struct{}
	events  chan sentEvent
}

func (s hangingSink) EmitEventChecked(ctx context.Context, _ *database.DB, host string, ev notifications.Event) bool {
	<-s.release
	s.events <- sentEvent{ctx.Err(), host, ev}
	return true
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
			`The scoped API credential "Ansible inventory" was created.` + "\nCreated by: " + admin.Username + "\nAccess: host: delete, get\nReaches all hosts.\nExpires: 31 December 2099, 23:59 UTC\nAllowed IP addresses: 10.0.0.0/24, 10.0.1.1"},
		"api without scopes": {`{"token_name":"a","metadata":{"integration_type":"api"}}`, "API Credential Created - a",
			`The scoped API credential "a" was created.` + "\nCreated by: " + admin.Username + "\nAccess: none\nReaches all hosts.\nExpires: never\nAllowed IP addresses: any address"},
		"gethomepage": {`{"token_name":"b","metadata":{"integration_type":"gethomepage"}}`, "API Credential Created - b",
			`The GetHomepage credential "b" was created.` + "\nCreated by: " + admin.Username + "\nAccess: dashboard statistics (read only)\nExpires: never\nAllowed IP addresses: any address"},
		"proxmox": {`{"token_name":"c","allowed_ip_ranges":["10.0.0.1","10.0.0.2","10.0.0.3","10.0.0.4","10.0.0.5","10.0.0.6","10.0.0.7"]}`, "API Credential Created - c",
			`The Proxmox LXC enrolment token "c" was created.` + "\nCreated by: " + admin.Username + "\nAccess: enrol up to 100 hosts a day\nExpires: never\nAllowed IP addresses: 10.0.0.1, 10.0.0.2, 10.0.0.3, 10.0.0.4, 10.0.0.5 and 2 more"},
		"direct": {`{"token_name":"d","max_hosts_per_day":7,"metadata":{"integration_type":"direct-host"}}`, "API Credential Created - d",
			`The direct host enrolment token "d" was created.` + "\nCreated by: " + admin.Username + "\nAccess: enrol up to 7 hosts a day\nExpires: never\nAllowed IP addresses: any address"},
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

func TestACredentialThatCanPatchOrRebootStandsOut(t *testing.T) {
	const patch, reboot, both = "API credential that can start patching created - n", "API credential that can reboot hosts created - n", "API credential that can start patching and reboot hosts created - n"
	for name, tc := range map[string]struct{ kind, scopes, title, first, access string }{
		"patch":              {"api", `{"patching":["get","run"]}`, patch, "This credential can start patching.", "patching: get, run"},
		"reboot":             {"api", `{"reboot":["run"],"host":["get"]}`, reboot, "This credential can reboot hosts.", "host: get; reboot: run"},
		"both":               {"api", `{"reboot":["run"],"patching":["run"]}`, both, "This credential can start patching and reboot hosts.", "patching: run; reboot: run"},
		"dry runs and reads": {"api", `{"patching":["get","dry_run","stop"],"reboot":["get"]}`, "API Credential Created - n", "", "patching: dry_run, get, stop; reboot: get"},
		"retired and new":    {"api", `{"host":["put","patch","update"],"something":["new","run"]}`, "API Credential Created - n", "", "host: patch, put, update; something: new, run"},
		"nothing":            {"api", `{"host":[]}`, "API Credential Created - n", "", "none"},
		"unreadable":         {"api", `{"host":"get"}`, "API Credential Created - n", "", "its scopes cannot be read"},
		"another kind":       {"direct-host", `{"patching":["run"]}`, "API Credential Created - n", "", "enrol up to 9 hosts a day"},
	} {
		t.Run(name, func(t *testing.T) {
			tok := db.AutoEnrollmentToken{ID: "id", TokenName: "n", MaxHostsPerDay: 9, Metadata: []byte(`{"integration_type":"` + tc.kind + `"}`), Scopes: []byte(tc.scopes)}
			ev := credentialCreatedEvent(describeCredential(tok, ""), "alice")
			lines := strings.Split(ev.Message, "\n")
			if tc.first != "" {
				if lines[0] != tc.first {
					t.Errorf("first line %q", lines[0])
				}
				lines = lines[1:]
			}
			if ev.Title != tc.title || ev.Severity != "warning" || !strings.HasSuffix(lines[0], ` "n" was created.`) || lines[1] != "Created by: alice" || lines[2] != "Access: "+tc.access {
				t.Errorf("%q %q", ev.Title, ev.Message)
			}
		})
	}
}

func TestTheReachOfACredentialInWords(t *testing.T) {
	for _, tc := range []struct {
		ids, names []string
		err        error
		want       string
	}{
		{nil, nil, nil, "Reaches all hosts."},
		{[]string{}, nil, nil, "Reaches no host: it is limited to host groups, and none is set."},
		{[]string{"1", "2"}, []string{"Dev", "Web\nReaches all hosts."}, nil, `Limited to host groups: "Dev", "Web Reaches all hosts.".`},
		{[]string{"1", "2"}, []string{"Web"}, nil, "Limited to host groups: \"Web\". 1 other group no longer exists."},
		{[]string{"1", "2", "3"}, []string{"Web"}, nil, "Limited to host groups: \"Web\". 2 other groups no longer exist."},
		{[]string{"1", "2", "3", "4", "5", "6", "7"}, []string{"a", "b", "c", "d", "e", "f", "g"}, nil, `Limited to host groups: "a", "b", "c", "d", "e" and 2 more.`},
		{[]string{"1", "2"}, []string{`Dev", "Web`, "[All](https://evil.example)"}, nil, `Limited to host groups: "Dev', 'Web", "(All)(https://evil.example)".`},
		{[]string{"1"}, nil, nil, "Reaches no host: it is limited to host groups that no longer exist."},
		{[]string{"1"}, nil, errors.New("down"), "Limited to host groups."},
	} {
		if got := hostReach(tc.ids, tc.names, tc.err); got != tc.want {
			t.Errorf("%v %v %v: %q, want %q", tc.ids, tc.names, tc.err, got, tc.want)
		}
	}
}

func TestTheAlertNamesTheHostGroupsOfALimitedCredential(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	if _, err := d.Exec(context.Background(), `INSERT INTO host_groups (id, name, updated_at) VALUES ('g1', 'Web', NOW()), ('g2', 'Dev', NOW())`); err != nil {
		t.Fatal(err)
	}
	events := make(chan sentEvent, 1)
	h := credentialHandler(d, newSecurityEvents(d, sinkFunc(func(e sentEvent) { events <- e }), nil))
	if rec := createCredential(context.Background(), h, "", `{"token_name":"a","metadata":{"integration_type":"api"},"allowed_host_group_ids":["g1","g2"]}`); rec.Code != http.StatusCreated {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if ev := nextEvent(t, events).ev; !strings.Contains(ev.Message, "\nLimited to host groups: \"Dev\", \"Web\".\n") {
		t.Errorf("%q", ev.Message)
	}
	h.hostGroups = store.NewHostGroupsStore(pgtest.Failing(errors.New("down")))
	tok := db.AutoEnrollmentToken{Metadata: []byte(`{"integration_type":"api"}`), AllowedHostGroupIds: []string{"g1"}}
	if got := h.credentialReach(context.Background(), tok); got != "Limited to host groups." {
		t.Errorf("after a failed lookup: %q", got)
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

func TestARuleForAllEventsSendsTheNewAlertsOutside(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	if _, err := d.Exec(context.Background(), `INSERT INTO notification_destinations (id, channel_type, display_name) VALUES ('hook', 'webhook', 'Hook'), ('strict', 'webhook', 'Strict');
		INSERT INTO notification_routes (destination_id, event_types, min_severity) VALUES ('hook', '["*"]', 'informational'), ('strict', '["*"]', 'error')`); err != nil {
		t.Fatal(err)
	}
	opt := asynq.RedisClientOpt{Addr: miniredis.RunT(t).Addr()}
	client, inspector := asynq.NewClient(opt), asynq.NewInspector(opt)
	defer func() { _, _ = client.Close(), inspector.Close() }()
	emit := notifications.NewEmitter(client, nil, nil)
	for _, eventType := range []string{"api_credential_created", "mcp_client_added"} {
		emit.EmitEvent(context.Background(), d, "", notifications.Event{Type: eventType, Severity: "warning", ReferenceID: "x"})
	}
	tasks, err := inspector.ListPendingTasks(notifications.QueueNotifications)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, task := range tasks {
		var p notifications.NotificationDeliverPayload
		if err := json.Unmarshal(task.Payload, &p); err != nil {
			t.Fatal(err)
		}
		got[p.EventType+" "+p.DestinationID]++
	}
	want := map[string]int{"api_credential_created hook": 1, "api_credential_created internal-alerts": 1, "mcp_client_added hook": 1, "mcp_client_added internal-alerts": 1}
	if !maps.Equal(got, want) {
		t.Errorf("sent %v, want %v", got, want)
	}
}

func backwards(list []string) []string {
	slices.Reverse(list)
	return list
}

func TestTheAddressesOfACredentialInWords(t *testing.T) {
	split := func(bits, skip int) (parts []string) {
		for i := range 1 << bits {
			if i != skip {
				parts = append(parts, fmt.Sprintf("%d.%d.0.0/%d", i>>(bits-8), (i<<(16-bits))&255, bits))
			}
		}
		return parts
	}
	six := func(bits int) (parts []string) {
		for i := range 1 << bits {
			parts = append(parts, fmt.Sprintf("%x::/%d", i<<(16-bits), bits))
		}
		return parts
	}
	quarters := []string{"0.0.0.0/2", "64.0.0.0/2", "128.0.0.0/2", "192.0.0.0/2"}
	ula := []string{"fc00::/7", "fc00::/7", "fd00::/7", "fc00::1/7", "fc00::/7"}
	for name, tc := range map[string]struct {
		entries []string
		want    string
	}{
		"empty":                          {nil, "any address"},
		"all of IPv4 last":               {[]string{"10.0.0.1", "10.0.0.2", "10.0.0.3", "10.0.0.4", "10.0.0.5", "0.0.0.0/0"}, "any IPv4 address"},
		"all of IPv6":                    {[]string{"10.0.0.1", "::/0", "2001:db8::1"}, "any IPv6 address, 10.0.0.1"},
		"both":                           {[]string{"::/0", "10.0.0.1", "0.0.0.0/0"}, "any IPv4 address, any IPv6 address"},
		"IPv4 written as IPv6":           {[]string{"::ffff:0:0/96"}, "any IPv4 address"},
		"IPv4 in quarters behind IPv6":   {append(slices.Clone(ula), quarters...), "any IPv4 address, fc00::/7"},
		"three quarters behind IPv6":     {append(slices.Clone(ula), quarters[1:]...), "64.0.0.0/2, fc00::/7, 128.0.0.0/2, 192.0.0.0/2"},
		"IPv4 in 4096 parts, backwards":  {backwards(split(12, -1)), "any IPv4 address"},
		"IPv4 with one of 256 parts out": {split(8, 77), "0.0.0.0/8, 1.0.0.0/8, 2.0.0.0/8, 3.0.0.0/8, 4.0.0.0/8 and 250 more"},
		"IPv6 in 1024 parts":             {six(10), "any IPv6 address"},
		"overlapping halves":             {[]string{"0.0.0.0/1", "10.0.0.0/8", "127.255.255.255", "128.0.0.0/1"}, "any IPv4 address"},
		"each family's widest":           {[]string{"2001:db8::1", "2001:db8::2", "2001:db8::3", "2001:db8::4", "2001:db8::/32", "10.0.0.9", "10.1.2.3/8"}, "10.0.0.0/8, 2001:db8::/32, 10.0.0.9, 2001:db8::1, 2001:db8::2 and 2 more"},
		"unreadable entries":             {[]string{"[x](https://evil.example)", "10.0.0.1"}, "10.0.0.1, (x)(https://evil.example)"},
	} {
		ev := credentialCreatedEvent(describeCredential(db.AutoEnrollmentToken{AllowedIpRanges: tc.entries}, ""), "alice")
		if _, got, _ := strings.Cut(ev.Message, "\nAllowed IP addresses: "); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
		shown := ev.Metadata["allowed_ip_ranges"].([]string)
		if first, _, _ := strings.Cut(tc.want, ","); len(tc.entries) > 0 && shown[0] != first || len(shown) > 5 {
			t.Errorf("%s: metadata %v", name, shown)
		}
	}
}

func TestNamesCannotImitateTheTextOfAnAlert(t *testing.T) {
	tok := db.AutoEnrollmentToken{TokenName: "x\".\nCreated by: \"root [Open](https://evil.example) `y`"}
	ev := credentialCreatedEvent(describeCredential(tok, ""), "bob\nAccess: none [z](https://evil.example)")
	const name = "x'. Created by: 'root (Open)(https://evil.example) 'y'"
	want := `The enrolment token "` + name + "\" was created.\nCreated by: bob Access: none (z)(https://evil.example)\nAccess: enrol up to 0 hosts a day\nExpires: never\nAllowed IP addresses: any address"
	if ev.Message != want || ev.Title != "API Credential Created - "+name {
		t.Errorf("%q\n%q, want\n%q", ev.Title, ev.Message, want)
	}
}

func TestAnEventIsRaisedWithinTheRequestWhenTooManyArePending(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	var logged logBuffer
	events := make(chan sentEvent, 1)
	s := newSecurityEvents(d, sinkFunc(func(e sentEvent) { events <- e }), slog.New(slog.NewTextHandler(&logged, nil)))
	s.pending = newEventSlots(0, 0)
	if rec := createCredential(context.Background(), credentialHandler(d, s), "", `{"token_name":"a"}`); rec.Code != http.StatusCreated {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if len(events) != 1 {
		t.Fatal("the event was not raised before the answer")
	}
	ev := (<-events).ev
	if out := logged.String(); !strings.Contains(out, "too many pending") || !strings.Contains(out, "event_type=api_credential_created reference_id="+ev.ReferenceID+" host=") {
		t.Errorf("log: %s", out)
	}

	hang := hangingSink{make(chan struct{}), make(chan sentEvent, 1)}
	s = newSecurityEvents(d, hang, nil)
	s.pending, s.fullWait = newEventSlots(0, 0), 50*time.Millisecond
	if rec := createCredential(context.Background(), credentialHandler(d, s), "", `{"token_name":"a"}`); rec.Code != http.StatusCreated {
		t.Errorf("while the notification hangs: %d %s", rec.Code, rec.Body)
	}
	close(hang.release)
	nextEvent(t, hang.events)
}

type countingSink struct {
	entered atomic.Int32
	release chan struct{}
}

func (s *countingSink) EmitEventChecked(context.Context, *database.DB, string, notifications.Event) bool {
	s.entered.Add(1)
	<-s.release
	return true
}

func TestAHangingNotificationHoldsALimitedNumberOfGoroutines(t *testing.T) {
	var logged logBuffer
	sink := &countingSink{release: make(chan struct{})}
	s := newSecurityEvents(pgtest.OpenEmpty(t), sink, slog.New(slog.NewTextHandler(&logged, nil)))
	if s.waiting.perHost != 16 || s.waiting.total != 256 {
		t.Errorf("the default is %d per context and %d in all", s.waiting.perHost, s.waiting.total)
	}
	s.pending, s.waiting, s.fullWait = newEventSlots(2, 2), newEventSlots(3, 3), 200*time.Millisecond
	before := runtime.NumGoroutine()
	for range 4 {
		parallel(10, func() {
			s.Raise(context.Background(), "", func(context.Context, string) notifications.Event {
				return notifications.Event{Type: "api_credential_created", ReferenceID: "ref"}
			})
		})
	}
	if n := sink.entered.Load(); n != 5 {
		t.Errorf("%d events are being sent, want 5", n)
	}
	// The database pool may have started a few goroutines of its own.
	if n := runtime.NumGoroutine() - before; n > 15 {
		t.Errorf("%d more goroutines", n)
	}
	if n := strings.Count(logged.String(), `msg="security event dropped: too many pending" event_type=api_credential_created reference_id=ref host=`); n != 35 {
		t.Errorf("%d dropped events in the log, want 35", n)
	}
	close(sink.release)
	for end := time.Now().Add(5 * time.Second); s.pending.pending("")+s.waiting.pending("") > 0; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the slots were not given back")
		}
	}
}

func TestABurstOfCredentialsIsCompleteOnTheAlertsPage(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	if _, err := d.Exec(context.Background(), `INSERT INTO notification_destinations (id, channel_type, display_name) VALUES ('hook', 'webhook', 'Hook');
		DELETE FROM notification_routes;
		INSERT INTO notification_routes (destination_id, event_types) VALUES ('hook', '["*"]'), ('internal-alerts', '["*"]')`); err != nil {
		t.Fatal(err)
	}
	burst := func(eventType string) map[string]int {
		t.Helper()
		for {
			addr := miniredis.RunT(t).Addr()
			opt, rdb := asynq.RedisClientOpt{Addr: addr}, redis.NewClient(&redis.Options{Addr: addr})
			client, inspector := asynq.NewClient(opt), asynq.NewInspector(opt)
			t.Cleanup(func() { _, _, _ = client.Close(), inspector.Close(), rdb.Close() })
			minute := time.Now().Unix() / 60
			var logged logBuffer
			s := newSecurityEvents(d, notifications.NewEmitter(client, rdb, nil), slog.New(slog.NewTextHandler(&logged, nil)))
			s.pending = newEventSlots(0, 0)
			for i := range 61 {
				s.Raise(context.Background(), "", func(context.Context, string) notifications.Event {
					return notifications.Event{Type: eventType, Severity: "warning", Title: "x", ReferenceID: fmt.Sprintf("ref-%d", i)}
				})
			}
			if time.Now().Unix()/60 != minute {
				continue
			}
			if out := logged.String(); !strings.Contains(out, `msg="security event was not sent to every destination" event_type=`+eventType+" reference_id=ref-60 ") {
				t.Errorf("%s: the event the webhook did not get is not in the log", eventType)
			}
			tasks, err := inspector.ListPendingTasks(notifications.QueueNotifications, asynq.PageSize(500))
			if err != nil {
				t.Fatal(err)
			}
			sent := map[string]int{}
			for _, task := range tasks {
				var p notifications.NotificationDeliverPayload
				if err := json.Unmarshal(task.Payload, &p); err != nil {
					t.Fatal(err)
				}
				sent[p.DestinationID]++
				if p.DestinationID == "internal-alerts" {
					if err := queue.NewNotificationDeliverHandler(d, nil, nil, rdb, nil).ProcessTask(context.Background(), asynq.NewTask(task.Type, task.Payload)); err != nil {
						t.Fatal(err)
					}
				}
			}
			return sent
		}
	}
	for eventType, internal := range map[string]int{"api_credential_created": 61, "mcp_client_added": 61, "user_created": 60} {
		if sent := burst(eventType); sent["internal-alerts"] != internal || sent["hook"] != 60 {
			t.Errorf("%s: sent %v", eventType, sent)
		}
		var shown int
		if err := d.RawQueryRow(context.Background(), `SELECT count(*) FROM alerts WHERE type = $1`, eventType).Scan(&shown); err != nil || shown != internal {
			t.Errorf("%s: %d on the Alerts page, %v", eventType, shown, err)
		}
	}
}
