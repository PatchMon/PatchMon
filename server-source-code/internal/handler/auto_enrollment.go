package handler

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/agents"
	"github.com/PatchMon/PatchMon/server-source-code/internal/authfail"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientip"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/crypto/bcrypt"
)

type enrollHostStore interface {
	Count(ctx context.Context) (int, error)
	GetByID(ctx context.Context, id string) (*models.Host, error)
	GetByMachineIDAndName(ctx context.Context, machineID, friendlyName string) (*models.Host, error)
	CreateWithGroups(ctx context.Context, h *models.Host, groupIDs []string, check store.PolicyWriteCheck) error
	ReissueApiKey(ctx context.Context, id, apiKeyHash string) (bool, error)
}

type agentPresence interface {
	Get(apiID string) agentregistry.ConnectionInfo
}

type AutoEnrollmentHandler struct {
	tokens     *store.AutoEnrollmentStore
	hostGroups *store.HostGroupsStore
	hosts      enrollHostStore
	settings   *store.SettingsStore
	presence   agentPresence
	log        *slog.Logger
	cfg        *config.Config
	guard      *PolicyGuard
	loopNotes  *CoordinationLoopNotifier
	perms      *store.PermissionsStore
}

// WithPermissions lets a token carry only the host scopes its creator's role covers.
func (h *AutoEnrollmentHandler) WithPermissions(p *store.PermissionsStore) *AutoEnrollmentHandler {
	h.perms = p
	return h
}

// WithCoordinationLoops records when enrolment into a default group puts a host in a loop of after rules.
func (h *AutoEnrollmentHandler) WithCoordinationLoops(n *CoordinationLoopNotifier) *AutoEnrollmentHandler {
	h.loopNotes = n
	return h
}

// WithPolicyGuard refuses a token default group whose policy the caller could not set up for a host.
func (h *AutoEnrollmentHandler) WithPolicyGuard(g *PolicyGuard) *AutoEnrollmentHandler {
	h.guard = g
	return h
}

func (h *AutoEnrollmentHandler) groupRefused(w http.ResponseWriter, r *http.Request, groupID string) bool {
	err := h.guard.GroupRefusal(r, groupID)
	if err == nil {
		return false
	}
	if !writePolicyPermissionError(w, err) {
		h.log.Error("auto-enrollment: could not check the default group's policy", "error", err)
		Error(w, http.StatusInternalServerError, "Failed to check the host group's policy")
	}
	return true
}

func NewAutoEnrollmentHandler(tokens *store.AutoEnrollmentStore, hostGroups *store.HostGroupsStore, hosts *store.HostsStore, settings *store.SettingsStore, presence agentPresence, log *slog.Logger, cfg *config.Config) *AutoEnrollmentHandler {
	return &AutoEnrollmentHandler{tokens: tokens, hostGroups: hostGroups, hosts: hosts, settings: settings, presence: presence, log: log, cfg: cfg}
}

// List handles GET /auto-enrollment/tokens
func (h *AutoEnrollmentHandler) List(w http.ResponseWriter, r *http.Request) {
	place := placeForRows(w, r, h.tokens, `SELECT allowed_ip_ranges, metadata, scopes FROM auto_enrollment_tokens`)
	if place == nil {
		return
	}
	defer place.done()
	rows, err := h.tokens.List(r.Context())
	if err != nil {
		if h.log != nil {
			h.log.Error("auto-enrollment list failed", "error", err)
		}
		Error(w, http.StatusInternalServerError, "Failed to list tokens")
		return
	}
	items := make([]store.TokenListItem, len(rows))
	for i, row := range rows {
		items[i] = store.RowToTokenListItem(row)
	}
	place.json(items)
}

// GetByID handles GET /auto-enrollment/tokens/{tokenId}
func (h *AutoEnrollmentHandler) GetByID(w http.ResponseWriter, r *http.Request) {
	tokenID := chi.URLParam(r, "tokenId")
	row, err := h.tokens.GetByID(r.Context(), tokenID)
	if err != nil {
		Error(w, http.StatusNotFound, "Token not found")
		return
	}
	JSON(w, http.StatusOK, store.IDRowToTokenListItem(row))
}

// Create handles POST /auto-enrollment/tokens
func (h *AutoEnrollmentHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TokenName          string          `json:"token_name"`
		AllowedIPRanges    []string        `json:"allowed_ip_ranges" max:"65536"`
		MaxHostsPerDay     *int32          `json:"max_hosts_per_day"`
		DefaultHostGroupID *string         `json:"default_host_group_id"`
		ExpiresAt          *string         `json:"expires_at"`
		Metadata           json.RawMessage `json:"metadata" max:"16384"`
		Scopes             json.RawMessage `json:"scopes" max:"16384"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if req.TokenName == "" || len(req.TokenName) > 255 {
		Error(w, http.StatusBadRequest, "Token name is required (max 255 characters)")
		return
	}
	var expiresAt pgtype.Timestamp
	if req.ExpiresAt != nil {
		var err error
		if expiresAt, err = parseTokenExpiry(*req.ExpiresAt); err != nil {
			Error(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	if req.DefaultHostGroupID != nil && *req.DefaultHostGroupID != "" {
		if _, err := h.hostGroups.GetByID(r.Context(), *req.DefaultHostGroupID); err != nil {
			Error(w, http.StatusBadRequest, "Host group not found")
			return
		}
		if h.groupRefused(w, r, *req.DefaultHostGroupID) {
			return
		}
	}

	ranges, _ := json.Marshal(req.AllowedIPRanges)
	if noRoom(w, r, h.tokens, "tokens", 0, len(ranges)+len(req.Metadata)+len(req.Scopes), storedTokens, "") {
		return
	}

	// Parse metadata to check integration_type for scope validation
	var metaMap map[string]interface{}
	if len(req.Metadata) > 0 {
		_ = json.Unmarshal(req.Metadata, &metaMap)
	}
	if metaMap == nil {
		metaMap = map[string]interface{}{}
	}
	if _, ok := metaMap["integration_type"]; !ok {
		metaMap["integration_type"] = "proxmox-lxc"
	}
	metadataBytes, _ := json.Marshal(metaMap)

	integrationType, _ := metaMap["integration_type"].(string)

	// Validate scopes for API tokens
	var scopesBytes []byte
	if integrationType == "api" && len(req.Scopes) > 0 && string(req.Scopes) != "null" {
		scopes, err := readScopes(nil, req.Scopes)
		if err != nil {
			Error(w, http.StatusBadRequest, err.Error())
			return
		}
		if refused := scopeRefusal(h.mayGiveHostAction(r), nil, scopes); refused != "" {
			Error(w, http.StatusForbidden, refused)
			return
		}
		scopesBytes, _ = json.Marshal(scopes)
	}

	tokenKey, tokenSecret, hashedSecret, err := generateEnrollmentCredentials()
	if err != nil {
		if h.log != nil {
			h.log.Error("auto-enrollment generate credentials failed", "error", err)
		}
		msg := "Failed to generate token credentials"
		if h.cfg != nil && h.cfg.Env == "development" {
			msg = "Failed to generate token credentials: " + err.Error()
		}
		Error(w, http.StatusInternalServerError, msg)
		return
	}

	maxHostsPerDay := int32(100)
	if req.MaxHostsPerDay != nil && *req.MaxHostsPerDay >= 1 && *req.MaxHostsPerDay <= 1000 {
		maxHostsPerDay = *req.MaxHostsPerDay
	}

	allowedIPRanges := req.AllowedIPRanges
	if allowedIPRanges == nil {
		allowedIPRanges = []string{}
	}

	var hostGroupID *string
	if req.DefaultHostGroupID != nil && *req.DefaultHostGroupID != "" {
		hostGroupID = req.DefaultHostGroupID
	}

	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	var createdByUserID *string
	if userID != "" {
		createdByUserID = &userID
	}

	now := pgtime.Now()
	id := uuid.New().String()

	err = h.tokens.Create(r.Context(), db.CreateAutoEnrollmentTokenParams{
		ID:                 id,
		TokenName:          req.TokenName,
		TokenKey:           tokenKey,
		TokenSecret:        hashedSecret,
		CreatedByUserID:    createdByUserID,
		IsActive:           true,
		AllowedIpRanges:    allowedIPRanges,
		MaxHostsPerDay:     maxHostsPerDay,
		DefaultHostGroupID: hostGroupID,
		ExpiresAt:          expiresAt,
		Metadata:           metadataBytes,
		Scopes:             scopesBytes,
		UpdatedAt:          now,
	})
	if errors.Is(err, store.ErrTokenOwner) {
		Error(w, http.StatusConflict, "A client user cannot own an active token")
		return
	}
	if err != nil {
		if h.log != nil {
			h.log.Error("auto-enrollment create failed", "error", err)
		}
		msg := "Failed to create token"
		if h.cfg != nil && h.cfg.Env == "development" {
			msg = "Failed to create token: " + err.Error()
		}
		Error(w, http.StatusInternalServerError, msg)
		return
	}

	// Fetch back with joins so we have host_groups and users in response
	row, err := h.tokens.GetByID(r.Context(), id)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Token created but failed to retrieve")
		return
	}
	item := store.IDRowToTokenListItem(row)

	JSON(w, http.StatusCreated, map[string]interface{}{
		"message": "Auto-enrollment token created successfully",
		"token": map[string]interface{}{
			"id":                 item.ID,
			"token_name":         item.TokenName,
			"token_key":          tokenKey,
			"token_secret":       tokenSecret,
			"max_hosts_per_day":  item.MaxHostsPerDay,
			"default_host_group": item.HostGroups,
			"created_by":         item.Users,
			"expires_at":         item.ExpiresAt,
			"scopes":             item.Scopes,
		},
		"warning": "Save the token_secret now - it cannot be retrieved later!",
	})
}

// parseTokenExpiry reads a time without a zone as UTC, and "" as no expiry.
func parseTokenExpiry(s string) (pgtype.Timestamp, error) {
	if s == "" {
		return pgtype.Timestamp{}, nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t, err = time.Parse("2006-01-02T15:04", s)
	}
	t = t.Truncate(time.Millisecond)
	if year := t.UTC().Year(); err != nil || year < 1 || year > 9999 {
		return pgtype.Timestamp{}, errors.New("expires_at must be a date and time such as 2026-12-31T23:59:00Z")
	}
	return pgtime.From(t), nil
}

// Update handles PATCH /auto-enrollment/tokens/{tokenId}
func (h *AutoEnrollmentHandler) Update(w http.ResponseWriter, r *http.Request) {
	tokenID := chi.URLParam(r, "tokenId")

	var req struct {
		TokenName          *string         `json:"token_name"`
		IsActive           *bool           `json:"is_active"`
		MaxHostsPerDay     *int32          `json:"max_hosts_per_day"`
		AllowedIPRanges    *[]string       `json:"allowed_ip_ranges" max:"65536"`
		ExpiresAt          *string         `json:"expires_at"`
		DefaultHostGroupID *string         `json:"default_host_group_id"`
		Scopes             json.RawMessage `json:"scopes" max:"16384"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if req.TokenName != nil && (*req.TokenName == "" || len(*req.TokenName) > 255) {
		Error(w, http.StatusBadRequest, "Token name must be between 1 and 255 characters")
		return
	}
	if req.MaxHostsPerDay != nil && (*req.MaxHostsPerDay < 1 || *req.MaxHostsPerDay > 1000) {
		Error(w, http.StatusBadRequest, "Max hosts per day must be between 1 and 1000")
		return
	}
	var expiresAt pgtype.Timestamp
	if req.ExpiresAt != nil {
		var err error
		if expiresAt, err = parseTokenExpiry(*req.ExpiresAt); err != nil {
			Error(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if req.DefaultHostGroupID != nil && *req.DefaultHostGroupID != "" {
		if _, err := h.hostGroups.GetByID(r.Context(), *req.DefaultHostGroupID); err != nil {
			Error(w, http.StatusBadRequest, "Host group not found")
			return
		}
		if h.groupRefused(w, r, *req.DefaultHostGroupID) {
			return
		}
	}
	if ranges, _ := json.Marshal(req.AllowedIPRanges); req.AllowedIPRanges != nil || len(req.Scopes) > 0 {
		// The old size is not known here, so an entry of a usual size is always let through.
		if noRoom(w, r, h.tokens, "tokens", 4096, len(ranges)+len(req.Scopes), storedTokens, tokenID) {
			return
		}
	}
	newScopes := len(req.Scopes) > 0 && string(req.Scopes) != "null"
	var may func(action string) bool
	if newScopes {
		may = h.mayGiveHostAction(r)
	}

	err := h.tokens.Edit(r.Context(), tokenID, func(t *db.AutoEnrollmentToken) error {
		if newScopes {
			if store.TokenIntegrationType(t.Metadata) != store.IntegrationTypeAPI {
				return invalidSetting{&scopeError{"Scopes can only be updated for API integration tokens"}}
			}
			var stored map[string][]string
			_ = json.Unmarshal(t.Scopes, &stored)
			scopes, err := readScopes(stored, req.Scopes)
			if err != nil {
				return invalidSetting{err}
			}
			if refused := scopeRefusal(may, stored, scopes); refused != "" {
				return settingsRefusal(refused)
			}
			t.Scopes, _ = json.Marshal(scopes)
		}
		if req.TokenName != nil {
			t.TokenName = *req.TokenName
		}
		if req.IsActive != nil {
			t.IsActive = *req.IsActive
		}
		if req.MaxHostsPerDay != nil {
			t.MaxHostsPerDay = *req.MaxHostsPerDay
		}
		if req.AllowedIPRanges != nil {
			t.AllowedIpRanges = *req.AllowedIPRanges
		}
		if t.AllowedIpRanges == nil {
			t.AllowedIpRanges = []string{}
		}
		if req.ExpiresAt != nil {
			t.ExpiresAt = expiresAt
		}
		if req.DefaultHostGroupID != nil {
			t.DefaultHostGroupID = strOrNil(*req.DefaultHostGroupID)
		}
		return nil
	})
	if errors.Is(err, store.ErrTokenOwner) {
		Error(w, http.StatusConflict, "This token belongs to a client user, so it cannot be active. Delete it and create a new one")
		return
	}
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "Token not found")
		return
	}
	if err != nil {
		writeSettingsEditError(w, err, "Failed to update token")
		return
	}

	row, err := h.tokens.GetByID(r.Context(), tokenID)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Token updated but failed to retrieve")
		return
	}
	item := store.IDRowToTokenListItem(row)

	JSON(w, http.StatusOK, map[string]interface{}{
		"message": "Token updated successfully",
		"token":   item,
	})
}

// Delete handles DELETE /auto-enrollment/tokens/{tokenId}
func (h *AutoEnrollmentHandler) Delete(w http.ResponseWriter, r *http.Request) {
	tokenID := chi.URLParam(r, "tokenId")

	existing, err := h.tokens.GetRaw(r.Context(), tokenID)
	if err != nil {
		Error(w, http.StatusNotFound, "Token not found")
		return
	}

	if err := h.tokens.Delete(r.Context(), tokenID); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to delete token")
		return
	}

	JSON(w, http.StatusOK, map[string]interface{}{
		"message": "Auto-enrollment token deleted successfully",
		"deleted_token": map[string]string{
			"id":         existing.ID,
			"token_name": existing.TokenName,
		},
	})
}

func (h *AutoEnrollmentHandler) refuseIntegrationToken(ctx context.Context, w http.ResponseWriter, token db.AutoEnrollmentToken) bool {
	integrationType := store.TokenIntegrationType(token.Metadata)
	if !store.IsIntegrationType(integrationType) {
		return false
	}
	if h.log != nil {
		h.log.Warn("auto-enrollment refused: the token belongs to an integration", "token_id", token.ID, "integration_type", integrationType, "context", hostctx.TenantHostKey(ctx))
	}
	JSON(w, http.StatusUnauthorized, map[string]string{"error": "Invalid or inactive token"})
	return true
}

// Enroll handles POST /auto-enrollment/enroll.
// Auth via X-Auto-Enrollment-Key and X-Auto-Enrollment-Secret headers.
// Body: { "friendly_name": "...", "machine_id": "...", "host_id": "...", "metadata": {...} }
func (h *AutoEnrollmentHandler) Enroll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		Error(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	tokenKey := r.Header.Get("X-Auto-Enrollment-Key")
	tokenSecret := r.Header.Get("X-Auto-Enrollment-Secret")
	if tokenKey == "" || tokenSecret == "" {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "Auto-enrollment credentials required"})
		return
	}

	ctx := r.Context()
	token, err := h.tokens.GetByKey(ctx, tokenKey)
	if authfail.Outage(err) {
		authfail.WriteUnavailable(w, "auto-enrollment token", err)
		return
	}
	if err != nil {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "Invalid or inactive token"})
		return
	}
	if !token.IsActive {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "Invalid or inactive token"})
		return
	}
	if err := bcrypt.CompareHashAndPassword([]byte(token.TokenSecret), []byte(tokenSecret)); err != nil {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "Invalid token secret"})
		return
	}
	if h.refuseIntegrationToken(ctx, w, token) {
		return
	}
	if token.ExpiresAt.Valid && token.ExpiresAt.Time.Before(time.Now()) {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "Token expired"})
		return
	}

	if len(token.AllowedIpRanges) > 0 {
		clientIP := clientIPFromRequest(r)
		if !ipAllowed(clientIP, token.AllowedIpRanges) {
			if h.log != nil {
				h.log.Warn("Auto-enrollment attempt from unauthorized IP", "ip", clientIP)
			}
			JSON(w, http.StatusForbidden, map[string]string{"error": "IP address not authorized for this token"})
			return
		}
	}

	var req struct {
		FriendlyName string          `json:"friendly_name"`
		MachineID    string          `json:"machine_id"`
		HostID       string          `json:"host_id"`
		Metadata     json.RawMessage `json:"metadata"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if req.FriendlyName == "" || len(req.FriendlyName) > 255 {
		Error(w, http.StatusBadRequest, "Friendly name is required (max 255 characters)")
		return
	}
	if req.MachineID != "" && len(req.MachineID) > 255 {
		Error(w, http.StatusBadRequest, "Machine ID must be between 1 and 255 characters if provided")
		return
	}
	if req.HostID != "" && !util.ValidHostID(req.HostID) {
		Error(w, http.StatusBadRequest, "Invalid host_id")
		return
	}

	if req.HostID != "" {
		existing, err := h.hosts.GetByID(ctx, req.HostID)
		if err != nil {
			if h.log != nil {
				h.log.Error("auto-enrollment host_id lookup failed", "error", err)
			}
			Error(w, http.StatusInternalServerError, "Failed to enroll host")
			return
		}
		if existing == nil {
			if h.log != nil {
				h.log.Info("Auto-enrollment host_id not found, enrolling as a new host", "host_id", req.HostID, "token", token.TokenName)
			}
		} else {
			h.reenrolExistingHost(ctx, w, r, existing, token, req.MachineID)
			return
		}
	}

	full, err := h.tokens.DailyLimitReached(ctx, token.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "Invalid or inactive token"})
		return
	}
	if err != nil {
		if h.log != nil {
			h.log.Error("auto-enrollment daily limit check failed", "error", err)
		}
		Error(w, http.StatusInternalServerError, "Failed to enroll host")
		return
	}
	if full {
		writeEnrolmentDailyLimit(w)
		return
	}

	host, apiKey, ok := h.createEnrolledHost(ctx, w, req.FriendlyName, req.MachineID, token.DefaultHostGroupID, token.ID, enrolPlatform(req.Metadata))
	if !ok {
		return
	}

	if h.log != nil {
		h.log.Info("Auto-enrolled host", "friendly_name", req.FriendlyName, "host_id", host.ID, "token", token.TokenName)
	}

	JSON(w, http.StatusCreated, enrolResponse("Host enrolled successfully", host, apiKey, h.hostGroupBrief(ctx, token.DefaultHostGroupID), false))
}

func writeEnrolmentDailyLimit(w http.ResponseWriter) {
	JSON(w, http.StatusTooManyRequests, map[string]interface{}{
		"error":   "Rate limit exceeded",
		"message": "Maximum hosts per day allowed for this token",
	})
}

func (h *AutoEnrollmentHandler) hostGroupBrief(ctx context.Context, groupID *string) *store.HostGroupBrief {
	if groupID == nil || *groupID == "" || h.hostGroups == nil {
		return nil
	}
	hg, _ := h.hostGroups.GetByID(ctx, *groupID)
	if hg == nil {
		return nil
	}
	color := ""
	if hg.Color != nil {
		color = *hg.Color
	}
	return &store.HostGroupBrief{ID: hg.ID, Name: hg.Name, Color: color}
}

func enrolResponse(message string, host *models.Host, apiKey string, hostGroup *store.HostGroupBrief, reenrolled bool) map[string]interface{} {
	res := map[string]interface{}{
		"message": message,
		"host": map[string]interface{}{
			"id":            host.ID,
			"friendly_name": host.FriendlyName,
			"api_id":        host.ApiID,
			"api_key":       apiKey,
			"host_group":    hostGroup,
			"status":        host.Status,
		},
	}
	if reenrolled {
		res["reenrolled"] = true
	}
	return res
}

type reenrolOutcome int

const (
	reenrolReissue reenrolOutcome = iota
	reenrolHostReporting
	reenrolNotReenrollable
	reenrolCooldown
)

const (
	reenrolCodeHostReporting    = "host_reporting"
	reenrolCodeNotReenrollable  = "host_not_reenrollable"
	reenrolCodeCooldown         = "reenrol_cooldown"
	enrolCodeMachineIDMatch     = "machine_id_match"
	reenrolCooldownPeriod       = 60 * time.Second
	reenrolHostReportingMessage = "This host is already reporting to PatchMon. If its agent is broken, reinstall it with the install command on the host's page, or regenerate its credentials."
)

func decideReenrol(existing *models.Host, tokenID, machineID string, agentSeen bool, now time.Time) reenrolOutcome {
	switch {
	case existing.HasReported() || agentSeen:
		return reenrolHostReporting
	case existing.EnrolmentTokenID == nil || *existing.EnrolmentTokenID != tokenID:
		return reenrolNotReenrollable
	case !sameEnrolMachine(existing.EnrolmentMachineID, machineID):
		return reenrolNotReenrollable
	case existing.CredentialsReissuedAt != nil && now.Sub(*existing.CredentialsReissuedAt) < reenrolCooldownPeriod:
		return reenrolCooldown
	}
	return reenrolReissue
}

// A host_id alone is not secret, so re-issue is also bound to the machine_id
// the row was enrolled with.
func sameEnrolMachine(enrolled *string, machineID string) bool {
	stored := ""
	if enrolled != nil {
		stored = util.NormaliseMachineID(*enrolled)
	}
	return stored == util.NormaliseMachineID(machineID)
}

func usableMachineID(machineID string) bool {
	return !strings.HasPrefix(machineID, "pending-") && util.NormaliseMachineID(machineID) != ""
}

func (h *AutoEnrollmentHandler) agentSeen(apiID string) bool {
	if h.presence == nil {
		return false
	}
	info := h.presence.Get(apiID)
	return info.Connected || info.LastConnectedAt != nil || info.DisconnectedAt != nil
}

func (h *AutoEnrollmentHandler) reenrolExistingHost(ctx context.Context, w http.ResponseWriter, r *http.Request, existing *models.Host, token db.AutoEnrollmentToken, machineID string) {
	refuse := func(outcome reenrolOutcome) {
		status, code, message := http.StatusConflict, reenrolCodeHostReporting, reenrolHostReportingMessage
		switch outcome {
		case reenrolNotReenrollable:
			code = reenrolCodeNotReenrollable
			message = "This host was added to PatchMon another way and cannot be re-enrolled with this token. Use the install command on the host's page."
		case reenrolCooldown:
			status, code = http.StatusTooManyRequests, reenrolCodeCooldown
			message = "Credentials for this host were re-issued less than a minute ago. Try again shortly."
		}
		if h.log != nil {
			h.log.Info("Auto-enrollment re-enrol refused", "code", code, "host_id", existing.ID, "token", token.TokenName, "ip", clientIPFromRequest(r))
		}
		body := map[string]string{"error": message, "code": code, "host_id": existing.ID}
		if existing.EnrolmentTokenID != nil && *existing.EnrolmentTokenID == token.ID {
			body["friendly_name"] = existing.FriendlyName
		}
		JSON(w, status, body)
	}

	if outcome := decideReenrol(existing, token.ID, machineID, h.agentSeen(existing.ApiID), time.Now()); outcome != reenrolReissue {
		refuse(outcome)
		return
	}

	apiKey := hex.EncodeToString(mustRand(32))
	apiKeyHash, err := bcrypt.GenerateFromPassword([]byte(apiKey), 10)
	if err != nil {
		if h.log != nil {
			h.log.Error("auto-enrollment bcrypt failed", "error", err)
		}
		Error(w, http.StatusInternalServerError, "Failed to generate credentials")
		return
	}
	reissued, err := h.hosts.ReissueApiKey(ctx, existing.ID, string(apiKeyHash))
	if err != nil {
		if h.log != nil {
			h.log.Error("auto-enrollment re-issue failed", "error", err)
		}
		Error(w, http.StatusInternalServerError, "Failed to enroll host")
		return
	}
	if !reissued {
		current, err := h.hosts.GetByID(ctx, existing.ID)
		if err != nil || current == nil || current.HasReported() {
			refuse(reenrolHostReporting)
			return
		}
		refuse(reenrolCooldown)
		return
	}

	if h.log != nil {
		h.log.Info("Auto-enrolment re-issued credentials", "host_id", existing.ID, "token", token.TokenName, "ip", clientIPFromRequest(r))
	}
	JSON(w, http.StatusOK, enrolResponse("Host credentials re-issued", existing, apiKey, nil, true))
}

func (h *AutoEnrollmentHandler) createEnrolledHost(ctx context.Context, w http.ResponseWriter, friendlyName, machineID string, defaultGroupID *string, tokenID string, expectedPlatform *string) (*models.Host, string, bool) {
	machineID = strings.TrimSpace(machineID)
	usable := usableMachineID(machineID)
	if usable {
		existing, err := h.hosts.GetByMachineIDAndName(ctx, machineID, friendlyName)
		if err != nil {
			if h.log != nil {
				h.log.Error("auto-enrollment machine_id lookup failed", "error", err)
			}
			Error(w, http.StatusInternalServerError, "Failed to enroll host")
			return nil, "", false
		}
		if existing != nil {
			if h.log != nil {
				h.log.Info("Auto-enrollment skipped, host already enrolled", "code", enrolCodeMachineIDMatch, "friendly_name", existing.FriendlyName, "host_id", existing.ID)
			}
			JSON(w, http.StatusConflict, map[string]string{
				"error":         "Host already enrolled",
				"code":          enrolCodeMachineIDMatch,
				"friendly_name": existing.FriendlyName,
			})
			return nil, "", false
		}
	}

	apiID := "patchmon_" + hex.EncodeToString(mustRand(8))
	apiKey := hex.EncodeToString(mustRand(32))
	apiKeyHash, err := bcrypt.GenerateFromPassword([]byte(apiKey), 10)
	if err != nil {
		if h.log != nil {
			h.log.Error("auto-enrollment bcrypt failed", "error", err)
		}
		Error(w, http.StatusInternalServerError, "Failed to generate credentials")
		return nil, "", false
	}

	complianceEnabled := true
	complianceOnDemandOnly := true
	if h.settings != nil {
		if s, _ := h.settings.GetFirst(ctx); s != nil {
			switch s.DefaultComplianceMode {
			case "disabled":
				complianceEnabled = false
			case "enabled":
				complianceOnDemandOnly = false
			default:
				complianceOnDemandOnly = true
			}
		}
	}

	if !usable && !strings.HasPrefix(machineID, "pending-") {
		machineID = "pending-" + uuid.New().String()
	}

	host := newPendingHost(friendlyName, machineID, apiID, string(apiKeyHash))
	host.ExpectedPlatform = expectedPlatform
	host.ComplianceEnabled = complianceEnabled
	host.ComplianceOnDemandOnly = complianceOnDemandOnly
	if tokenID != "" {
		host.EnrolmentTokenID = &tokenID
	}
	if usable {
		host.EnrolmentMachineID = &machineID
	}
	var groups []string
	var check store.PolicyWriteCheck
	if defaultGroupID != nil && *defaultGroupID != "" {
		if host.ID == "" {
			host.ID = uuid.New().String()
		}
		groups, check = []string{*defaultGroupID}, h.guard.ApprovalsOnly(ctx, hostsOf(host.ID))
	}
	if err := h.hosts.CreateWithGroups(ctx, host, groups, check); err != nil {
		if errors.Is(err, store.ErrEnrolmentTokenUnusable) {
			JSON(w, http.StatusUnauthorized, map[string]string{"error": "Invalid or inactive token"})
			return nil, "", false
		}
		if errors.Is(err, store.ErrEnrolmentDailyLimit) {
			writeEnrolmentDailyLimit(w)
			return nil, "", false
		}
		var pe *policyPermissionError
		if errors.As(err, &pe) {
			if pe.record != nil {
				pe.record()
			}
			JSON(w, http.StatusForbidden, map[string]any{"code": pe.code,
				"error": "This token's default group would remove the second approver requirement that applies to new hosts; someone with the can_manage_approval_rules permission must change the group's policy or the token"})
			return nil, "", false
		}
		if ref, ok := license.AsRefusal(err); ok {
			license.WriteRefusal(w, ref)
			return nil, "", false
		}
		if errors.Is(err, license.ErrUnavailable) {
			Error(w, http.StatusServiceUnavailable, "The licence check could not be completed. Try again shortly.")
			return nil, "", false
		}
		if h.log != nil {
			h.log.Error("auto-enrollment create host failed", "error", err)
		}
		Error(w, http.StatusInternalServerError, "Failed to enroll host")
		return nil, "", false
	}

	if len(groups) > 0 {
		h.loopNotes.Note(ctx, "", groups)
	}
	if _, err := policy.SyncHosts(ctx, hostctx.DBFromContext(ctx), []string{host.ID}); err != nil && h.log != nil {
		h.log.Warn("auto-enrollment: could not write the policy's integrations as pending config", "host_id", host.ID, "error", err)
	}
	return host, apiKey, true
}

func enrolPlatform(metadata json.RawMessage) *string {
	var meta struct {
		OSInfo string `json:"os_info"`
	}
	if len(metadata) == 0 || json.Unmarshal(metadata, &meta) != nil {
		return nil
	}
	if store.IsMacOSHost(nil, meta.OSInfo) {
		p := "darwin"
		return &p
	}
	return nil
}

func mustRand(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

// clientIPFromRequest returns the client IP resolved by the RealIP middleware.
//
// It must not read X-Forwarded-For directly: enrolment IP allowlists built on
// the client-supplied leftmost entry could be bypassed by sending the header.
func clientIPFromRequest(r *http.Request) string {
	if ip := clientip.FromRequest(r); ip != "" {
		return ip
	}
	return r.RemoteAddr
}

func ipAllowed(clientIP string, allowedRanges []string) bool {
	if clientIP == "" {
		return false
	}
	client := net.ParseIP(clientIP)
	if client == nil {
		return false
	}
	clientV4 := client.To4()
	if clientV4 == nil {
		clientV4 = client
	}
	for _, rng := range allowedRanges {
		rng = strings.TrimSpace(rng)
		if rng == "" {
			continue
		}
		if _, network, err := net.ParseCIDR(rng); err == nil {
			if network.Contains(client) {
				return true
			}
			continue
		}
		if allowed := net.ParseIP(rng); allowed != nil {
			allowedV4 := allowed.To4()
			if allowedV4 == nil {
				allowedV4 = allowed
			}
			if clientV4 != nil && allowedV4 != nil && clientV4.Equal(allowedV4) {
				return true
			}
			if client.Equal(allowed) {
				return true
			}
		}
	}
	return false
}

// ServeScript handles GET /auto-enrollment/script?type=direct-host|proxmox-lxc&token_key=...&token_secret=...
// Public endpoint (no JWT). Validates token and serves the enrollment script with credentials injected.
func (h *AutoEnrollmentHandler) ServeScript(w http.ResponseWriter, r *http.Request) {
	tokenKey := r.URL.Query().Get("token_key")
	tokenSecret := r.URL.Query().Get("token_secret")
	scriptType := r.URL.Query().Get("type")

	if tokenKey == "" || tokenSecret == "" {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "Token key and secret required as query parameters"})
		return
	}
	if scriptType == "" {
		JSON(w, http.StatusBadRequest, map[string]string{
			"error": "Script type required as query parameter (e.g., ?type=proxmox-lxc or ?type=direct-host)",
		})
		return
	}

	var script []byte
	switch scriptType {
	case "proxmox-lxc":
		script = agents.ProxmoxAutoEnrollScript
	case "direct-host":
		script = agents.DirectHostAutoEnrollScript
	default:
		JSON(w, http.StatusBadRequest, map[string]string{
			"error": "Invalid script type: " + scriptType + ". Supported types: proxmox-lxc, direct-host",
		})
		return
	}

	if len(script) == 0 {
		JSON(w, http.StatusNotFound, map[string]string{"error": "Enrollment script not found: " + scriptType})
		return
	}

	ctx := r.Context()
	token, err := h.tokens.GetByKey(ctx, tokenKey)
	if authfail.Outage(err) {
		authfail.WriteUnavailable(w, "auto-enrollment token", err)
		return
	}
	if err != nil {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "Invalid or inactive token"})
		return
	}
	if !token.IsActive {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "Invalid or inactive token"})
		return
	}
	if err := bcrypt.CompareHashAndPassword([]byte(token.TokenSecret), []byte(tokenSecret)); err != nil {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "Invalid token secret"})
		return
	}
	if h.refuseIntegrationToken(ctx, w, token) {
		return
	}
	if token.ExpiresAt.Valid && token.ExpiresAt.Time.Before(time.Now()) {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "Token expired"})
		return
	}

	storedURL := ""
	curlFlags := "-s"
	forceInstall := r.URL.Query().Get("force") == "true" || r.URL.Query().Get("force") == "1"
	if h.settings != nil {
		if s, _ := h.settings.GetFirst(ctx); s != nil {
			storedURL = s.ServerURL
			if s.IgnoreSSLSelfSigned {
				curlFlags = "-sk"
			}
		}
	}
	serverURL := EffectiveServerURL(r, storedURL)

	out := bytes.Buffer{}
	out.WriteString(buildEnrollmentScript(script, scriptType, enrollmentScriptEnv{
		ServerURL:    serverURL,
		TokenKey:     token.TokenKey,
		TokenSecret:  tokenSecret,
		CurlFlags:    curlFlags,
		ForceInstall: forceInstall,
	}))

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", "inline; filename=\""+scriptType+"_auto_enroll.sh\"")
	// Prevent caching of URLs containing token credentials in query parameters.
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out.Bytes())
}

// enrollmentScriptEnv is the set of values the server injects into a served
// enrolment script.
type enrollmentScriptEnv struct {
	ServerURL    string
	TokenKey     string
	TokenSecret  string
	CurlFlags    string
	ForceInstall bool
}

// buildEnrollmentScript prepends an exported configuration header to the
// embedded script.
//
// The script's own configuration block is left intact: every variable there is
// VAR="${VAR:-default}" and this header runs first, so an injected value wins
// and an uninjected one keeps its default.
func buildEnrollmentScript(script []byte, scriptType string, env enrollmentScriptEnv) string {
	shebang := "#!/bin/sh"
	if scriptType == "proxmox-lxc" {
		shebang = "#!/bin/bash"
	}

	forceInstall := "false"
	if env.ForceInstall {
		forceInstall = "true"
	}

	envBlock := shebang + "\n# PatchMon Auto-Enrollment Configuration (Auto-generated)\n" +
		"export PATCHMON_URL=\"" + env.ServerURL + "\"\n" +
		"AUTO_ENROLLMENT_KEY=\"" + env.TokenKey + "\"\n" +
		"AUTO_ENROLLMENT_SECRET=\"" + env.TokenSecret + "\"\n" +
		"export CURL_FLAGS=\"" + env.CurlFlags + "\"\n" +
		"export FORCE_INSTALL=\"" + forceInstall + "\"\n\n"

	body := string(script)
	body = strings.ReplaceAll(body, "\r\n", "\n")
	body = strings.ReplaceAll(body, "\r", "\n")
	// The embedded script carries its own shebang; comment it out so the one
	// above is the only interpreter line. Prepend rather than replace: the old
	// form was "#" + body[1:], which overwrote the leading "#" with a "#" and
	// so left the shebang exactly as it was.
	if strings.HasPrefix(body, "#!") {
		body = "#" + body
	}

	return envBlock + body
}

func generateEnrollmentCredentials() (tokenKey, tokenSecret, hashedSecret string, err error) {
	b := make([]byte, 16)
	if _, err = rand.Read(b); err != nil {
		return "", "", "", err
	}
	tokenKey = "patchmon_ae_" + hex.EncodeToString(b)

	// Use 32 bytes (64 hex chars) so the secret is under bcrypt's 72-byte limit
	b = make([]byte, 32)
	if _, err = rand.Read(b); err != nil {
		return "", "", "", err
	}
	tokenSecret = hex.EncodeToString(b)

	hash, err := bcrypt.GenerateFromPassword([]byte(tokenSecret), 10)
	if err != nil {
		return "", "", "", err
	}
	return tokenKey, tokenSecret, string(hash), nil
}

var hostActions = []string{"get", "put", "patch", "update", "delete"}

func hasAction(scopes map[string][]string, resource, action string) bool {
	return slices.ContainsFunc(scopes[resource], func(a string) bool { return strings.TrimSpace(a) == action })
}

// readScopes trims the actions, and refuses a name that is not known and that the token does not have yet.
func readScopes(stored map[string][]string, raw json.RawMessage) (map[string][]string, error) {
	var sent map[string]interface{}
	if err := json.Unmarshal(raw, &sent); err != nil {
		return nil, &scopeError{"Scopes must be an object"}
	}
	scopes := make(map[string][]string, len(sent))
	for resource, actions := range sent {
		arr, ok := actions.([]interface{})
		if !ok {
			return nil, &scopeError{"Scopes for resource \"" + resource + "\" must be an array of actions"}
		}
		if _, had := stored[resource]; resource != "host" && !had {
			return nil, &scopeError{"Unknown scope \"" + resource + "\". The only scope is host"}
		}
		scopes[resource] = []string{}
		for _, a := range arr {
			action, ok := a.(string)
			if !ok {
				return nil, &scopeError{"All actions in scopes must be strings"}
			}
			action = strings.TrimSpace(action)
			if (resource != "host" || !slices.Contains(hostActions, action)) && !hasAction(stored, resource, action) {
				return nil, &scopeError{"Unknown action \"" + action + "\" for " + resource + ". Use " + strings.Join(hostActions, ", ")}
			}
			scopes[resource] = append(scopes[resource], action)
		}
	}
	return scopes, nil
}

// mayGiveHostAction reads the caller's permissions now, so that nothing else is read while a token is locked.
func (h *AutoEnrollmentHandler) mayGiveHostAction(r *http.Request) func(action string) bool {
	reads := roleHasPermission(r, h.perms, "can_view_hosts") && roleHasPermission(r, h.perms, "can_view_packages")
	manages := roleHasPermission(r, h.perms, "can_manage_hosts")
	return func(action string) bool {
		if action == "get" {
			return reads
		}
		return manages
	}
}

// scopeRefusal says why the caller may not give a token a host action that before does not have, or "".
func scopeRefusal(may func(action string) bool, before, after map[string][]string) string {
	for _, action := range after["host"] {
		if hasAction(before, "host", action) || may(action) {
			continue
		}
		if action == "get" {
			return "To give a token host:get, your role needs can_view_hosts and can_view_packages"
		}
		return "To give a token host:" + action + ", your role needs can_manage_hosts"
	}
	return ""
}

type scopeError struct{ msg string }

func (e *scopeError) Error() string { return e.msg }
