package server

import (
	"net/http"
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
		r.Use(h.RequireServed, h.RequireSession)
		r.Use(middleware.RequireAnyPermission(permissions, "can_manage_billing", "can_use_support"))
		r.With(middleware.RequireSameOrigin, middleware.RateLimitPerUser(rdb, "account-link-start", 10, 15*time.Minute)).Post("/account-link/cloud/start", h.CloudStart)
		r.With(middleware.RequireSameOrigin, middleware.RateLimitPerUser(rdb, "account-link-complete", 20, 15*time.Minute)).Post("/account-link/cloud/complete", h.CloudComplete)
	})
	r.With(h.RequireServed, h.RequireSession, middleware.RequirePermission("can_manage_billing", permissions), middleware.RateLimitPerUser(rdb, "account-link-billing", 60, time.Minute)).
		Get("/account-link/billing", h.Billing)
	r.With(h.RequirePortalLinks, h.RequireSession, middleware.RequireAnyPermission(permissions, "can_manage_billing", "can_use_support"), middleware.RequireSameOrigin,
		middleware.RateLimitPerUser(rdb, "account-link-portal", 10, 15*time.Minute)).Post("/account-link/portal-link", h.PortalLink)
	support := middleware.RequirePermission("can_use_support", permissions)
	reads := middleware.RateLimitPerUser(rdb, "support-read", 60, time.Minute)
	r.With(h.RequireServed, support, reads).Get("/support/cover", h.SupportCover)
	r.With(h.RequireServed, h.RequireSession, support, reads).Get("/support/tickets", h.Tickets)
	r.With(h.RequireServed, h.RequireSession, support, reads).Get("/support/tickets/{reference}", h.Ticket)
	mountEnrolment(r, h, rdb, support)
}

func mountEnrolment(r chi.Router, h *handler.AccountLinkHandler, rdb *hostctx.RedisResolver, support func(http.Handler) http.Handler) {
	r.Group(func(r chi.Router) {
		r.Use(h.RequireJoining, h.RequireSession, support, middleware.RequireSameOrigin, h.RequireExpectedUser)
		// Start and resend share one count: each sends an email.
		emails := chi.Middlewares{middleware.RateLimitPerUser(rdb, "support-enrolment", 5, time.Hour), middleware.RateLimitPerContext(rdb, "support-enrolment", 20, time.Hour)}
		r.With(emails...).Post("/support/enrolment", h.StartEnrolment)
		r.With(emails...).Post("/support/enrolment/resend", h.ResendCode)
		// Five codes an hour with five tries each.
		r.With(middleware.RateLimitPerUser(rdb, "support-enrolment-confirm", 25, time.Hour)).Post("/support/enrolment/confirm", h.ConfirmEnrolment)
	})
}

func mountEmailConfirmation(r chi.Router, h *handler.AccountLinkHandler, users *handler.UsersHandler, permissions *store.PermissionsStore) {
	users.WithJoining(h.JoiningServed)
	r.With(h.RequireJoining, h.RequireSession, middleware.RequirePermission("can_manage_users", permissions), middleware.RequireSameOrigin).
		Post("/auth/admin/users/{userId}/confirm-email", users.ConfirmEmail)
}

// mountSupportTransfers mounts the streaming routes at the router root, outside the 30-second timeout and the JSON body limit of
// /api/v1. Nothing is inherited there: signedIn must authenticate.
func mountSupportTransfers(r chi.Router, h *handler.AccountLinkHandler, rdb *hostctx.RedisResolver, permissions *store.PermissionsStore, signedIn ...func(http.Handler) http.Handler) {
	r.Group(func(r chi.Router) {
		r.Use(signedIn...)
		r.Use(h.RequireServed, h.RequireSession)
		r.Use(middleware.RequirePermission("can_use_support", permissions))
		r.Use(middleware.RequireSameOrigin)
		sends := middleware.RateLimitPerUser(rdb, "support-send", 60, 10*time.Minute)
		r.With(sends).Post("/api/v1/support/tickets", h.CreateTicket)
		r.With(sends).Post("/api/v1/support/tickets/{reference}/replies", h.ReplyToTicket)
		r.With(middleware.RateLimitPerUser(rdb, "support-attachment", 60, time.Minute)).Get("/api/v1/support/tickets/{reference}/attachments/{id}", h.TicketAttachment)
	})
}
