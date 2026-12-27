package alerts

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

const serverVersionDNS = "server.vcheck.patchmon.net"

var lookupVersion = util.LookupVersionFromDNS

// ProcessServerUpdate runs the server version check: DNS lookup, settings update, and alert create/resolve.
// Called by the version-update-check queue job.
func ProcessServerUpdate(ctx context.Context, db *database.DB, serverVersion string, tenantHost string, emit *notifications.Emitter, log *slog.Logger) error {
	if hostctx.KindOf(ctx) == hostctx.KindWorkspace {
		return nil
	}
	enabled, err := IsAlertsEnabled(ctx, db)
	if err != nil || !enabled {
		log.Debug("server_update: alerts disabled")
		return nil
	}

	// DNS lookup for latest version
	latest, dnsErr := lookupVersion(serverVersionDNS)
	if dnsErr != nil {
		log.Warn("server_update: DNS lookup failed", "error", dnsErr)
	} else if latest != "" {
		latest = strings.TrimSpace(strings.Trim(latest, "\"'"))
		if !util.HasVersionPrefix(latest) {
			latest = ""
		}
	}

	// Persist to settings (so /version/current shows fresh data)
	settingsStore := store.NewSettingsStore(db)
	s, err := settingsStore.GetFirst(ctx)
	if err == nil && (serverVersion != "" || latest != "") {
		var latestPtr *string
		if latest != "" {
			latestPtr = &latest
		}
		_ = settingsStore.RecordVersionCheck(ctx, s.ID, time.Now(), latestPtr, latestPtr != nil && util.CompareVersions(latest, serverVersion) > 0)
	}

	// Create/resolve alerts (only when server_update config is enabled)
	cfg, _ := GetConfigForType(ctx, db, "server_update")
	if cfg == nil || !cfg.IsEnabled || serverVersion == "" || latest == "" {
		return nil
	}

	alertsStore := store.NewAlertsStore(db)
	severity := DefaultSeverity(cfg.DefaultSeverity, "informational")

	if util.CompareVersions(latest, serverVersion) > 0 {
		title := "Server Update Available"
		msg := fmt.Sprintf("A new server version (%s) is available. Current version: %s", latest, serverVersion)
		meta := map[string]interface{}{"current_version": serverVersion, "latest_version": latest}

		// Skip if an active alert for this version already exists.
		active, _ := db.Queries.ListActiveAlertsByType(ctx, "server_update")
		hasMatching := false
		for _, a := range active {
			var m map[string]interface{}
			if len(a.Metadata) > 0 && json.Unmarshal(a.Metadata, &m) == nil {
				if lv, _ := m["latest_version"].(string); lv == latest {
					hasMatching = true
					break
				}
			}
		}
		if !hasMatching {
			// Emit event — notification routing decides which destinations receive it
			// (including internal alerts if that destination is enabled).
			if emit != nil {
				emit.EmitEvent(ctx, db, tenantHost, notifications.Event{
					Type: "server_update", Severity: severity, Title: title, Message: msg,
					ReferenceType: "host", ReferenceID: "",
					Metadata: meta,
				})
			}
		}
	} else {
		// Up to date: resolve all active server_update alerts
		active, _ := db.Queries.ListActiveAlertsByType(ctx, "server_update")
		for _, a := range active {
			_ = alertsStore.UpdateResolved(ctx, a.ID, nil)
			log.Info("server_update: resolved alert (up to date)", "id", a.ID)
		}
	}

	return nil
}
