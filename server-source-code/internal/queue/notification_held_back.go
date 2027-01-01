package queue

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/redis/go-redis/v9"
)

// HeldBackHandler reports the alerts that the limit kept from a destination: one delivery log entry and one message.
type HeldBackHandler struct {
	deliver *NotificationDeliverHandler
	emit    *notifications.Emitter
}

func NewHeldBackHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, enc *util.Encryption, rdb *redis.Client, emit *notifications.Emitter, log *slog.Logger) *HeldBackHandler {
	return &HeldBackHandler{deliver: NewNotificationDeliverHandler(defaultDB, poolCache, enc, rdb, log), emit: emit}
}

func (h *HeldBackHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	var p notifications.HeldBackPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return err
	}
	rdb := h.deliver.rdb
	if rdb == nil {
		return nil
	}
	if p.Alert != nil {
		h.emit.CountDelayed(ctx, p)
		return nil
	}
	ctx, d, err := resolveDBForHost(ctx, p.Host, h.deliver.defaultDB, h.deliver.poolCache)
	if err != nil {
		return err
	}
	if d == nil || movedContext(ctx, p.ContextID) {
		return nil
	}
	held, wait, err := notifications.TakeHeldBack(ctx, rdb, p)
	if err != nil {
		return err
	}
	if wait > 0 {
		return &waitError{reason: "the last summary for this destination is recent", after: wait}
	}
	if held == nil {
		return nil
	}
	err = h.report(ctx, d, p, held)
	if err == nil || !triesLeft(ctx) && isFailure(err) {
		return errors.Join(err, notifications.FinishHeldBack(ctx, rdb, p))
	}
	return err
}

func (h *HeldBackHandler) report(ctx context.Context, d *database.DB, p notifications.HeldBackPayload, held *notifications.HeldBack) error {
	dest, err := d.Queries.GetNotificationDestinationByID(ctx, p.DestinationID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	text := held.LogText()
	_, err = d.Queries.InsertNotificationDeliveryLog(ctx, db.InsertNotificationDeliveryLogParams{
		ID:               held.ID,
		EventFingerprint: held.ID,
		DestinationID:    p.DestinationID,
		EventType:        notifications.EventHeldBack,
		Status:           notifications.StatusHeldBack,
		ErrorMessage:     &text,
		AttemptCount:     1,
	})
	if err != nil && !isUniqueViolation(err) {
		return err
	}
	if !dest.Enabled || strings.EqualFold(dest.ChannelType, "internal") {
		return nil
	}
	settings, err := d.Queries.GetFirstSettings(ctx)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	return h.deliver.send(ctx, d, dest, held.Summary(p, settings.ServerUrl))
}

func isUniqueViolation(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}
