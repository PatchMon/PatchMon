// Package msp is the MSP module: clients, their host groups and the users who sign in for them.
package msp

import (
	"github.com/go-chi/chi/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
)

const Module = "msp"

func Register(_ *license.Service) {
	server.RegisterModuleRoutes(server.ModuleRoutes{User: mount})
}

func mount(r chi.Router, d server.ModuleDeps) {
	newAPI(d).routes(r)
}

func newAPI(d server.ModuleDeps) *api {
	return &api{d: d, clients: newClientStore(d.DB, d.Users.Store()), ensureRole: ensureRole, loginState: loginState, live: d.Users}
}

func (a *api) routes(r chi.Router) {
	viewUsers := middleware.RequirePermission("can_view_users", a.d.Permissions)
	viewHosts := middleware.RequirePermission("can_view_hosts", a.d.Permissions)
	r.Route("/msp", func(r chi.Router) {
		r.Get("/me", a.me)
		r.With(viewUsers, viewHosts).Get("/clients", a.listClients)
		r.With(viewUsers).Get("/client-users", a.listUsers)
		r.Group(func(r chi.Router) {
			r.Use(middleware.RequirePermission("can_manage_users", a.d.Permissions))
			r.Use(middleware.RequirePermission("can_manage_hosts", a.d.Permissions))
			// The way out works without a licence: self-made accounts wait for staff as long as the server runs.
			r.Delete("/clients/{id}", a.deleteClient)
			r.Delete("/client-users/{userId}", a.releaseUser)
			r.Group(func(r chi.Router) {
				r.Use(a.requireLicence)
				r.With(viewUsers, viewHosts).Post("/clients", a.createClient)
				r.With(viewUsers, viewHosts).Put("/clients/{id}", a.updateClient)
				r.Post("/clients/{id}/users", a.createUser)
				r.Put("/client-users/{userId}", a.setUser)
			})
		})
	})
}
