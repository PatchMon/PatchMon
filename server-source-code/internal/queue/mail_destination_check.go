package queue

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/netguard"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

// WarnRefusedMailDestinations logs each saved email destination the outbound rules refuse, so an
// operator learns of it at startup and not from a missing alert.
func WarnRefusedMailDestinations(ctx context.Context, defaultDB *database.DB, poolCache *hostctx.PoolCache, enc *util.Encryption, log *slog.Logger) {
	if poolCache.Workspaces() != nil {
		for _, host := range append([]string{""}, poolCache.ListHosts()...) {
			lctx, release := hostctx.LeasePools(ctx)
			if jctx, d, err := resolveDBForHost(lctx, host, defaultDB, poolCache); err == nil && d != nil {
				warnRefusedMail(jctx, d, host, enc, log)
			}
			release()
		}
		return
	}
	if defaultDB != nil {
		warnRefusedMail(ctx, defaultDB, "", enc, log)
	}
	if poolCache == nil {
		return
	}
	for _, host := range poolCache.ListHosts() {
		lctx, release := hostctx.LeasePools(ctx)
		if d, err := poolCache.GetOrCreate(lctx, host); err == nil && d != nil {
			warnRefusedMail(lctx, d, host, enc, log)
		}
		release()
	}
}

func warnRefusedMail(ctx context.Context, d *database.DB, contextHost string, enc *util.Encryption, log *slog.Logger) {
	rows, err := d.Queries.ListNotificationDestinations(ctx)
	if err != nil {
		log.Warn("saved email destinations not checked", "context", contextHost, "error", err)
		return
	}
	for _, row := range rows {
		if !row.Enabled || !strings.EqualFold(row.ChannelType, "email") {
			continue
		}
		plain, err := decryptNotifConfig(enc, row.ConfigEncrypted)
		if err != nil {
			continue
		}
		var cfg emailConfig
		if json.Unmarshal([]byte(plain), &cfg) != nil || cfg.SMTPHost == "" {
			continue
		}
		if cfg.SMTPPort == 0 {
			cfg.SMTPPort = 587
		}
		if err := netguard.ValidateMailServer(ctx, cfg.SMTPHost, cfg.SMTPPort); err != nil {
			log.Warn("a saved email destination will not deliver", "context", contextHost, "destination_id", row.ID, "name", row.DisplayName,
				"smtp_host", cfg.SMTPHost, "smtp_port", cfg.SMTPPort, "reason", err)
		}
	}
}
