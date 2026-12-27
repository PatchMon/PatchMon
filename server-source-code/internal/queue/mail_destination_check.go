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
	if defaultDB != nil {
		mainCtx := hostctx.WithMain(ctx, poolCache.Workspaces())
		guarded("mail destination check", "", log, func() { warnRefusedMail(mainCtx, defaultDB, "", enc, log) })
	}
	onceForEachContext(ctx, poolCache, func(ctx context.Context, d *database.DB, host string) {
		guarded("mail destination check", host, log, func() { warnRefusedMail(ctx, d, host, enc, log) })
	})
}

func warnRefusedMail(ctx context.Context, d *database.DB, contextHost string, enc *util.Encryption, log *slog.Logger) {
	rows, err := d.Queries.ListNotificationDestinationNames(ctx)
	if err != nil {
		log.Warn("saved email destinations not checked", "context", contextHost, "error", err)
		return
	}
	for _, row := range rows {
		if !row.Enabled || !strings.EqualFold(row.ChannelType, "email") {
			continue
		}
		dest, err := d.Queries.GetNotificationDestinationByID(ctx, row.ID)
		if err != nil {
			continue
		}
		plain, err := decryptNotifConfig(enc, dest.ConfigEncrypted)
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
