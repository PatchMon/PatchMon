package handler

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/gorilla/websocket"
	"github.com/hibiken/asynq"
)

func TestOidcEntryFollowsTheContext(t *testing.T) {
	a := &hostctx.Entry{ID: "a", Host: "acme.example", DatabaseURL: "db-a"}
	next := map[string]*hostctx.Entry{
		"another context":  {ID: "b", Host: "acme.example", DatabaseURL: "db-b"},
		"another database": {ID: "a", Host: "acme.example", DatabaseURL: "db-b"},
	}
	readable := store.NewSettingsStore(pgtest.OpenEmpty(t))
	closed := pgtest.OpenEmpty(t)
	unreadable := store.NewSettingsStore(closed)
	closed.Close()
	for name, moved := range next {
		for state, settings := range map[string]*store.SettingsStore{"readable": readable, "unreadable": unreadable} {
			t.Run(name+" "+state, func(t *testing.T) {
				h := &OidcHandler{cfg: &config.Config{}, settings: settings, entries: map[string]*oidcContextEntry{a.Host: {
					resolved:        &config.ResolvedOidcConfig{IssuerURL: "https://idp-a.example"},
					configuredValid: true, expiresAt: time.Now().Add(time.Hour), identity: a.Identity(),
				}}}
				if got := h.oidcIssuerURL(hostctx.WithEntry(context.Background(), a)); got != "https://idp-a.example" {
					t.Fatalf("own context: issuer %q", got)
				}
				if e := h.entryFor(hostctx.WithEntry(context.Background(), moved)); e.configuredValid || e.resolved != nil {
					t.Fatal("the hostname's new context got the previous single sign-on settings")
				}
			})
		}
	}
}

func TestOidcProbeFollowsTheContext(t *testing.T) {
	h := &OidcHandler{probes: map[string]*providerProbe{"acme.example": {issuer: "https://idp", identity: "a", unreachable: true, expiresAt: time.Now().Add(time.Hour)}}}
	if h.cachedProbe("acme.example", "https://idp", "a") == nil || h.cachedProbe("acme.example", "https://idp", "b") != nil {
		t.Fatal("a probe result must belong to one context")
	}
}

func TestCloseContextClosesItsTerminals(t *testing.T) {
	c := NewTerminalConns()
	a, b := &hostctx.Entry{ID: "a", Host: "acme.example"}, &hostctx.Entry{ID: "b", Host: "acme.example"}
	closed := make(chan string, 2)
	c.add(hostctx.WithEntry(context.Background(), a), "u1", "s", func(string) { closed <- "a" })
	c.add(hostctx.WithEntry(context.Background(), b), "u1", "s", func(string) { closed <- "b" })
	c.CloseContext(a, "moved")
	select {
	case got := <-closed:
		if got != "a" {
			t.Fatalf("closed %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the terminal was not closed")
	}
	select {
	case got := <-closed:
		t.Fatalf("also closed %q", got)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestAgentConnectingDuringAMoveIsClosed(t *testing.T) {
	f := newEnrolFixture(t)
	_, key, secret := f.token(100, 0)
	_, out := f.enrol(key, secret, map[string]interface{}{"friendly_name": "ws-moved"})
	apiID, apiKey := hostField(out, "api_id"), hostField(out, "api_key")
	for _, current := range []bool{false, true} {
		registry := agentregistry.New()
		connected := make(chan struct{}, 1)
		ws := NewAgentWSHandler(f.hosts, registry, nil,
			WithCurrentContext(func(context.Context) bool { return current }),
			WithOnAgentConnect(func(context.Context, string) { connected <- struct{}{} }))
		srv := httptest.NewServer(http.HandlerFunc(ws.ServeWS))
		conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), http.Header{"X-API-ID": {apiID}, "X-API-KEY": {apiKey}})
		if err != nil {
			t.Fatal(err)
		}
		if current {
			select {
			case <-connected:
			case <-time.After(5 * time.Second):
				t.Error("a current agent was not connected")
			}
		} else {
			_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			_, _, err := conn.ReadMessage()
			var ne net.Error
			if err == nil || (errors.As(err, &ne) && ne.Timeout()) {
				t.Errorf("the connection stayed open: %v", err)
			}
			if len(connected) != 0 || registry.IsConnected(apiID) {
				t.Error("the agent counts as connected")
			}
		}
		_ = conn.Close()
		srv.Close()
	}
}

func TestAgentDownAlertStaysInItsContext(t *testing.T) {
	const host = "acme.example"
	a, b := &hostctx.Entry{ID: "a", Host: host, DatabaseURL: "db-a"}, &hostctx.Entry{ID: "b", Host: host, DatabaseURL: "db-b"}
	dbs := map[*hostctx.Entry]*database.DB{a: pgtest.OpenEmpty(t), b: pgtest.OpenEmpty(t)}
	opt := asynq.RedisClientOpt{Addr: miniredis.RunT(t).Addr()}
	client, inspector := asynq.NewClient(opt), asynq.NewInspector(opt)
	defer func() { _, _ = client.Close(), inspector.Close() }()

	resolver := &hostctx.DBResolver{}
	onDisconnect := NewAgentDisconnectHandler(resolver, store.NewHostsStore(resolver), store.NewPatchRunsStore(resolver), nil,
		notifications.NewEmitter(client, nil, nil), slog.New(slog.DiscardHandler))
	apiID := insertBulkTestHost(t, dbs[a], "apt")
	run := insertRunningPatchRun(t, dbs[a], apiID)
	ctx, cancel := context.WithCancel(hostctx.WithDB(hostctx.WithEntry(context.Background(), a), dbs[a]))
	cancel()
	onDisconnect(ctx, apiID)
	if status := patchRunStatus(t, dbs[a], run); status != "agent_disconnected" {
		t.Errorf("the host's patch run is %q", status)
	}

	tasks, err := inspector.ListPendingTasks(notifications.QueueNotifications)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("%d alerts queued, %v", len(tasks), err)
	}
	for owner, want := range map[*hostctx.Entry]int{b: 0, a: 1} {
		pools := hostctxtest.PoolCache(hostctxtest.Registry(t, owner), map[string]*database.DB{host: dbs[owner]})
		deliver := queue.NewNotificationDeliverHandler(nil, pools, nil, nil, nil)
		if err := deliver.ProcessTask(context.Background(), asynq.NewTask(tasks[0].Type, tasks[0].Payload)); err != nil {
			t.Fatal(err)
		}
		var got int
		if err := dbs[owner].RawQueryRow(context.Background(), `SELECT count(*) FROM alerts`).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("hostname owned by %s: %d alerts, want %d", owner.ID, got, want)
		}
	}
}
