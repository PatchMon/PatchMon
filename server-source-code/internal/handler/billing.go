// Package handler - billing.go implements the two thin proxy endpoints that back
// the PatchMon-native Billing page (/api/v1/me/billing and /api/v1/me/billing/portal).
//
// Both endpoints are double-gated:
//  1. config.AdminMode must be true (ADMIN_MODE=on). Self-hosted installs always
//     get a 404 so the Billing surface area is effectively invisible.
//  2. The caller's role must have can_manage_billing = true.
//
// If either gate fails we return 404 (not 403) so the endpoint is indistinguishable
// from "does not exist". Gating is done inside the handler rather than as middleware
// so both failure modes collapse to the same status code.
//
// Task 12 landed the tier-change flow: /me/billing/tier-change (mutating) and
// /me/billing/tier-change/preview (read-only upcoming-invoice preview). Both
// inject the caller's context id server-side so a user cannot target another
// workspace's subscription by passing a different tenant_id.
package handler

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// BillingHandler proxies the PatchMon-native Billing page to the internal billing service.
type BillingHandler struct {
	cfg   *config.Config
	http  *http.Client
	log   *slog.Logger
	hosts *store.HostsStore // live active-host count for the Billing page
}

// NewBillingHandler creates a new BillingHandler.
func NewBillingHandler(cfg *config.Config, log *slog.Logger, hosts *store.HostsStore) *BillingHandler {
	return &BillingHandler{
		cfg:   cfg,
		http:  &http.Client{Timeout: 10 * time.Second},
		log:   log,
		hosts: hosts,
	}
}

// gateOrNotFound checks AdminMode + can_manage_billing permission. Returns true if both pass.
// On failure writes a 404 so the endpoint is indistinguishable from "not found".
// Also returns 503 if AdminMode is on but BILLING_SERVICE_URL is not configured,
// because that's an operator error worth surfacing rather than silently 404'ing.
func (h *BillingHandler) gateOrNotFound(w http.ResponseWriter, r *http.Request, permissions *store.PermissionsStore) bool {
	if h.cfg == nil || !h.cfg.AdminMode {
		Error(w, http.StatusNotFound, "Not found")
		return false
	}
	role, _ := r.Context().Value(middleware.UserRoleKey).(string)
	if role == "" {
		// No authenticated role - surface as 404 (not 401) to stay consistent.
		Error(w, http.StatusNotFound, "Not found")
		return false
	}
	p, err := permissions.GetByRole(r.Context(), role)
	if err != nil || p == nil || !p.CanManageBilling {
		Error(w, http.StatusNotFound, "Not found")
		return false
	}
	if strings.TrimSpace(h.cfg.BillingServiceURL) == "" {
		h.log.Warn("billing endpoint called but BILLING_SERVICE_URL is not configured")
		Error(w, http.StatusServiceUnavailable, "Billing service is not configured")
		return false
	}
	return true
}

// currentTenantID returns the context ("tenant") id from the multi-context registry.
// In managed/cloud mode (AdminMode=on) this should always be populated because the
// hostctx middleware resolves it from the request Host.
func currentTenantID(r *http.Request) string {
	entry := hostctx.EntryFromContext(r.Context())
	if entry == nil {
		return ""
	}
	return entry.ID
}

// GetMyBillingPortal returns an http.HandlerFunc for POST /me/billing/portal.
// Exchanges a {return_url} for a Stripe billing portal URL scoped to the current context.
func (h *BillingHandler) GetMyBillingPortal(permissions *store.PermissionsStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.gateOrNotFound(w, r, permissions) {
			return
		}
		tenantID := currentTenantID(r)
		if tenantID == "" {
			Error(w, http.StatusNotFound, "Billing not available for this context")
			return
		}

		var in struct {
			ReturnURL string `json:"return_url"`
		}
		// Missing/invalid body is acceptable; billing service fills in a default return URL.
		_ = decodeJSON(r, &in)

		payload, err := json.Marshal(map[string]string{
			"tenant_id":  tenantID,
			"return_url": strings.TrimSpace(in.ReturnURL),
		})
		if err != nil {
			Error(w, http.StatusInternalServerError, "Failed to encode billing request")
			return
		}

		base := strings.TrimSuffix(h.cfg.BillingServiceURL, "/")
		target := base + "/billing/portal-session"

		req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, target, bytes.NewReader(payload))
		if err != nil {
			h.log.Error("billing portal proxy build request", "err", err)
			Error(w, http.StatusInternalServerError, "Failed to build billing request")
			return
		}
		req.Header.Set("Content-Type", "application/json")
		if h.cfg.BillingInternalSecret != "" {
			req.Header.Set("X-Billing-Secret", h.cfg.BillingInternalSecret)
		}

		resp, err := h.http.Do(req)
		if err != nil {
			h.log.Error("billing portal proxy request", "err", err)
			Error(w, http.StatusBadGateway, "Billing service unreachable")
			return
		}
		defer func() { _ = resp.Body.Close() }()

		body, err := io.ReadAll(io.LimitReader(resp.Body, 32*1024))
		if err != nil {
			h.log.Error("billing portal proxy read body", "err", err)
			Error(w, http.StatusBadGateway, "Failed to read billing response")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(body)
	}
}
