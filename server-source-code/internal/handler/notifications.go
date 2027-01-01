package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/mailer"
	"github.com/PatchMon/PatchMon/server-source-code/internal/netguard"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgtype"
)

// NotificationsHandler manages notification destinations, routes, logs, and scheduled reports.
type NotificationsHandler struct {
	db       database.DBProvider
	enc      *util.Encryption
	emit     *notifications.Emitter
	resolved *config.ResolvedConfig
	cfg      *config.Config
	settings *store.SettingsStore
	qc       *asynq.Client
}

// NewNotificationsHandler creates the handler.
func NewNotificationsHandler(db database.DBProvider, enc *util.Encryption, emit *notifications.Emitter, resolved *config.ResolvedConfig, cfg *config.Config, settings *store.SettingsStore, qc *asynq.Client) *NotificationsHandler {
	return &NotificationsHandler{db: db, enc: enc, emit: emit, resolved: resolved, cfg: cfg, settings: settings, qc: qc}
}

func (h *NotificationsHandler) q(ctx context.Context) *db.Queries {
	return h.db.DB(ctx).Queries
}

// timezoneForRequest resolves the timezone from the context's DB settings per-request,
// so each context gets its own timezone in multi-context mode. Falls back to the
// startup-resolved value (single-context) or "UTC".
func (h *NotificationsHandler) timezoneForRequest(ctx context.Context) string {
	if h.settings != nil {
		if s, err := h.settings.GetFirst(ctx); err == nil {
			return config.ResolveTimezone(s.Timezone, ContextConfig(ctx, h.cfg))
		}
	}
	if h.resolved != nil && h.resolved.Timezone != "" && !inWorkspace(ctx) {
		return h.resolved.Timezone
	}
	return "UTC"
}

// ListDestinations GET /notifications/destinations
func (h *NotificationsHandler) ListDestinations(w http.ResponseWriter, r *http.Request) {
	rows, err := h.q(r.Context()).ListNotificationDestinationNames(r.Context())
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to list destinations")
		return
	}
	out := make([]map[string]interface{}, len(rows))
	for i, d := range rows {
		out[i] = map[string]interface{}{
			"id":           d.ID,
			"channel_type": d.ChannelType,
			"display_name": d.DisplayName,
			"enabled":      d.Enabled,
			"has_secret":   d.HasSecret,
			"created_at":   pgTime(d.CreatedAt),
			"updated_at":   pgTime(d.UpdatedAt),
		}
	}
	JSON(w, http.StatusOK, out)
}

// destinationConfigURL returns the outbound URL a destination config fetches, if
// any. Only webhook and ntfy destinations issue server-initiated HTTP requests.
func destinationConfigURL(channelType string, cfg map[string]interface{}) string {
	switch strings.ToLower(strings.TrimSpace(channelType)) {
	case "webhook":
		s, _ := cfg["url"].(string)
		return s
	case "ntfy":
		s, _ := cfg["server_url"].(string)
		return s
	default:
		return ""
	}
}

// validateDestinationOutbound rejects destinations the outbound guard would refuse to dial.
func validateDestinationOutbound(ctx context.Context, channelType string, cfg map[string]interface{}) error {
	if isEmailChannel(channelType) {
		host, _ := cfg["smtp_host"].(string)
		if strings.TrimSpace(host) == "" {
			return nil
		}
		port, _ := cfg["smtp_port"].(float64)
		if port == 0 {
			port = 587
		}
		return netguard.ValidateMailServer(ctx, host, int(port))
	}
	raw := destinationConfigURL(channelType, cfg)
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	return netguard.ValidateOutboundURL(ctx, raw)
}

func isEmailChannel(channelType string) bool {
	return strings.EqualFold(strings.TrimSpace(channelType), "email")
}

// CreateDestination POST /notifications/destinations
func (h *NotificationsHandler) CreateDestination(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ChannelType string                 `json:"channel_type" max:"50"`
		DisplayName string                 `json:"display_name" max:"255"`
		Config      map[string]interface{} `json:"config" max:"65536"`
		Enabled     *bool                  `json:"enabled"`
	}
	if err := decodeJSON(r, &req); err != nil || req.ChannelType == "" || req.DisplayName == "" {
		Error(w, http.StatusBadRequest, "channel_type, display_name, and config required")
		return
	}
	if err := validateDestinationOutbound(r.Context(), req.ChannelType, req.Config); err != nil {
		Error(w, http.StatusBadRequest, err.Error())
		return
	}
	cfgJSON, _ := json.Marshal(req.Config)
	encStr, err := encryptSecret(h.enc, "notification_destination_config", string(cfgJSON))
	if err != nil {
		Error(w, http.StatusInternalServerError, secretEncryptionFailedMsg)
		return
	}
	en := true
	if req.Enabled != nil {
		en = *req.Enabled
	}
	row, err := h.q(r.Context()).CreateNotificationDestination(r.Context(), db.CreateNotificationDestinationParams{
		ID:              uuid.New().String(),
		ChannelType:     req.ChannelType,
		DisplayName:     req.DisplayName,
		ConfigEncrypted: encStr,
		Enabled:         en,
	})
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to create destination")
		return
	}
	JSON(w, http.StatusCreated, map[string]interface{}{
		"id": row.ID, "channel_type": row.ChannelType, "display_name": row.DisplayName, "enabled": row.Enabled,
	})
}

// UpdateDestination PUT /notifications/destinations/{id}
func (h *NotificationsHandler) UpdateDestination(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		Error(w, http.StatusBadRequest, "id required")
		return
	}
	var req struct {
		DisplayName string                 `json:"display_name" max:"255"`
		Config      map[string]interface{} `json:"config" max:"65536"`
		Enabled     *bool                  `json:"enabled"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	existing, err := h.q(r.Context()).GetNotificationDestinationByID(r.Context(), id)
	if err != nil {
		Error(w, http.StatusNotFound, "Not found")
		return
	}
	if req.Config != nil {
		if err := validateDestinationOutbound(r.Context(), existing.ChannelType, req.Config); err != nil {
			Error(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	encStr := existing.ConfigEncrypted
	if req.Config != nil {
		b, _ := json.Marshal(req.Config)
		encStr, err = encryptSecret(h.enc, "notification_destination_config", string(b))
		if err != nil {
			Error(w, http.StatusInternalServerError, secretEncryptionFailedMsg)
			return
		}
	}
	en := existing.Enabled
	if req.Enabled != nil {
		en = *req.Enabled
	}
	dn := existing.DisplayName
	if req.DisplayName != "" {
		dn = req.DisplayName
	}
	row, err := h.q(r.Context()).UpdateNotificationDestination(r.Context(), db.UpdateNotificationDestinationParams{
		ID:              id,
		DisplayName:     dn,
		ConfigEncrypted: encStr,
		Enabled:         en,
	})
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to update")
		return
	}
	JSON(w, http.StatusOK, map[string]interface{}{"id": row.ID, "display_name": row.DisplayName, "enabled": row.Enabled})
}

// GetDestinationConfig GET /notifications/destinations/{id}/config
// Returns the decrypted config for editing. Protected by can_manage_notifications.
func (h *NotificationsHandler) GetDestinationConfig(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		Error(w, http.StatusBadRequest, "id required")
		return
	}
	dest, err := h.q(r.Context()).GetNotificationDestinationByID(r.Context(), id)
	if err != nil {
		Error(w, http.StatusNotFound, "Not found")
		return
	}
	plain := "{}"
	if dest.ConfigEncrypted != "" && h.enc != nil {
		if d, err := h.enc.Decrypt(dest.ConfigEncrypted); err == nil {
			plain = d
		}
	} else if dest.ConfigEncrypted != "" {
		plain = dest.ConfigEncrypted
	}
	var cfg map[string]interface{}
	if err := json.Unmarshal([]byte(plain), &cfg); err != nil {
		cfg = map[string]interface{}{}
	}
	JSON(w, http.StatusOK, cfg)
}

// DeleteDestination DELETE /notifications/destinations/{id}
func (h *NotificationsHandler) DeleteDestination(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "internal-alerts" {
		Error(w, http.StatusBadRequest, "The Internal Alerts destination cannot be deleted. You can disable it instead.")
		return
	}
	if err := h.q(r.Context()).DeleteNotificationDestination(r.Context(), id); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to delete")
		return
	}
	JSON(w, http.StatusOK, map[string]string{"ok": "true"})
}

// ListRoutes GET /notifications/routes
func (h *NotificationsHandler) ListRoutes(w http.ResponseWriter, r *http.Request) {
	place := placeForStored(w, r, h.db, store.EventRules)
	if place == nil {
		return
	}
	defer place.done()
	rows, err := h.q(r.Context()).ListNotificationRoutes(r.Context())
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to list routes")
		return
	}
	out := make([]map[string]interface{}, len(rows))
	for i, row := range rows {
		out[i] = map[string]interface{}{
			"id":                       row.ID,
			"destination_id":           row.DestinationID,
			"event_types":              jsonOrEmpty(row.EventTypes),
			"min_severity":             row.MinSeverity,
			"host_group_ids":           jsonOrEmpty(row.HostGroupIds),
			"host_ids":                 jsonOrEmpty(row.HostIds),
			"match_rules":              json.RawMessage(row.MatchRules),
			"enabled":                  row.RouteEnabled,
			"channel_type":             row.ChannelType,
			"destination_display_name": row.DestinationDisplayName,
			"created_at":               pgTime(row.CreatedAt),
			"updated_at":               pgTime(row.UpdatedAt),
		}
	}
	place.json(out)
}

func jsonOrEmpty(b []byte) json.RawMessage {
	if len(b) == 0 || string(b) == "null" {
		return json.RawMessage("[]")
	}
	return json.RawMessage(b)
}

// CreateRoute POST /notifications/routes
func (h *NotificationsHandler) CreateRoute(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DestinationID string                 `json:"destination_id"`
		EventTypes    []string               `json:"event_types" max:"16384"`
		MinSeverity   string                 `json:"min_severity" max:"50"`
		HostGroupIDs  []string               `json:"host_group_ids" max:"1048576"`
		HostIDs       []string               `json:"host_ids" max:"1048576"`
		MatchRules    map[string]interface{} `json:"match_rules" max:"16384"`
		Enabled       *bool                  `json:"enabled"`
	}
	if err := decodeJSON(r, &req); err != nil || req.DestinationID == "" {
		Error(w, http.StatusBadRequest, "destination_id required")
		return
	}
	if len(req.EventTypes) == 0 {
		req.EventTypes = []string{"*"}
	}
	ms := req.MinSeverity
	if ms == "" {
		ms = "informational"
	}
	eventTypes, _ := json.Marshal(req.EventTypes)
	hostGroupIDs, _ := json.Marshal(req.HostGroupIDs)
	if hostGroupIDs == nil {
		hostGroupIDs = []byte("[]")
	}
	hostIDs, _ := json.Marshal(req.HostIDs)
	if hostIDs == nil {
		hostIDs = []byte("[]")
	}
	var rules []byte
	if req.MatchRules != nil {
		rules, _ = json.Marshal(req.MatchRules)
	}
	en := true
	if req.Enabled != nil {
		en = *req.Enabled
	}
	id := uuid.New().String()
	var row db.NotificationRoute
	err := store.EventRules.Write(r.Context(), h.db.DB(r.Context()), id, func(q *db.Queries) (err error) {
		row, err = q.CreateNotificationRoute(r.Context(), db.CreateNotificationRouteParams{
			ID:            id,
			DestinationID: req.DestinationID,
			EventTypes:    eventTypes,
			MinSeverity:   ms,
			HostGroupIds:  hostGroupIDs,
			HostIds:       hostIDs,
			MatchRules:    rules,
			Enabled:       en,
		})
		return err
	})
	if writeNoRoom(w, err) {
		return
	}
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to create route")
		return
	}
	JSON(w, http.StatusCreated, map[string]interface{}{"id": row.ID})
}

// UpdateRoute PUT /notifications/routes/{id}
func (h *NotificationsHandler) UpdateRoute(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		DestinationID string                 `json:"destination_id"`
		EventTypes    []string               `json:"event_types" max:"16384"`
		MinSeverity   string                 `json:"min_severity" max:"50"`
		HostGroupIDs  []string               `json:"host_group_ids" max:"1048576"`
		HostIDs       []string               `json:"host_ids" max:"1048576"`
		MatchRules    map[string]interface{} `json:"match_rules" max:"16384"`
		Enabled       *bool                  `json:"enabled"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	existing, err := h.q(r.Context()).GetNotificationRouteByID(r.Context(), id)
	if err != nil {
		Error(w, http.StatusNotFound, "Not found")
		return
	}
	did := existing.DestinationID
	if req.DestinationID != "" {
		did = req.DestinationID
	}
	ms := existing.MinSeverity
	if req.MinSeverity != "" {
		ms = req.MinSeverity
	}
	eventTypes := existing.EventTypes
	if req.EventTypes != nil {
		eventTypes, _ = json.Marshal(req.EventTypes)
	}
	hostGroupIDs := existing.HostGroupIds
	if req.HostGroupIDs != nil {
		hostGroupIDs, _ = json.Marshal(req.HostGroupIDs)
	}
	hostIDs := existing.HostIds
	if req.HostIDs != nil {
		hostIDs, _ = json.Marshal(req.HostIDs)
	}
	rules := existing.MatchRules
	if req.MatchRules != nil {
		rules, _ = json.Marshal(req.MatchRules)
	}
	en := existing.Enabled
	if req.Enabled != nil {
		en = *req.Enabled
	}
	var row db.NotificationRoute
	err = store.EventRules.Write(r.Context(), h.db.DB(r.Context()), id, func(q *db.Queries) (err error) {
		row, err = q.UpdateNotificationRoute(r.Context(), db.UpdateNotificationRouteParams{
			ID:            id,
			DestinationID: did,
			EventTypes:    eventTypes,
			MinSeverity:   ms,
			HostGroupIds:  hostGroupIDs,
			HostIds:       hostIDs,
			MatchRules:    rules,
			Enabled:       en,
		})
		return err
	})
	if writeNoRoom(w, err) {
		return
	}
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to update route")
		return
	}
	JSON(w, http.StatusOK, map[string]interface{}{"id": row.ID})
}

// DeleteRoute DELETE /notifications/routes/{id}
func (h *NotificationsHandler) DeleteRoute(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := h.q(r.Context()).DeleteNotificationRoute(r.Context(), id); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to delete")
		return
	}
	JSON(w, http.StatusOK, map[string]string{"ok": "true"})
}

// ListDeliveryLog GET /notifications/delivery-log
func (h *NotificationsHandler) ListDeliveryLog(w http.ResponseWriter, r *http.Request) {
	limit := int32(50)
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 32); err == nil && n > 0 && n <= 500 {
			limit = int32(n)
		}
	}
	offset := int32(0)
	if v := r.URL.Query().Get("offset"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 32); err == nil && n >= 0 {
			offset = int32(n)
		}
	}
	rows, err := h.q(r.Context()).ListNotificationDeliveryLog(r.Context(), db.ListNotificationDeliveryLogParams{
		Limit:  limit,
		Offset: offset,
	})
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to list log")
		return
	}
	out := make([]map[string]interface{}, len(rows))
	for i, row := range rows {
		out[i] = map[string]interface{}{
			"id":                  row.ID,
			"event_fingerprint":   row.EventFingerprint,
			"reference_type":      row.ReferenceType,
			"reference_id":        row.ReferenceID,
			"destination_id":      row.DestinationID,
			"event_type":          row.EventType,
			"status":              row.Status,
			"error_message":       notifications.StoredDeliveryError(nonEmptyText(row.ErrorMessage)),
			"attempt_count":       row.AttemptCount,
			"provider_message_id": row.ProviderMessageID,
			"created_at":          pgTime(row.CreatedAt),
			"updated_at":          pgTime(row.UpdatedAt),
		}
	}
	JSON(w, http.StatusOK, out)
}

// TestDestination POST /notifications/test
func (h *NotificationsHandler) TestDestination(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DestinationID string `json:"destination_id"`
	}
	if err := decodeJSON(r, &req); err != nil || req.DestinationID == "" {
		Error(w, http.StatusBadRequest, "destination_id required")
		return
	}
	d := h.db.DB(r.Context())
	if d == nil {
		Error(w, http.StatusInternalServerError, "No database available")
		return
	}
	if h.emit == nil {
		Error(w, http.StatusServiceUnavailable, "Notifications not configured")
		return
	}
	th := hostctx.TenantHostKey(r.Context())
	err := h.emit.EnqueueToDestination(r.Context(), d, th, req.DestinationID, notifications.Event{
		Type:          "test",
		Severity:      "informational",
		Title:         "PatchMon test notification",
		Message:       "This is a test message from PatchMon notification settings.",
		ReferenceType: "test",
		ReferenceID:   uuid.New().String(),
		Metadata:      map[string]interface{}{"source": "manual_test"},
	})
	if err != nil {
		switch {
		case errors.Is(err, notifications.ErrDestinationNotFound):
			Error(w, http.StatusNotFound, "Destination not found")
		case errors.Is(err, notifications.ErrDestinationDisabled):
			Error(w, http.StatusBadRequest, "Destination is disabled")
		case errors.Is(err, notifications.ErrRateLimited):
			Error(w, http.StatusTooManyRequests, "Too many notifications; try again shortly")
		case errors.Is(err, notifications.ErrNotificationsDisabled):
			Error(w, http.StatusServiceUnavailable, "Notifications not configured")
		default:
			Error(w, http.StatusInternalServerError, "Failed to enqueue test")
		}
		return
	}
	JSON(w, http.StatusOK, map[string]string{"status": "enqueued"})
}

// testSMTPRequest mirrors the encrypted destination config blob plus an
// optional override-`to`. All fields are optional: when the body is empty the
// handler loads and decrypts the saved destination config instead.
type testSMTPRequest struct {
	SMTPHost string `json:"smtp_host"`
	SMTPPort int    `json:"smtp_port"`
	Username string `json:"username"`
	Password string `json:"password"`
	From     string `json:"from"`
	FromName string `json:"from_name"`
	To       string `json:"to"`
	UseTLS   *bool  `json:"use_tls"`
	TLSMode  string `json:"tls_mode"`
	// AllowInsecureAuth permits PLAIN or LOGIN auth over cleartext. Only meaningful
	// with tls_mode=none; see mailer.Config.AllowInsecureAuth.
	AllowInsecureAuth bool `json:"allow_insecure_auth"`
}

// TestSMTP POST /notifications/destinations/{id}/test-smtp
//
// Synchronous SMTP probe. On transport failures returns 200 with
// {ok:false, stage, message} so the GUI can surface the failing stage; only
// 4xx/5xx is used for input/decrypt/DB errors that would prevent any attempt.
func (h *NotificationsHandler) TestSMTP(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		Error(w, http.StatusBadRequest, "id required")
		return
	}

	var override testSMTPRequest
	hasOverride := false
	if r.Body != nil && r.ContentLength != 0 {
		err := decodeJSON(r, &override)
		if refusedBody(w, err) {
			return
		}
		if err == nil {
			// AllowInsecureAuth is deliberately absent from this list. Including it would
			// let a caller post {"allow_insecure_auth":true} alone to flip hasOverride and
			// probe a saved destination with cleartext auth it never opted in to. Leaving
			// it out means such a body is ignored and the stored config is used instead.
			hasOverride = override.SMTPHost != "" || override.From != "" || override.To != "" ||
				override.SMTPPort != 0 || override.TLSMode != "" || override.UseTLS != nil ||
				override.Username != "" || override.Password != "" || override.FromName != ""
		}
	}

	dest, err := h.q(r.Context()).GetNotificationDestinationByID(r.Context(), id)
	if err != nil {
		Error(w, http.StatusNotFound, "Not found")
		return
	}
	if !isEmailChannel(dest.ChannelType) {
		Error(w, http.StatusBadRequest, "Not an email destination")
		return
	}

	cfg := override
	if !hasOverride {
		plain := dest.ConfigEncrypted
		if dest.ConfigEncrypted != "" && h.enc != nil {
			if d, derr := h.enc.Decrypt(dest.ConfigEncrypted); derr == nil {
				plain = d
			}
		}
		if plain == "" {
			Error(w, http.StatusBadRequest, "Destination has no SMTP config")
			return
		}
		var saved testSMTPRequest
		if err := json.Unmarshal([]byte(plain), &saved); err != nil {
			Error(w, http.StatusInternalServerError, "Failed to parse destination config")
			return
		}
		cfg = saved
	}

	if cfg.SMTPPort == 0 {
		cfg.SMTPPort = 587
	}
	if cfg.SMTPHost == "" || cfg.From == "" || cfg.To == "" {
		Error(w, http.StatusBadRequest, "smtp_host, from, and to are required")
		return
	}

	var legacy *bool
	if cfg.UseTLS != nil {
		legacy = cfg.UseTLS
	}
	mode := mailer.ResolveMode(cfg.TLSMode, legacy, cfg.SMTPPort)

	mc := mailer.Config{
		Host:     cfg.SMTPHost,
		Port:     cfg.SMTPPort,
		Username: cfg.Username,
		Password: cfg.Password,
		From:     cfg.From,
		FromName: cfg.FromName,
		TLSMode:  mode,
		// Only honoured for tls_mode=none; mailer.validate() rejects the
		// combination when this is false.
		AllowInsecureAuth: cfg.AllowInsecureAuth,
	}
	msg := mailer.Message{
		To:       cfg.To,
		Subject:  "PatchMon SMTP test",
		HTMLBody: `<p>If you can read this, your SMTP configuration works.</p><p style="color:#888;font-size:12px;">Sent by PatchMon</p>`,
	}

	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()

	if err := mailer.Send(ctx, mc, msg); err != nil {
		var se *mailer.SendError
		if errors.As(err, &se) {
			slog.Warn("smtp test failed", "destination_id", id, "stage", string(se.Stage), "tls_mode", string(mode), "error", se.Err)
			JSON(w, http.StatusOK, map[string]interface{}{
				"ok":       false,
				"stage":    string(se.Stage),
				"tls_mode": string(mode),
				"message":  se.PublicMessage(),
			})
			return
		}
		JSON(w, http.StatusOK, map[string]interface{}{
			"ok":       false,
			"stage":    "send",
			"tls_mode": string(mode),
			"message":  err.Error(),
		})
		return
	}

	JSON(w, http.StatusOK, map[string]interface{}{
		"ok":       true,
		"tls_mode": string(mode),
	})
}

func (h *NotificationsHandler) scheduledReportToMap(row db.ScheduledReport) map[string]interface{} {
	var def interface{}
	if len(row.Definition) > 0 {
		_ = json.Unmarshal(row.Definition, &def)
	}
	if def == nil {
		def = map[string]interface{}{}
	}
	var destIDs interface{}
	if len(row.DestinationIds) > 0 {
		_ = json.Unmarshal(row.DestinationIds, &destIDs)
	}
	if destIDs == nil {
		destIDs = []interface{}{}
	}
	return map[string]interface{}{
		"id":              row.ID,
		"name":            row.Name,
		"cron_expr":       row.CronExpr,
		"enabled":         row.Enabled,
		"definition":      def,
		"destination_ids": destIDs,
		"timezone":        row.Timezone,
		"next_run_at":     pgTime(row.NextRunAt),
		"last_run_at":     pgTime(row.LastRunAt),
		"created_at":      pgTime(row.CreatedAt),
		"updated_at":      pgTime(row.UpdatedAt),
	}
}

// ListScheduledReports GET /notifications/scheduled-reports
func (h *NotificationsHandler) ListScheduledReports(w http.ResponseWriter, r *http.Request) {
	place := placeForStored(w, r, h.db, store.ScheduledReports)
	if place == nil {
		return
	}
	defer place.done()
	rows, err := h.q(r.Context()).ListScheduledReports(r.Context())
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to list")
		return
	}
	out := make([]map[string]interface{}, len(rows))
	for i := range rows {
		out[i] = h.scheduledReportToMap(rows[i])
	}
	place.json(out)
}

// reportDestinations returns the IDs to store: each existing destination once. It answers the request when there are too many.
func (h *NotificationsHandler) reportDestinations(w http.ResponseWriter, r *http.Request, ids []string) ([]byte, bool) {
	rows, err := h.q(r.Context()).ListNotificationDestinationNames(r.Context())
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to read the destinations")
		return nil, false
	}
	exists := make(map[string]bool, len(rows))
	for _, row := range rows {
		exists[row.ID] = true
	}
	ids = slices.DeleteFunc(notifications.UniqueDestinationIDs(ids), func(id string) bool { return !exists[id] })
	if len(ids) > notifications.MaxReportDestinations {
		Error(w, http.StatusBadRequest, fmt.Sprintf("A report can be sent to at most %d destinations. This one has %d: remove some and save again.", notifications.MaxReportDestinations, len(ids)))
		return nil, false
	}
	b, _ := json.Marshal(ids)
	return b, true
}

// CreateScheduledReport POST /notifications/scheduled-reports
func (h *NotificationsHandler) CreateScheduledReport(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name           string                 `json:"name" max:"255"`
		CronExpr       string                 `json:"cron_expr" max:"255"`
		Enabled        *bool                  `json:"enabled"`
		Definition     map[string]interface{} `json:"definition" max:"524288"`
		DestinationIDs []string               `json:"destination_ids" max:"65536"`
	}
	if err := decodeJSON(r, &req); err != nil || req.Name == "" {
		Error(w, http.StatusBadRequest, "name required")
		return
	}
	cron := req.CronExpr
	if cron == "" {
		cron = "0 8 * * *"
	}
	tz := h.timezoneForRequest(r.Context())
	def, _ := json.Marshal(req.Definition)
	if len(def) == 0 || string(def) == "null" {
		def = []byte("{}")
	}
	if err := notifications.CheckReportDefinition(def); err != nil {
		Error(w, http.StatusBadRequest, err.Error())
		return
	}
	def, err := notifications.SetReportClient(r.Context(), h.db.DB(r.Context()), def)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to read the host groups")
		return
	}
	dest, ok := h.reportDestinations(w, r, req.DestinationIDs)
	if !ok {
		return
	}
	en := true
	if req.Enabled != nil {
		en = *req.Enabled
	}
	next, err := notifications.NextCronRun(cron, tz, time.Now())
	if err != nil {
		Error(w, http.StatusBadRequest, "Invalid cron_expr")
		return
	}
	id := uuid.New().String()
	var row db.ScheduledReport
	err = store.ScheduledReports.Write(r.Context(), h.db.DB(r.Context()), id, func(q *db.Queries) (err error) {
		row, err = q.CreateScheduledReport(r.Context(), db.CreateScheduledReportParams{
			ID:             id,
			Name:           req.Name,
			CronExpr:       cron,
			Enabled:        en,
			Definition:     def,
			DestinationIds: dest,
			Timezone:       tz,
			NextRunAt:      pgtime.From(next),
			LastRunAt:      pgtype.Timestamp{Valid: false},
		})
		return err
	})
	if writeNoRoom(w, err) {
		return
	}
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to create")
		return
	}
	// Enqueue the first run at the computed next_run_at (event-driven).
	if en {
		_ = queue.EnqueueScheduledReportAt(h.qc, id, hostFromRequest(r), next)
	}
	JSON(w, http.StatusCreated, h.scheduledReportToMap(row))
}

var errReportLeavesClient = errors.New("The host groups of this report no longer belong to the client it was saved for. Choose other host groups, or create a new report.") //nolint:staticcheck // shown to the user as it is

// reportKeepsClient holds the row until the save ends, so that the hourly job cannot store a client in between.
func reportKeepsClient(ctx context.Context, q *db.Queries, id string, def []byte) error {
	stored, err := q.LockScheduledReportDefinition(ctx, id)
	if err != nil {
		return err
	}
	groups, err := q.ListHostGroups(ctx)
	if err != nil {
		return err
	}
	existing := make([]string, len(groups))
	for i, g := range groups {
		existing[i] = g.ID
	}
	if notifications.ReportLeavesClient(stored, def, existing) {
		return errReportLeavesClient
	}
	return nil
}

// UpdateScheduledReport PUT /notifications/scheduled-reports/{id}
func (h *NotificationsHandler) UpdateScheduledReport(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		Name           string                 `json:"name" max:"255"`
		CronExpr       string                 `json:"cron_expr" max:"255"`
		Enabled        *bool                  `json:"enabled"`
		Definition     map[string]interface{} `json:"definition" max:"524288"`
		DestinationIDs []string               `json:"destination_ids" max:"65536"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	ex, err := h.q(r.Context()).GetScheduledReportByID(r.Context(), id)
	if err != nil {
		Error(w, http.StatusNotFound, "Not found")
		return
	}
	name := ex.Name
	if req.Name != "" {
		name = req.Name
	}
	cron := ex.CronExpr
	if req.CronExpr != "" {
		cron = req.CronExpr
	}
	// Preserve the stored timezone; refresh from current tenant settings
	// only when the cron expression changes.
	tz := ex.Timezone
	if tz == "" {
		tz = h.timezoneForRequest(r.Context())
	}
	en := ex.Enabled
	if req.Enabled != nil {
		en = *req.Enabled
	}
	var def []byte
	if req.Definition != nil {
		def, _ = json.Marshal(req.Definition)
		if err := notifications.CheckReportDefinition(def); err != nil {
			Error(w, http.StatusBadRequest, err.Error())
			return
		}
		if def, err = notifications.SetReportClient(r.Context(), h.db.DB(r.Context()), def); err != nil {
			Error(w, http.StatusInternalServerError, "Failed to read the host groups")
			return
		}
	}
	dest := ex.DestinationIds
	if req.DestinationIDs != nil {
		var ok bool
		if dest, ok = h.reportDestinations(w, r, req.DestinationIDs); !ok {
			return
		}
	}
	nextAt := ex.NextRunAt
	if req.CronExpr != "" {
		if n, err := notifications.NextCronRun(cron, tz, time.Now()); err == nil {
			nextAt = pgtime.From(n)
		}
	}
	var row db.ScheduledReport
	err = store.ScheduledReports.Write(r.Context(), h.db.DB(r.Context()), id, func(q *db.Queries) (err error) {
		if def != nil {
			if err := reportKeepsClient(r.Context(), q, id, def); err != nil {
				return err
			}
		}
		row, err = q.UpdateScheduledReport(r.Context(), db.UpdateScheduledReportParams{
			ID:             id,
			Name:           name,
			CronExpr:       cron,
			Enabled:        en,
			Definition:     def,
			DestinationIds: dest,
			Timezone:       tz,
			NextRunAt:      nextAt,
			LastRunAt:      ex.LastRunAt,
		})
		return err
	})
	if writeNoRoom(w, err) {
		return
	}
	if errors.Is(err, errReportLeavesClient) {
		Error(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to update")
		return
	}
	// Re-enqueue if enabled and schedule changed (dedup handles existing tasks).
	if en && nextAt.Valid {
		_ = queue.EnqueueScheduledReportAt(h.qc, id, hostFromRequest(r), nextAt.Time)
	}
	JSON(w, http.StatusOK, h.scheduledReportToMap(row))
}

// RunScheduledReportNow POST /notifications/scheduled-reports/{id}/run-now
func (h *NotificationsHandler) RunScheduledReportNow(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		Error(w, http.StatusBadRequest, "id required")
		return
	}
	ex, err := h.q(r.Context()).GetScheduledReportByID(r.Context(), id)
	if err != nil {
		Error(w, http.StatusNotFound, "Not found")
		return
	}
	if !ex.Enabled {
		Error(w, http.StatusBadRequest, "Report is disabled")
		return
	}
	// Enqueue immediately for instant execution.
	if err := queue.EnqueueScheduledReportAt(h.qc, id, hostFromRequest(r), time.Now()); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to schedule report")
		return
	}
	JSON(w, http.StatusOK, map[string]string{"status": "scheduled"})
}

// DeleteScheduledReport DELETE /notifications/scheduled-reports/{id}
func (h *NotificationsHandler) DeleteScheduledReport(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := h.q(r.Context()).DeleteScheduledReport(r.Context(), id); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to delete")
		return
	}
	JSON(w, http.StatusOK, map[string]string{"ok": "true"})
}

func pgTime(t pgtype.Timestamp) interface{} {
	if !t.Valid {
		return nil
	}
	return t.Time.UTC().Format(time.RFC3339)
}
