package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/ee"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const upgradeContextsUsage = `usage: patchmon-server upgrade-contexts [--limit <1 to 8>] [--suspended]
  --limit      how many contexts to upgrade at the same time; a running server has a limit of its own on top
  --suspended  upgrade the suspended contexts instead of the active ones; they stay suspended
exit codes: 0 all up to date, 1 a context failed or is not done, or there was nothing to read, 2 wrong usage`

type upgradeContextsArgs struct {
	limit     int // 0 keeps the configured one
	suspended bool
}

func parseUpgradeContextsArgs(args []string) (upgradeContextsArgs, error) {
	var a upgradeContextsArgs
	fs := flag.NewFlagSet("upgrade-contexts", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.IntVar(&a.limit, "limit", 0, "")
	fs.BoolVar(&a.suspended, "suspended", false, "")
	if err := fs.Parse(args); err != nil {
		return a, fmt.Errorf("%w\n%s", err, upgradeContextsUsage)
	}
	limitGiven := false
	fs.Visit(func(f *flag.Flag) { limitGiven = limitGiven || f.Name == "limit" })
	switch {
	case fs.NArg() > 0:
		return a, fmt.Errorf("unexpected argument %q\n%s", fs.Arg(0), upgradeContextsUsage)
	case limitGiven && (a.limit < 1 || a.limit > config.MaxContextMigrations):
		return a, fmt.Errorf("--limit must be between 1 and %d\n%s", config.MaxContextMigrations, upgradeContextsUsage)
	}
	return a, nil
}

// upgradeContextsCommand runs "upgrade-contexts" and returns the exit code described in upgradeContextsUsage. It opens
// the registry and the context databases, and nothing else.
func upgradeContextsCommand(args []string, stdout, stderr io.Writer) int {
	fail := func(code int, err error) int {
		_, _ = fmt.Fprintln(stderr, err)
		return code
	}
	a, err := parseUpgradeContextsArgs(args)
	if err != nil {
		return fail(2, err)
	}
	cfg, err := config.Load()
	if err != nil {
		return fail(1, err)
	}
	if cfg.RegistryDatabaseURL == "" && !cfg.MSPWorkspacesEnabled && !hasWorkspaces(cfg) {
		return fail(1, errors.New("upgrade-contexts is for servers with a context registry or with MSP_WORKSPACES_ENABLED only; any other server upgrades its database when it starts. If this server still has workspaces, set MSP_WORKSPACES_ENABLED=true for this command"))
	}
	if a.limit > 0 {
		cfg.ContextMigrationLimit = a.limit
	}
	signals := make(chan os.Signal, 2)
	// Never stopped: a late SIGHUP would kill the process before it exits with its own code.
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	signal.Ignore(syscall.SIGPIPE)
	ctx, stop := stopOnSignal(context.Background(), signals, stderr, os.Exit)
	defer stop()

	log := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	registry, closeRegistry, err := registryToUpgrade(ctx, cfg, log)
	if err != nil {
		return fail(1, fmt.Errorf("context registry: %s", oneLineReason(err)))
	}
	defer closeRegistry()
	suspended, err := registry.Suspended(ctx)
	if err != nil {
		return fail(1, fmt.Errorf("context registry: %s", oneLineReason(err)))
	}
	active := registry.Active()

	out := utcLines{stdout, time.Now}
	pools := hostctx.NewPoolCache(registry, cfg, cfg.HostCacheTTLMin, log)
	out.printf("at most %d at a time; a server that runs has its own limit on top", cfg.ContextMigrationLimit)
	group, entries := "active", active
	if a.suspended {
		group, entries = "suspended", suspended
	}
	failed, notDone := upgradeContexts(ctx, pools, group, entries, out)
	if a.suspended {
		out.printf("active: %d contexts left out; run the command without --suspended for them", len(active))
	} else {
		out.printf("suspended: %d contexts left out; --suspended upgrades them, and they stay suspended", len(suspended))
	}
	if notDone > 0 {
		out.printf("stopped: %d not done, run the command again", notDone)
	}
	switch {
	case !a.suspended && len(active) == 0:
		if cfg.RegistryDatabaseURL == "" {
			return fail(1, errors.New("this server has no active workspace"))
		}
		return fail(1, errors.New("the registry has no active context; check REGISTRY_DATABASE_URL"))
	case failed+notDone > 0:
		return 1
	}
	return 0
}

// hasWorkspaces is false when the database cannot tell; with the setting on, the command then says why.
func hasWorkspaces(cfg *config.Config) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, err := database.NewDB(ctx, cfg)
	if err != nil {
		return false
	}
	defer db.Close()
	has, err := store.NewUsersStore(db).HasWorkspaces(ctx)
	return err == nil && has
}

// registryToUpgrade lists the contexts of a Cloud server, or the workspaces of an install, which are in main's database.
func registryToUpgrade(ctx context.Context, cfg *config.Config, log *slog.Logger) (*hostctx.Registry, func(), error) {
	if cfg.RegistryDatabaseURL != "" {
		hostctx.EnableMultiContextChecks()
		registry, err := hostctx.NewRegistry(ctx, cfg.RegistryDatabaseURL, time.Hour, log)
		return registry, registry.Close, err
	}
	hostctx.EnableWorkspaces()
	if current, err := migrate.UpToDate(ctx, migrate.EnsureSSLMode(cfg.DatabaseURL)); err != nil {
		return nil, nil, err
	} else if !current {
		return nil, nil, errors.New("the server's own database is not up to date. The server upgrades it when it starts, so start the server first")
	}
	db, err := database.NewDB(ctx, cfg)
	if err != nil {
		return nil, nil, err
	}
	registry, err := ee.WorkspaceRegistry(ctx, cfg, db, log)
	if err != nil {
		db.Close()
		return nil, nil, err
	}
	return registry, db.Close, nil
}

// stopOnSignal returns a context that ends with the first signal. The second one ends the process at once, except for
// SIGHUP: a terminal that goes away can send several.
func stopOnSignal(parent context.Context, signals <-chan os.Signal, stderr io.Writer, exit func(int)) (context.Context, func()) {
	ctx, cancel := context.WithCancel(parent)
	go func() {
		select {
		case <-signals:
		case <-ctx.Done():
			return
		}
		_, _ = fmt.Fprintln(stderr, "stopping when the migrations that run now have ended. A second signal ends the command at once; the contexts it is working on then need a repair by hand")
		cancel()
		for s := range signals {
			if s != syscall.SIGHUP {
				exit(130)
				return
			}
		}
	}()
	return ctx, cancel
}

type utcLines struct {
	w   io.Writer
	now func() time.Time
}

func (l utcLines) printf(format string, args ...any) {
	_, _ = fmt.Fprintf(l.w, "%s %s\n", l.now().UTC().Format("2006-01-02T15:04:05Z"), fmt.Sprintf(format, args...))
}

func oneLineReason(err error) string {
	return strings.Join(strings.Fields(migrate.Reason(err)), " ")
}

// upgradeContexts upgrades one group, prints a line for each context and the group's total, and returns how many failed
// and how many a stop left undone.
func upgradeContexts(ctx context.Context, pools *hostctx.PoolCache, group string, entries []*hostctx.Entry, out utcLines) (failed, notDone int) {
	started := time.Now()
	var n, upgraded, current int
	pools.UpgradeAll(ctx, entries, func(r hostctx.UpgradeResult) {
		took := r.Took.Round(100 * time.Millisecond)
		switch {
		case len(r.Waiting) == 1:
			out.printf("waiting for 1 context: %s", r.Waiting[0])
			return
		case len(r.Waiting) > 1:
			out.printf("waiting for %d contexts: %s", len(r.Waiting), strings.Join(r.Waiting, ", "))
			return
		case r.Slow != "":
			out.printf("%s %s: still running after %s, perhaps because another session holds a lock on its database; it gives its place to the next context", group, r.Slow, took)
			return
		}
		n++
		line := ""
		switch {
		case r.NotDone:
			notDone++
			line = "not done: " + r.Err.Error()
		case r.Err != nil:
			failed++
			line = fmt.Sprintf("failed after %s: %s", took, oneLineReason(r.Err))
		case r.UpToDate:
			current++
			line = fmt.Sprintf("already up to date, checked in %s", took)
		default:
			upgraded++
			line = fmt.Sprintf("done, schema %d to %d in %s", r.From, r.To, took)
			if r.From == 0 {
				line += ". WARNING: this database had no PatchMon schema before"
			}
		}
		out.printf("%s [%d/%d] %s: %s", group, n, len(entries), r.Host, line)
	})
	stopped := ""
	if notDone > 0 {
		stopped = fmt.Sprintf(", %d not done", notDone)
	}
	out.printf("%s: %d contexts, %d upgraded, %d already up to date, %d failed%s, in %s",
		group, len(entries), upgraded, current, failed, stopped, time.Since(started).Round(time.Second))
	return failed, notDone
}
