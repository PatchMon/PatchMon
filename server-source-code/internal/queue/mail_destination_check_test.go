package queue

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/netguard"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestWarnRefusedMailDestinations(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := context.Background()
	for id, row := range map[string][2]string{
		"relay":    {"email", `{"smtp_host":"127.0.0.1","smtp_port":25,"username":"u53r","password":"s3cr3t"}`},
		"default":  {"email", `{"smtp_host":"127.0.0.1"}`},
		"odd-port": {"email", `{"smtp_host":"127.0.0.1","smtp_port":10025,"username":"u53r","password":"s3cr3t"}`},
		"metadata": {"email", `{"smtp_host":"169.254.169.254","smtp_port":25}`},
		"lan":      {"email", `{"smtp_host":"10.0.0.5","smtp_port":25}`},
		"hook":     {"webhook", `{"url":"http://127.0.0.1/x"}`},
	} {
		var got string
		if err := d.RawQueryRow(ctx, `INSERT INTO notification_destinations (id, channel_type, display_name, config_encrypted, enabled, created_at, updated_at)
			VALUES ($1, $2, $1, $3, true, now(), now()) RETURNING id`, id, row[0], row[1]).Scan(&got); err != nil {
			t.Fatal(err)
		}
	}
	netguard.Configure(false, false)
	defer netguard.Configure(false, true)
	reg := hostctxtest.Registry(t, &hostctx.Entry{ID: "c", Host: "acme.example", DatabaseURL: "db"})
	pools := hostctxtest.PoolCache(reg, map[string]*database.DB{"acme.example": d})
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	WarnRefusedMailDestinations(ctx, d, nil, nil, log)
	WarnRefusedMailDestinations(ctx, nil, pools, nil, log)
	out := logs.String()
	for id, want := range map[string]int{"relay": 0, "default": 0, "odd-port": 2, "metadata": 2, "lan": 0, "hook": 0} {
		if n := strings.Count(out, "destination_id="+id+" "); n != want {
			t.Errorf("%s: %d warnings, want %d", id, n, want)
		}
	}
	if strings.Count(out, "context=acme.example") != 2 || strings.Contains(out, "s3cr3t") || strings.Contains(out, "u53r") {
		t.Errorf("log: %s", out)
	}
}
