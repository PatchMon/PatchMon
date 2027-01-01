package queue

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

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

// summaryRetry is when a summary that used up its tries is tried again, also if no other alert is held back by then.
const summaryRetry = time.Hour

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
	if rdb == nil || h.emit == nil {
		return nil
	}
	err := h.summarise(ctx, rdb, p)
	if err == nil || triesLeft(ctx) || !isFailure(err) {
		return err
	}
	h.emit.QueueSummary(context.WithoutCancel(ctx), p, summaryRetry)
	return errors.Join(err, notifications.PutBackHeld(ctx, rdb, p))
}

func (h *HeldBackHandler) summarise(ctx context.Context, rdb *redis.Client, p notifications.HeldBackPayload) error {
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
		h.emit.QueueSummary(ctx, p, wait)
		return nil
	}
	if held == nil {
		return nil
	}
	if !held.Sent && !held.Empty() {
		if err := h.report(ctx, d, rdb, p, held); err != nil {
			return err
		}
	}
	return notifications.FinishHeldBack(ctx, rdb, p)
}

func (h *HeldBackHandler) report(ctx context.Context, d *database.DB, rdb *redis.Client, p notifications.HeldBackPayload, held *notifications.HeldBack) error {
	dest, err := d.Queries.GetNotificationDestinationByID(ctx, p.DestinationID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if text := held.LogText(); text != "" && !held.Logged {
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
		if err := notifications.MarkHeldBack(ctx, rdb, p, notifications.StepLogged); err != nil {
			return err
		}
	}
	if !dest.Enabled || strings.EqualFold(dest.ChannelType, "internal") {
		return nil
	}
	settings, err := d.Queries.GetFirstSettings(ctx)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err := h.deliver.send(ctx, d, dest, held.Summary(p, settings.ServerUrl)); err != nil {
		return err
	}
	return notifications.MarkHeldBack(ctx, rdb, p, notifications.StepSent)
}

func isUniqueViolation(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}
