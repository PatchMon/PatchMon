package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/redis"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const accountLinkUsage = "usage: patchmon-server account-link moved (--context <host> | --all) [--from <old cluster id>] [--apply]"

type movedArgs struct {
	context, from string
	all, apply    bool
}

func parseMovedArgs(args []string) (movedArgs, error) {
	var a movedArgs
	if len(args) == 0 || args[0] != "moved" {
		return a, errors.New(accountLinkUsage)
	}
	fs := flag.NewFlagSet("account-link moved", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&a.context, "context", "", "")
	fs.StringVar(&a.from, "from", "", "")
	fs.BoolVar(&a.all, "all", false, "")
	fs.BoolVar(&a.apply, "apply", false, "")
	if err := fs.Parse(args[1:]); err != nil {
		return a, fmt.Errorf("%w\n%s", err, accountLinkUsage)
	}
	a.context, a.from = strings.TrimSpace(a.context), strings.TrimSpace(a.from)
	switch {
	case fs.NArg() > 0:
		return a, fmt.Errorf("unexpected argument %q\n%s", fs.Arg(0), accountLinkUsage)
	case a.all == (a.context != ""):
		return a, fmt.Errorf("give either --context or --all\n%s", accountLinkUsage)
	case a.apply && a.from == "":
		return a, fmt.Errorf("--apply needs --from\n%s", accountLinkUsage)
	}
	return a, nil
}

// accountLinkCommand runs "account-link ..." and returns the exit code: 0 done, 1 something failed, 2 wrong usage.
func accountLinkCommand(args []string, stdout, stderr io.Writer) int {
	fail := func(code int, err error) int {
		_, _ = fmt.Fprintln(stderr, err)
		return code
	}
	a, err := parseMovedArgs(args)
	if err != nil {
		return fail(2, err)
	}
	cfg, err := config.Load()
	if err != nil {
		return fail(1, err)
	}
	if cfg.RegistryDatabaseURL == "" {
		return fail(1, errors.New("account-link moved is for PatchMon Cloud regions only"))
	}
	hostctx.EnableMultiContextChecks()
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	registry, err := hostctx.NewRegistry(ctx, cfg.RegistryDatabaseURL, time.Minute, log)
	if err != nil {
		return fail(1, fmt.Errorf("context registry: %w", err))
	}
	defer registry.Close()
	rdb := redis.NewClient()
	defer func() { _ = redis.Close(rdb) }()
	failed, err := runMoved(ctx, cfg, registry, rdb, log, a, stdout)
	if err != nil {
		return fail(1, err)
	}
	if failed > 0 {
		return 1
	}
	return 0
}

func runMoved(ctx context.Context, cfg *config.Config, registry *hostctx.Registry, rdb *goredis.Client, log *slog.Logger, a movedArgs, out io.Writer) (int, error) {
	resolver := &hostctx.DBResolver{}
	licences := store.NewLicenseStore(resolver)
	licence := license.NewService(licences, nil, registry, license.ConfigFromEnv(cfg.AdminMode, true, cfg.Version), log)
	links := accountlink.NewService(accountlink.ConfigFrom(cfg, registry), store.NewAccountLinkStore(resolver), licence, nil, nil, &hostctx.RedisResolver{Default: rdb}, log)
	only := ""
	if a.context != "" {
		e := registry.GetByHost(a.context)
		if e == nil {
			return 0, fmt.Errorf("no active context %q in this region", a.context)
		}
		only = e.Host
	}
	return accountlink.Move{
		Links: links, Hosts: registry.ListHosts(), Only: only, From: a.from, Apply: a.apply, Out: out,
		Enter: func(ctx context.Context, host string) (context.Context, func(), error) {
			e := registry.GetByHost(host)
			if e == nil || e.DatabaseURL == "" {
				return nil, nil, errors.New("the context has no database")
			}
			d, err := database.NewFromURL(ctx, e.DatabaseURL, 2, 0, cfg)
			if err != nil {
				log.Warn("context database not opened", "host", host, "error", err)
				return nil, nil, errors.New("the database cannot be opened")
			}
			return hostctx.WithDB(hostctx.WithEntry(ctx, e), d), d.Close, nil
		},
		InstallID: func(ctx context.Context) (string, error) {
			id, err := licences.InstallIdentity(ctx)
			if err != nil {
				return "", errors.New("the install id cannot be read")
			}
			return id.InstallID, nil
		},
	}.Run(ctx)
}
