package notifications

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
)

func TestMissingContextIDIsLogged(t *testing.T) {
	defer func(prev func() bool) { multiContextEnabled = prev }(multiContextEnabled)
	d := pgtest.OpenEmpty(t)
	client := asynq.NewClient(asynq.RedisClientOpt{Addr: miniredis.RunT(t).Addr()})
	defer func() { _ = client.Close() }()
	const host = "acme.example"
	named := hostctx.WithEntry(context.Background(), &hostctx.Entry{ID: "a", Host: host})
	for name, c := range map[string]struct {
		ctx   context.Context
		host  string
		multi bool
		want  int
	}{
		"no ID":             {context.Background(), host, true, 2},
		"with an ID":        {named, host, true, 0},
		"no hostname":       {context.Background(), "", true, 0},
		"one context alone": {context.Background(), host, false, 0},
	} {
		multiContextEnabled = func() bool { return c.multi }
		var logs bytes.Buffer
		emit := NewEmitter(client, nil, slog.New(slog.NewTextHandler(&logs, nil)))
		ev := Event{Type: "host_down", Severity: "critical", Title: "t", ReferenceType: "host", ReferenceID: "h"}
		emit.EmitEvent(c.ctx, d, c.host, ev)
		if err := emit.EnqueueToDestination(c.ctx, d, c.host, "internal-alerts", ev); err != nil {
			t.Fatal(err)
		}
		if got := strings.Count(logs.String(), "level=WARN msg=\"notifications: queued without a context ID\" context=acme.example event_type=host_down"); got != c.want {
			t.Errorf("%s: %d warnings, want %d: %s", name, got, c.want, logs.String())
		}
	}
}
