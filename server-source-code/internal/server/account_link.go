package server

import (
	"time"

	"github.com/go-chi/chi/v5"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func mountAccountLink(r chi.Router, h *handler.AccountLinkHandler, rdb *hostctx.RedisResolver, permissions *store.PermissionsStore) {
	r.Get("/account-link/status", h.Status)
	r.Group(func(r chi.Router) {
		r.Use(h.RequireServed)
		r.Use(middleware.RequireAnyPermission(permissions, "can_manage_billing", "can_use_support"))
		r.With(middleware.RequireSameOrigin, middleware.RateLimitPerUser(rdb, "account-link-start", 10, 15*time.Minute)).Post("/account-link/cloud/start", h.CloudStart)
		r.With(middleware.RequireSameOrigin, middleware.RateLimitPerUser(rdb, "account-link-complete", 20, 15*time.Minute)).Post("/account-link/cloud/complete", h.CloudComplete)
	})
	r.With(h.RequireServed, middleware.RequirePermission("can_manage_billing", permissions), middleware.RateLimitPerUser(rdb, "account-link-billing", 60, time.Minute)).
		Get("/account-link/billing", h.Billing)
	r.Group(func(r chi.Router) {
		r.Use(h.RequireServed)
		r.Use(middleware.RequirePermission("can_use_support", permissions))
		r.Use(middleware.RateLimitPerUser(rdb, "support-read", 60, time.Minute))
		r.Get("/support/cover", h.SupportCover)
		r.Get("/support/tickets", h.Tickets)
		r.Get("/support/tickets/{reference}", h.Ticket)
	})
}
