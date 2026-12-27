package queue

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"

	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/netguard"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

// asksTheGuard answers every request that the client's own rules allow, without a connection.
type asksTheGuard struct {
	client *http.Client
	sent   *[]string
}

func (a asksTheGuard) RoundTrip(r *http.Request) (*http.Response, error) {
	if err := a.client.CheckRedirect(r, nil); err != nil {
		return nil, &url.Error{Op: r.Method, URL: r.URL.String(), Err: err}
	}
	*a.sent = append(*a.sent, r.URL.Host+r.URL.Path)
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
}

func TestJobsReachPrivateAddressesOnlyOutsideWorkspaces(t *testing.T) {
	var sent []string
	guarded := outboundClient
	outboundClient = func(ctx context.Context, d time.Duration) *http.Client {
		return &http.Client{Transport: asksTheGuard{guarded(ctx, d), &sent}}
	}
	netguard.Configure(false, false)
	t.Cleanup(func() { outboundClient = guarded; netguard.Configure(false, true) })
	ctx := context.Background()
	open := func() *database.DB {
		d := pgtest.OpenEmpty(t)
		for _, sql := range []string{
			`INSERT INTO install_state (id, setup_completed_at) VALUES (1, NOW())`,
			`INSERT INTO notification_destinations (id, channel_type, display_name, config_encrypted, enabled, created_at, updated_at) VALUES
				('hook', 'webhook', 'hook', '{"url":"http://10.0.0.5/hook"}', true, now(), now()),
				('ntfy', 'ntfy', 'ntfy', '{"server_url":"http://10.0.0.5","topic":"topic"}', true, now(), now()),
				('mail', 'email', 'mail', '{"smtp_host":"127.0.0.1","smtp_port":2525,"from":"a@example.test","to":"b@example.test","tls_mode":"none"}', true, now(), now())`,
			`INSERT INTO scheduled_reports (id, name, cron_expr, enabled, definition, destination_ids, created_at, updated_at)
				VALUES ('report', 'report', '0 0 1 1 *', true, '{}', '["hook","ntfy","mail"]', now(), now())`,
		} {
			if _, err := d.Exec(ctx, sql); err != nil {
				t.Fatal(err)
			}
		}
		return d
	}
	opt := asynq.RedisClientOpt{Addr: miniredis.RunT(t).Addr()}
	qc := asynq.NewClient(opt)
	defer func() { _ = qc.Close() }()

	check := func(name, host string, d, def *database.DB, pools *hostctx.PoolCache, private bool) {
		t.Run(name, func(t *testing.T) {
			sent = nil
			var logs bytes.Buffer
			log := slog.New(slog.NewTextHandler(&logs, nil))
			mux := Mux(MuxOpts{DB: def, PoolCache: pools, QueueClient: qc, Log: log})
			for _, dest := range []string{"hook", "ntfy", "mail"} {
				task, err := notifications.NewNotificationDeliverTask(notifications.NotificationDeliverPayload{Host: host, DestinationID: dest, EventType: "x", Severity: "warning", Title: "t"})
				if err != nil {
					t.Fatal(err)
				}
				err = mux.ProcessTask(ctx, task)
				var stored *string
				if err := d.RawQueryRow(ctx, `SELECT error_message FROM notification_delivery_log WHERE destination_id = $1`, dest).Scan(&stored); err != nil {
					t.Fatal(err)
				}
				blocked := err != nil && stored != nil && (*stored == notifications.DeliveryBlocked || strings.Contains(*stored, "does not connect to this address"))
				if blocked == private || dest != "mail" && (err == nil) != private {
					t.Errorf("%s: %v", dest, err)
				}
			}
			task, err := NewScheduledReportRunTask(ScheduledReportRunPayload{ReportID: "report", Host: host}, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if err := mux.ProcessTask(ctx, task); err != nil {
				t.Fatal(err)
			}
			want := []string{"10.0.0.5", "10.0.0.5", "10.0.0.5/hook", "10.0.0.5/hook"}
			if !private {
				want = nil
			}
			if slices.Sort(sent); !slices.Equal(sent, want) {
				t.Errorf("sent to %v", sent)
			}
			if blocked := strings.Count(logs.String(), "scheduled_report: send failed"); (blocked == 3) == private {
				t.Errorf("%d destinations of the report failed: %s", blocked, logs.String())
			}
		})
	}
	plain := open()
	check("plain", "", plain, plain, nil, true)
	cloud, def := open(), open()
	reg := hostctxtest.Registry(t, &hostctx.Entry{ID: "c", Host: wsAcme, DatabaseURL: "db"})
	check("cloud", wsAcme, cloud, def, hostctxtest.PoolCache(reg, map[string]*database.DB{wsAcme: cloud}), true)
	dbs := map[string]*database.DB{"": open(), wsAcme: open()}
	ws := hostctxtest.Workspaces(t, hostctxtest.NewSource(workspaceRow("a", wsAcme, hostctx.WorkspaceActive)), dbs)
	check("main", "", dbs[""], dbs[""], ws.Pools(), true)
	check("workspace", wsAcme, dbs[wsAcme], dbs[""], ws.Pools(), false)

	var logs bytes.Buffer
	if _, err := dbs[""].Exec(ctx, `UPDATE notification_destinations SET config_encrypted = '{"smtp_host":"10.0.0.5","smtp_port":25}' WHERE id = 'mail'`); err != nil {
		t.Fatal(err)
	}
	WarnRefusedMailDestinations(ctx, dbs[""], ws.Pools(), nil, slog.New(slog.NewTextHandler(&logs, nil)))
	if out := logs.String(); strings.Count(out, "will not deliver") != 1 || !strings.Contains(out, "context="+wsAcme) {
		t.Errorf("warned at start: %s", out)
	}
	if !errors.Is(netguard.ValidateMailServer(ctx, "10.0.0.5", 25), netguard.ErrBlockedAddress) {
		t.Error("a context nobody marked must count as a workspace")
	}
}
