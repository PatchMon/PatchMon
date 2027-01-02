package handler

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/ai"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

const (
	rateLimitWindow = 60 * time.Second
	rateLimitMax    = 30
)

// AIHandler handles AI-related routes.
type AIHandler struct {
	settings *store.SettingsStore
	aiSvc    *ai.Service
	enc      *util.Encryption
	rdb      *hostctx.RedisResolver
}

// NewAIHandler creates a new AI handler.
func NewAIHandler(settings *store.SettingsStore, aiSvc *ai.Service, enc *util.Encryption, rdb *hostctx.RedisResolver) *AIHandler {
	return &AIHandler{
		settings: settings,
		aiSvc:    aiSvc,
		enc:      enc,
		rdb:      rdb,
	}
}

// checkRateLimit returns true if the request is allowed (under limit).
func (h *AIHandler) checkRateLimit(ctx context.Context, userID string) bool {
	rdb := h.rdb.RDB(ctx)
	if rdb == nil || userID == "" {
		return true
	}
	key := hostctx.TenantKey(ctx, "ratelimit:ai:"+userID)
	count, err := rdb.Incr(ctx, key).Result()
	if err != nil {
		return true // fail open
	}
	if count == 1 {
		_ = rdb.Expire(ctx, key, rateLimitWindow).Err()
	}
	return count <= rateLimitMax
}

// GetProviders returns available AI providers and models.
func (h *AIHandler) GetProviders(w http.ResponseWriter, r *http.Request) {
	providers := h.aiSvc.GetProviders()
	JSON(w, http.StatusOK, map[string]interface{}{"providers": providers})
}

// GetSettings returns AI settings (admin only).
func (h *AIHandler) GetSettings(w http.ResponseWriter, r *http.Request) {
	s, err := h.settings.GetFirst(r.Context())
	if err != nil {
		JSON(w, http.StatusOK, map[string]interface{}{
			"ai_enabled":         false,
			"ai_provider":        "openrouter",
			"ai_model":           nil,
			"ai_api_key_set":     false,
			"ai_api_key_invalid": false,
		})
		return
	}

	apiKeyValid := false
	apiKeyInvalid := false
	if s.AiAPIKey != nil && *s.AiAPIKey != "" {
		_, err := h.enc.Decrypt(*s.AiAPIKey)
		apiKeyValid = err == nil
		apiKeyInvalid = !apiKeyValid
	}

	if s.AiProvider == "" {
		s.AiProvider = "openrouter"
	}
	aiModel := s.AiModel
	if aiModel != nil {
		resolved := ai.ResolveModel(s.AiProvider, *aiModel)
		aiModel = &resolved
	}

	JSON(w, http.StatusOK, map[string]interface{}{
		"ai_enabled":         s.AiEnabled,
		"ai_provider":        s.AiProvider,
		"ai_model":           aiModel,
		"ai_api_key_set":     apiKeyValid,
		"ai_api_key_invalid": apiKeyInvalid,
	})
}

// UpdateSettingsRequest is the body for PUT /ai/settings.
type UpdateSettingsRequest struct {
	AiEnabled  *bool   `json:"ai_enabled"`
	AiProvider *string `json:"ai_provider"`
	AiModel    *string `json:"ai_model"`
	AiAPIKey   *string `json:"ai_api_key"`
}

var allowedProviders = map[string]bool{
	"openrouter": true, "anthropic": true, "openai": true, "gemini": true,
}

// aiProviderRefusal is why a provider and key cannot be saved together, or empty.
func aiProviderRefusal(provider, key string) string {
	switch {
	case provider != "" && !allowedProviders[provider]:
		return "Unknown AI provider. Use openrouter, anthropic, openai or gemini"
	case provider == "" && strings.TrimSpace(key) != "":
		return "Send ai_provider with ai_api_key, so that the key is saved for the right provider"
	}
	return ""
}

func strOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// setAIProvider changes the provider. A stored key belongs to the old one, so without a new key it goes.
func setAIProvider(s *models.Settings, provider string, newKey bool) {
	current := s.AiProvider
	if current == "" {
		current = "openrouter"
	}
	if provider != current && !newKey {
		removeAIKey(s)
	}
	s.AiProvider = provider
}

func removeAIKey(s *models.Settings) {
	s.AiAPIKey, s.AiEnabled = nil, false
}

// UpdateSettings updates AI settings (admin only). An empty ai_api_key removes the stored key.
func (h *AIHandler) UpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req UpdateSettingsRequest
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if msg := aiProviderRefusal(strOrEmpty(req.AiProvider), strOrEmpty(req.AiAPIKey)); msg != "" {
		Error(w, http.StatusBadRequest, msg)
		return
	}
	s, err := h.settings.Edit(r.Context(), func(_ *store.PermissionsStore, s *models.Settings) error {
		if req.AiEnabled != nil {
			s.AiEnabled = *req.AiEnabled
		}
		if req.AiProvider != nil && allowedProviders[*req.AiProvider] {
			setAIProvider(s, *req.AiProvider, req.AiAPIKey != nil && strings.TrimSpace(*req.AiAPIKey) != "")
		}
		if req.AiAPIKey != nil && *req.AiAPIKey == "" {
			removeAIKey(s)
		}
		if req.AiModel != nil {
			s.AiModel = strOrNil(*req.AiModel)
		}
		if req.AiAPIKey != nil && strings.TrimSpace(*req.AiAPIKey) != "" {
			encrypted, err := encryptSecret(h.enc, "ai_api_key", strings.TrimSpace(*req.AiAPIKey))
			if err != nil {
				return err
			}
			s.AiAPIKey = &encrypted
		}
		return nil
	})
	if err != nil {
		writeSettingsEditError(w, err, "Failed to update settings")
		return
	}

	apiKeySet := s.AiAPIKey != nil && *s.AiAPIKey != ""
	JSON(w, http.StatusOK, map[string]interface{}{
		"message":        "AI settings updated successfully",
		"ai_enabled":     s.AiEnabled,
		"ai_provider":    s.AiProvider,
		"ai_model":       s.AiModel,
		"ai_api_key_set": apiKeySet,
	})
}

// GetDebug returns encryption debug info (admin only).
func (h *AIHandler) GetDebug(w http.ResponseWriter, r *http.Request) {
	s, err := h.settings.GetFirst(r.Context())
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load settings")
		return
	}

	// Round-trip test
	testVal := "test-" + time.Now().Format("20060102150405")
	encrypted, encErr := h.enc.Encrypt(testVal)
	roundTripOk := false
	if encErr == nil {
		decrypted, decErr := h.enc.Decrypt(encrypted)
		roundTripOk = decErr == nil && decrypted == testVal
	}

	existingKeyStatus := "not_set"
	if s.AiAPIKey != nil && *s.AiAPIKey != "" {
		_, err := h.enc.Decrypt(*s.AiAPIKey)
		if err == nil {
			existingKeyStatus = "valid"
		} else {
			existingKeyStatus = "invalid_cannot_decrypt"
		}
	}

	roundTripResult := "failed"
	if roundTripOk {
		roundTripResult = "passed"
	}

	recommendation := "Configuration looks good"
	// We don't have getEncryptionStatus in Go - use a simple message
	JSON(w, http.StatusOK, map[string]interface{}{
		"encryption":     "configured",
		"roundTripTest":  roundTripResult,
		"existingApiKey": existingKeyStatus,
		"recommendation": recommendation,
	})
}

// TestConnection tests the AI connection (admin only).
func (h *AIHandler) TestConnection(w http.ResponseWriter, r *http.Request) {
	s, err := h.settings.GetFirst(r.Context())
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load settings")
		return
	}
	if s.AiAPIKey == nil || *s.AiAPIKey == "" {
		Error(w, http.StatusBadRequest, "AI API key not configured")
		return
	}

	response, err := h.aiSvc.GetAssistance(r.Context(), s, "Respond with exactly: 'Connection successful!' - nothing else.", "", nil)
	if err != nil {
		Error(w, http.StatusBadRequest, "Connection test failed: "+err.Error())
		return
	}

	if strings.Contains(strings.ToLower(response), "connection successful") {
		JSON(w, http.StatusOK, map[string]interface{}{"success": true, "message": "AI connection test successful"})
		return
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"success":  true,
		"message":  "AI responded",
		"response": response,
	})
}

// AssistRequest is the body for POST /ai/assist.
type AssistRequest struct {
	Question string       `json:"question"`
	Context  string       `json:"context"`
	History  []ai.Message `json:"history"`
}

// Assist handles terminal assistance requests.
func (h *AIHandler) Assist(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	if !h.checkRateLimit(r.Context(), userID) {
		Error(w, http.StatusTooManyRequests, "Rate limit exceeded. Please wait a moment.")
		return
	}

	s, err := h.settings.GetFirst(r.Context())
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load settings")
		return
	}
	if !s.AiEnabled {
		Error(w, http.StatusBadRequest, "AI assistant is not enabled")
		return
	}
	if s.AiAPIKey == nil || *s.AiAPIKey == "" {
		Error(w, http.StatusBadRequest, "AI API key not configured")
		return
	}

	var req AssistRequest
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	req.Question = strings.TrimSpace(req.Question)
	if len(req.Question) < 1 || len(req.Question) > 2000 {
		Error(w, http.StatusBadRequest, "question must be 1-2000 characters")
		return
	}
	if len(req.Context) > 10000 {
		req.Context = req.Context[:10000]
	}

	// Sanitize history: last 10 messages, role+content required, max 2000 chars each
	sanitized := make([]ai.Message, 0, 10)
	start := len(req.History) - 10
	if start < 0 {
		start = 0
	}
	for i := start; i < len(req.History) && len(sanitized) < 10; i++ {
		m := req.History[i]
		if m.Role == "" || m.Content == "" {
			continue
		}
		role := "user"
		if m.Role == "assistant" {
			role = "assistant"
		}
		content := m.Content
		if len(content) > 2000 {
			content = content[:2000]
		}
		sanitized = append(sanitized, ai.Message{Role: role, Content: content})
	}

	response, err := h.aiSvc.GetAssistance(r.Context(), s, req.Question, req.Context, sanitized)
	if err != nil {
		Error(w, http.StatusInternalServerError, "AI request failed: "+err.Error())
		return
	}
	JSON(w, http.StatusOK, map[string]interface{}{"response": response})
}

// CompleteRequest is the body for POST /ai/complete.
type CompleteRequest struct {
	Input   string `json:"input"`
	Context string `json:"context"`
}

// Complete handles command completion requests.
func (h *AIHandler) Complete(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	if !h.checkRateLimit(r.Context(), userID) {
		Error(w, http.StatusTooManyRequests, "Rate limit exceeded")
		return
	}

	s, err := h.settings.GetFirst(r.Context())
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load settings")
		return
	}
	if !s.AiEnabled {
		Error(w, http.StatusBadRequest, "AI assistant is not enabled")
		return
	}
	if s.AiAPIKey == nil || *s.AiAPIKey == "" {
		Error(w, http.StatusBadRequest, "AI API key not configured")
		return
	}

	var req CompleteRequest
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	req.Input = strings.TrimLeft(req.Input, " \t")
	if len(strings.TrimSpace(req.Input)) < 2 || len(req.Input) > 500 {
		Error(w, http.StatusBadRequest, "input must be 2-500 characters")
		return
	}
	if len(req.Context) > 5000 {
		req.Context = req.Context[:5000]
	}

	completion, err := h.aiSvc.GetCompletion(r.Context(), s, req.Input, req.Context)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Completion request failed: "+err.Error())
		return
	}
	JSON(w, http.StatusOK, map[string]interface{}{"completion": completion})
}
