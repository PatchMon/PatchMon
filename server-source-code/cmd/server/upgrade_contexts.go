package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

const upgradeContextsUsage = "usage: patchmon-server upgrade-contexts"

// upgradeContextsCommand runs "upgrade-contexts" and returns the exit code: 0 done, 1 something failed, 2 wrong usage.
func upgradeContextsCommand(args []string, stdout, stderr io.Writer) int {
	fail := func(code int, err error) int {
		_, _ = fmt.Fprintln(stderr, err)
		return code
	}
	if len(args) > 0 {
		return fail(2, fmt.Errorf("unexpected argument %q\n%s", args[0], upgradeContextsUsage))
	}
	cfg, err := config.Load()
	if err != nil {
		return fail(1, err)
	}
	if cfg.RegistryDatabaseURL == "" {
		return fail(1, errors.New("upgrade-contexts is for servers with a context registry only; any other server upgrades its database when it starts"))
	}
	hostctx.EnableMultiContextChecks()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	log := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	registry, err := hostctx.NewRegistry(ctx, cfg.RegistryDatabaseURL, time.Hour, log)
	if err != nil {
		return fail(1, fmt.Errorf("context registry: %w", err))
	}
	defer registry.Close()
	return upgradeContexts(ctx, hostctx.NewPoolCache(registry, cfg, cfg.HostCacheTTLMin, log), stdout)
}

func upgradeContexts(ctx context.Context, pools *hostctx.PoolCache, out io.Writer) int {
	started := time.Now()
	total := len(pools.ListHosts())
	var n, upgraded, current, failed int
	pools.UpgradeAll(ctx, func(r hostctx.UpgradeResult) {
		n++
		var line string
		switch {
		case r.Err != nil:
			failed++
			line = "failed: " + strings.Join(strings.Fields(r.Err.Error()), " ")
		case r.UpToDate:
			current++
			line = "already up to date"
		default:
			upgraded++
			line = fmt.Sprintf("done, schema %d to %d in %s", r.From, r.To, r.Took.Round(100*time.Millisecond))
		}
		_, _ = fmt.Fprintf(out, "[%d/%d] %s: %s\n", n, total, r.Host, line)
	})
	_, _ = fmt.Fprintf(out, "%d contexts: %d upgraded, %d already up to date, %d failed, in %s\n",
		total, upgraded, current, failed, time.Since(started).Round(time.Second))
	if failed > 0 {
		return 1
	}
	return 0
}
