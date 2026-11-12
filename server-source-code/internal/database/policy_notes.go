package database

import (
	"context"
	"log/slog"
)

// LogPolicyUpgradeNotes logs how many policy upgrade notes in d are still unacknowledged, if any.
func LogPolicyUpgradeNotes(ctx context.Context, d *DB, log *slog.Logger) {
	if d == nil || log == nil {
		return
	}
	n, err := d.Queries.CountUnacknowledgedPolicyUpgradeNotes(ctx)
	if err != nil {
		log.Warn("could not count policy upgrade notes", "error", err)
		return
	}
	if n > 0 {
		log.Info("hosts whose patch policy changed on upgrade are waiting to be reviewed in Policies", "count", n)
	}
}
