// Package handler: billing.go serves POST /api/v1/me/billing/portal, the Stripe billing portal link on Cloud.
package handler

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// BillingHandler proxies billing portal requests to the internal billing service.
type BillingHandler struct {
	cfg  *config.Config
	http *http.Client
	log  *slog.Logger
}

// NewBillingHandler creates a new BillingHandler.
func NewBillingHandler(cfg *config.Config, log *slog.Logger) *BillingHandler {
	return &BillingHandler{
		cfg:  cfg,
		http: &http.Client{Timeout: 10 * time.Second},
		log:  log,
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

func stripeBilledEntry(r *http.Request) *hostctx.Entry {
	entry := hostctx.EntryFromContext(r.Context())
	if entry == nil || entry.ID == "" || entry.BillingSource == "sirius" {
		return nil
	}
	return entry
}

func portalReturnURL(r *http.Request, entry *hostctx.Entry) string {
	host := entry.Host
	if req := strings.ToLower(strings.TrimSpace(hostctx.ForwardedHost(r))); entry.HasHostname(req) {
		host = req
	}
	if host == "" {
		return ""
	}
	return (&url.URL{Scheme: "https", Host: host, Path: "/settings/billing"}).String()
}

// GetMyBillingPortal returns an http.HandlerFunc for POST /me/billing/portal.
// Returns a Stripe billing portal URL scoped to the current context.
func (h *BillingHandler) GetMyBillingPortal(permissions *store.PermissionsStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.gateOrNotFound(w, r, permissions) {
			return
		}
		entry := stripeBilledEntry(r)
		if entry == nil {
			Error(w, http.StatusNotFound, "Billing not available for this context")
			return
		}

		payload, err := json.Marshal(map[string]string{
			"tenant_id":  entry.ID,
			"return_url": portalReturnURL(r, entry),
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
