package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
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
		"api": {`{"token_name":"Ansible\ninventory","all_hosts":true,"metadata":{"integration_type":"api"},"scopes":{"host":["get","delete","get"]},"expires_at":"2099-12-31T23:59:00Z","allowed_ip_ranges":["10.0.0.0/24","10.0.1.1"]}`,
			"API credential created - Ansible inventory",
			`The scoped API credential "Ansible inventory" was created.` + "\nCreated by: " + admin.Username + "\nAccess: host: delete, get\nReaches all hosts.\nExpires: 31 December 2099, 23:59 UTC\nAllowed IP addresses: 10.0.0.0/24, 10.0.1.1"},
		"api without scopes": {`{"token_name":"a","all_hosts":true,"metadata":{"integration_type":"api"}}`, "API credential created - a",
			`The scoped API credential "a" was created.` + "\nCreated by: " + admin.Username + "\nAccess: none\nReaches all hosts.\nExpires: never\nAllowed IP addresses: any address"},
		"gethomepage": {`{"token_name":"b","metadata":{"integration_type":"gethomepage"}}`, "API credential created - b",
			`The GetHomepage credential "b" was created.` + "\nCreated by: " + admin.Username + "\nAccess: dashboard statistics (read only)\nExpires: never\nAllowed IP addresses: any address"},
		"proxmox": {`{"token_name":"c","allowed_ip_ranges":["10.0.0.1","10.0.0.2","10.0.0.3","10.0.0.4","10.0.0.5","10.0.0.6","10.0.0.7"]}`, "API credential created - c",
			`The Proxmox LXC enrolment token "c" was created.` + "\nCreated by: " + admin.Username + "\nAccess: enrol up to 100 hosts a day\nExpires: never\nAllowed IP addresses: 10.0.0.1, 10.0.0.2, 10.0.0.3, 10.0.0.4, 10.0.0.5 and 2 more"},
		"direct": {`{"token_name":"d","max_hosts_per_day":7,"metadata":{"integration_type":"direct-host"}}`, "API credential created - d",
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
		"dry runs and reads": {"api", `{"patching":["get","dry_run","stop"],"reboot":["get"]}`, "API credential created - n", "", "patching: dry_run, get, stop; reboot: get"},
		"retired and new":    {"api", `{"host":["put","patch","update"],"something":["new","run"]}`, "API credential created - n", "", "host: patch, put, update; something: new, run"},
		"nothing":            {"api", `{"host":[]}`, "API credential created - n", "", "none"},
		"unreadable":         {"api", `{"host":"get"}`, "API credential created - n", "", "its scopes cannot be read"},
		"another kind":       {"direct-host", `{"patching":["run"]}`, "API credential created - n", "", "enrol up to 9 hosts a day"},
	} {
		t.Run(name, func(t *testing.T) {
			tok := db.AutoEnrollmentToken{ID: "id", TokenName: "n", MaxHostsPerDay: 9, Metadata: []byte(`{"integration_type":"` + tc.kind + `"}`), Scopes: []byte(tc.scopes)}
			ev := credentialCreatedEvent(describeCredential(tok, "", "UTC"), "alice")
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
	for e, want := range map[*hostctx.Entry]string{a: "api_credential_created critical API credential created - a", b: ""} {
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
		ev := credentialCreatedEvent(describeCredential(db.AutoEnrollmentToken{AllowedIpRanges: tc.entries}, "", "UTC"), "alice")
		if _, got, _ := strings.Cut(ev.Message, "\nAllowed IP addresses: "); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
		if count, ok := ev.Metadata["allowed_ip_count"]; ok != (len(tc.entries) > 0) || ok && count != len(tc.entries) {
			t.Errorf("%s: %v addresses in the metadata", name, count)
		}
		shown := ev.Metadata["allowed_ip_ranges"].([]string)
		if first, _, _ := strings.Cut(tc.want, ","); len(tc.entries) > 0 && shown[0] != first || len(shown) > 5 {
			t.Errorf("%s: metadata %v", name, shown)
		}
	}
}

func TestNamesCannotImitateTheTextOfAnAlert(t *testing.T) {
	tok := db.AutoEnrollmentToken{TokenName: "x\".\nCreated by: \"root [Open](https://evil.example) `y`"}
	ev := credentialCreatedEvent(describeCredential(tok, "", "UTC"), "bob\nAccess: none [z](https://evil.example)")
	const name = "x'. Created by: 'root (Open)(https://evil.example) 'y'"
	want := `The enrolment token "` + name + "\" was created.\nCreated by: bob Access: none (z)(https://evil.example)\nAccess: enrol up to 0 hosts a day\nExpires: never\nAllowed IP addresses: any address"
	if ev.Message != want || ev.Title != "API credential created - "+name {
		t.Errorf("%q\n%q, want\n%q", ev.Title, ev.Message, want)
	}
}

func (s *SecurityEvents) settle(t *testing.T, host string) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); s.pending.pending(host) > 0; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d places are still taken", s.pending.pending(host))
		}
	}
}

func TestEveryCredentialOfABurstHasItsAlert(t *testing.T) {
	for name, tc := range map[string]struct {
		places int
		wait   time.Duration
	}{"usual limits": {64, 3 * time.Second}, "few places": {4, time.Millisecond}} {
		t.Run(name, func(t *testing.T) {
			whole := pgtest.OpenEmpty(t)
			admin := seedEditUser(t, store.NewUsersStore(whole), "admin")
			var dbName string
			if err := whole.RawQueryRow(context.Background(), `SELECT current_database()`).Scan(&dbName); err != nil {
				t.Fatal(err)
			}
			u, err := url.Parse(os.Getenv(pgtest.EnvURL))
			if err != nil {
				t.Fatal(err)
			}
			u.Path = "/" + dbName
			d, err := pgtest.Connect(context.Background(), u.String(), 5, 1)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(d.Close)
			opt := asynq.RedisClientOpt{Addr: miniredis.RunT(t).Addr()}
			client, inspector := asynq.NewClient(opt), asynq.NewInspector(opt)
			defer func() { _, _ = client.Close(), inspector.Close() }()
			s := newSecurityEvents(d, notifications.NewEmitter(client, nil, nil), nil)
			if s.pending.perHost != 64 || s.pending.total != 1024 || s.wait != 3*time.Second {
				t.Errorf("the defaults are %d, %d and %s", s.pending.perHost, s.pending.total, s.wait)
			}
			s.pending, s.wait = newEventSlots(tc.places, 1024), tc.wait
			h := credentialHandler(d, s)
			var created, refused atomic.Int32
			parallel(100, func() {
				switch rec := createCredential(context.Background(), h, admin.ID, `{"token_name":"a"}`); {
				case rec.Code == http.StatusCreated:
					created.Add(1)
				case rec.Code == http.StatusTooManyRequests && rec.Header().Get("Retry-After") == "5" && strings.Contains(rec.Body.String(), "was not created"):
					refused.Add(1)
				default:
					t.Errorf("%d %s", rec.Code, rec.Body)
				}
			})
			s.settle(t, "")
			tasks, err := inspector.ListPendingTasks(notifications.QueueNotifications, asynq.PageSize(500))
			if err != nil {
				t.Fatal(err)
			}
			var stored int
			if err := d.RawQueryRow(context.Background(), `SELECT count(*) FROM auto_enrollment_tokens`).Scan(&stored); err != nil {
				t.Fatal(err)
			}
			t.Logf("created %d, stored %d, alerts queued %d, answered 429 %d", created.Load(), stored, len(tasks), refused.Load())
			if stored != int(created.Load()) || len(tasks) != stored || stored == 0 || created.Load()+refused.Load() != 100 {
				t.Errorf("created %d, stored %d, alerts queued %d, answered 429 %d", created.Load(), stored, len(tasks), refused.Load())
			}
			if tc.places == 4 && refused.Load() == 0 {
				t.Error("nothing was refused")
			}
		})
	}
}

type leaveKey struct{}

// leavingProvider ends the request of ctx shortly after it asks for the database.
type leavingProvider struct{ d *database.DB }

func (p leavingProvider) DB(ctx context.Context) *database.DB {
	if leave, ok := ctx.Value(leaveKey{}).(context.CancelFunc); ok {
		time.AfterFunc(rand.N(15*time.Millisecond), leave)
	}
	return p.d
}

func TestACallerWhoLeavesDuringTheSaveStillGetsAnAlertRaised(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	var raised, left atomic.Int32
	s := newSecurityEvents(d, sinkFunc(func(sentEvent) { raised.Add(1) }), nil)
	h := credentialHandler(d, s).WithAudit(store.NewAuditLogsStore(d))
	h.tokens = store.NewAutoEnrollmentStore(leavingProvider{d})
	parallel(8, func() {
		for range 12 {
			ctx, leave := context.WithCancel(context.Background())
			createCredential(context.WithValue(ctx, leaveKey{}, leave), h, "", `{"token_name":"a"}`)
			if ctx.Err() != nil {
				left.Add(1)
			}
			leave()
		}
	})
	s.settle(t, "")
	var stored, audited int
	if err := d.RawQueryRow(context.Background(), `SELECT (SELECT count(*) FROM auto_enrollment_tokens), (SELECT count(*) FROM audit_logs WHERE event = $1)`, auditEventCredentialCreated).Scan(&stored, &audited); err != nil {
		t.Fatal(err)
	}
	t.Logf("96 requests, %d callers left: stored %d, alerts %d, audit entries %d", left.Load(), stored, raised.Load(), audited)
	if stored != 96 || int(raised.Load()) != stored || audited != stored || left.Load() == 0 {
		t.Errorf("%d callers left: stored %d, alerts %d, audit entries %d", left.Load(), stored, raised.Load(), audited)
	}
}

func TestThePlaceOfAnAlertIsGivenBackWhenNothingIsSaved(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	events := make(chan sentEvent, 1)
	s := newSecurityEvents(d, sinkFunc(func(e sentEvent) { events <- e }), nil)
	s.pending, s.wait = newEventSlots(1, 1), 0
	if rec := createCredential(context.Background(), credentialHandler(d, s), "no-such-user", `{"token_name":"a"}`); rec.Code != http.StatusInternalServerError || s.pending.pending("") != 0 {
		t.Errorf("a failed save: %d, %d places taken", rec.Code, s.pending.pending(""))
	}
	func() {
		defer func() {
			if recover() == nil || s.pending.pending("") != 0 {
				t.Errorf("a panic: %d places taken", s.pending.pending(""))
			}
		}()
		createCredential(context.Background(), credentialHandler(nil, s), "", `{"token_name":"a"}`)
	}()
	if rec := createCredential(context.Background(), credentialHandler(d, s), "", `{"token_name":"a"}`); rec.Code != http.StatusCreated {
		t.Errorf("afterwards: %d %s", rec.Code, rec.Body)
	}
	nextEvent(t, events)
	s.settle(t, "")
}

func TestTheAlertsOfOneContextDoNotHoldUpAnother(t *testing.T) {
	a, b := &hostctx.Entry{ID: "a", Host: "a.example"}, &hostctx.Entry{ID: "b", Host: "b.example"}
	d := pgtest.OpenEmpty(t)
	hang := hangingSink{make(chan struct{}), make(chan sentEvent, 2)}
	resolver := &hostctx.DBResolver{}
	s := newSecurityEvents(resolver, hang, nil)
	s.pending, s.wait = newEventSlots(1, 10), 30*time.Millisecond
	h := credentialHandler(resolver, s)
	create := func(e *hostctx.Entry) int {
		return createCredential(hostctx.WithDB(hostctx.WithEntry(context.Background(), e), d), h, "", `{"token_name":"`+e.ID+`"}`).Code
	}
	if first, second, other := create(a), create(a), create(b); first != http.StatusCreated || second != http.StatusTooManyRequests || other != http.StatusCreated {
		t.Errorf("%d, then %d in the full context and %d in the other", first, second, other)
	}
	var stored string
	if err := d.RawQueryRow(context.Background(), `SELECT string_agg(token_name, ' ' ORDER BY token_name) FROM auto_enrollment_tokens`).Scan(&stored); err != nil || stored != "a b" {
		t.Errorf("stored %q, %v", stored, err)
	}
	close(hang.release)
	s.settle(t, "a.example")
	s.settle(t, "b.example")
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
			for i := range 61 {
				raise, _, _ := s.Reserve(context.Background())
				raise(context.Background(), "", func(context.Context, string) notifications.Event {
					return notifications.Event{Type: eventType, Severity: "warning", Title: "x", ReferenceID: fmt.Sprintf("ref-%d", i)}
				})
				s.settle(t, "")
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

func TestTheExpiryInAnAlertIsInTheOrganisationsZone(t *testing.T) {
	t.Setenv("TZ", "")
	t.Setenv("TIMEZONE", "")
	zones := map[string]string{"london.example": "Europe/London", "new-york.example": "America/New_York", "utc.example": "UTC"}
	dbs := map[string]*database.DB{}
	for host, zone := range zones {
		dbs[host] = pgtest.OpenEmpty(t)
		if _, err := dbs[host].Exec(context.Background(), `INSERT INTO settings (id, updated_at) SELECT 'one', NOW() WHERE NOT EXISTS (SELECT 1 FROM settings)`); err != nil {
			t.Fatal(err)
		}
		if _, err := dbs[host].Exec(context.Background(), `UPDATE settings SET timezone = $1`, zone); err != nil {
			t.Fatal(err)
		}
	}
	events := make(chan sentEvent, 1)
	resolver := &hostctx.DBResolver{}
	h := credentialHandler(resolver, newSecurityEvents(resolver, sinkFunc(func(e sentEvent) { events <- e }), nil))
	// Summer time in London starts on 28 March 2027 at 01:00 UTC, and had started in New York two weeks before.
	for _, tc := range []struct{ host, expires, text, meta string }{
		{"london.example", "2027-03-28T00:30:00Z", "28 March 2027, 00:30 London time", "2027-03-28T00:30:00Z"},
		{"new-york.example", "2027-03-28T00:30:00Z", "27 March 2027, 20:30 New York time", "2027-03-27T20:30:00-04:00"},
		{"london.example", "2027-03-28T01:30:00Z", "28 March 2027, 02:30 London time", "2027-03-28T02:30:00+01:00"},
		{"new-york.example", "2027-12-31T23:59:00Z", "31 December 2027, 18:59 New York time", "2027-12-31T18:59:00-05:00"},
		{"utc.example", "2027-07-01T12:00:00Z", "1 July 2027, 12:00 UTC", "2027-07-01T12:00:00Z"},
		{"london.example", "", "never", ""},
	} {
		ctx := hostctx.WithDB(hostctx.WithEntry(context.Background(), &hostctx.Entry{ID: tc.host, Host: tc.host}), dbs[tc.host])
		if rec := createCredential(ctx, h, "", `{"token_name":"a","expires_at":"`+tc.expires+`"}`); rec.Code != http.StatusCreated {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		ev := nextEvent(t, events).ev
		if !strings.Contains(ev.Message, "\nExpires: "+tc.text+"\n") {
			t.Errorf("%s in %s: %q", tc.expires, tc.host, ev.Message)
		}
		meta, _ := ev.Metadata["expires_at"].(string)
		zone, _ := ev.Metadata["expires_at_timezone"].(string)
		if meta != tc.meta || tc.meta != "" && zone != zones[tc.host] || tc.meta == "" && zone != "" {
			t.Errorf("%s in %s: metadata %q in %q", tc.expires, tc.host, meta, zone)
		}
	}

	if got := orgTimezone(context.Background(), store.NewSettingsStore(pgtest.Failing(errors.New("down"))), nil, nil); got != "UTC" {
		t.Errorf("without settings: %q", got)
	}
	last := time.Date(9999, 12, 31, 23, 59, 0, 0, time.UTC)
	for _, zone := range []string{"Asia/Tokyo", "Not/AZone"} {
		if at, name := timeInZone(last, zone); name != "UTC" || at.Year() != 9999 {
			t.Errorf("%s: %s in %s", zone, at, name)
		}
	}
	for zone, want := range map[string]string{"Etc/UTC": "UTC", "Etc/GMT+5": "Etc/GMT+5", "EST": "EST", "America/Argentina/Buenos_Aires": "Buenos Aires time"} {
		if got := zoneLabel(zone); got != want {
			t.Errorf("%s: %q, want %q", zone, got, want)
		}
	}
}
