package msp

import (
	"net/http"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
)

type route struct{ method, pattern string }

// clientRoutes is every route a client user may call. Before adding one, read its handler down to the queries: it must not
// answer from process memory, Redis or the queue for other hosts, and every table it reads needs a view in views.go.
var clientRoutes = map[route]clientscope.Access{
	{http.MethodGet, "/api/v1/auth/profile"}:                      clientscope.OwnAccount,
	{http.MethodPut, "/api/v1/auth/profile"}:                      clientscope.OwnAccount,
	{http.MethodGet, "/api/v1/me/context"}:                        clientscope.OwnAccount,
	{http.MethodPut, "/api/v1/auth/change-password"}:              clientscope.OwnAccount,
	{http.MethodPost, "/api/v1/auth/heartbeat"}:                   clientscope.OwnAccount,
	{http.MethodGet, "/api/v1/auth/sessions"}:                     clientscope.OwnAccount,
	{http.MethodDelete, "/api/v1/auth/sessions"}:                  clientscope.OwnAccount,
	{http.MethodDelete, "/api/v1/auth/sessions/{sessionId}"}:      clientscope.OwnAccount,
	{http.MethodGet, "/api/v1/auth/trusted-devices"}:              clientscope.OwnAccount,
	{http.MethodDelete, "/api/v1/auth/trusted-devices"}:           clientscope.OwnAccount,
	{http.MethodDelete, "/api/v1/auth/trusted-devices/{id}"}:      clientscope.OwnAccount,
	{http.MethodGet, "/api/v1/tfa/setup"}:                         clientscope.OwnAccount,
	{http.MethodPost, "/api/v1/tfa/verify-setup"}:                 clientscope.OwnAccount,
	{http.MethodPost, "/api/v1/tfa/disable"}:                      clientscope.OwnAccount,
	{http.MethodGet, "/api/v1/tfa/status"}:                        clientscope.OwnAccount,
	{http.MethodPost, "/api/v1/tfa/regenerate-backup-codes"}:      clientscope.OwnAccount,
	{http.MethodGet, "/api/v1/user/preferences"}:                  clientscope.OwnAccount,
	{http.MethodPatch, "/api/v1/user/preferences"}:                clientscope.OwnAccount,
	{http.MethodGet, "/api/v1/dashboard-preferences"}:             clientscope.OwnAccount,
	{http.MethodPut, "/api/v1/dashboard-preferences"}:             clientscope.OwnAccount,
	{http.MethodGet, "/api/v1/dashboard-preferences/defaults"}:    clientscope.OwnAccount,
	{http.MethodGet, "/api/v1/dashboard-preferences/layout"}:      clientscope.OwnAccount,
	{http.MethodPut, "/api/v1/dashboard-preferences/layout"}:      clientscope.OwnAccount,
	{http.MethodGet, "/api/v1/settings/public"}:                   clientscope.OwnAccount,
	{http.MethodGet, "/api/v1/permissions/user-permissions"}:      clientscope.ClientPool,
	{http.MethodGet, "/api/v1/msp/me"}:                            clientscope.ClientPool,
	{http.MethodGet, "/api/v1/dashboard/stats"}:                   clientscope.ClientPool,
	{http.MethodGet, "/api/v1/dashboard/navigation-stats"}:        clientscope.ClientPool,
	{http.MethodGet, "/api/v1/dashboard/host-filter-options"}:     clientscope.ClientPool,
	{http.MethodGet, "/api/v1/dashboard/hosts"}:                   clientscope.ClientPool,
	{http.MethodGet, "/api/v1/dashboard/hosts/facets"}:            clientscope.ClientPool,
	{http.MethodGet, "/api/v1/dashboard/host-counts"}:             clientscope.ClientPool,
	{http.MethodGet, "/api/v1/dashboard/hosts/{hostId}"}:          clientscope.ClientPool,
	{http.MethodGet, "/api/v1/dashboard/packages"}:                clientscope.ClientPool,
	{http.MethodGet, "/api/v1/dashboard/package-trends"}:          clientscope.ClientPool,
	{http.MethodGet, "/api/v1/dashboard/recent-collection"}:       clientscope.ClientPool,
	{http.MethodGet, "/api/v1/hosts"}:                             clientscope.ClientPool,
	{http.MethodGet, "/api/v1/hosts/options"}:                     clientscope.ClientPool,
	{http.MethodGet, "/api/v1/hosts/{hostId}"}:                    clientscope.ClientPool,
	{http.MethodGet, "/api/v1/ws/status"}:                         clientscope.ClientPool,
	{http.MethodGet, "/api/v1/ws/status/{apiId}"}:                 clientscope.ClientPool,
	{http.MethodGet, "/api/v1/host-groups"}:                       clientscope.ClientPool,
	{http.MethodGet, "/api/v1/packages"}:                          clientscope.ClientPool,
	{http.MethodGet, "/api/v1/packages/categories/list"}:          clientscope.ClientPool,
	{http.MethodGet, "/api/v1/packages/{packageId}"}:              clientscope.ClientPool,
	{http.MethodGet, "/api/v1/packages/{packageId}/activity"}:     clientscope.ClientPool,
	{http.MethodGet, "/api/v1/packages/{packageId}/hosts"}:        clientscope.ClientPool,
	{http.MethodGet, "/api/v1/patching/dashboard"}:                clientscope.ClientPool,
	{http.MethodGet, "/api/v1/patching/runs"}:                     clientscope.ClientPool,
	{http.MethodGet, "/api/v1/patching/runs/active"}:              clientscope.ClientPool,
	{http.MethodGet, "/api/v1/patching/runs/{id}"}:                clientscope.ClientPool,
	{http.MethodGet, "/api/v1/patching/windows-updates/{hostId}"}: clientscope.ClientPool,
	{http.MethodGet, "/api/v1/vulnerabilities/summary"}:           clientscope.ClientPool,
	{http.MethodGet, "/api/v1/vulnerabilities/cves"}:              clientscope.ClientPool,
	{http.MethodGet, "/api/v1/vulnerabilities/cves/{id}"}:         clientscope.ClientPool,
	{http.MethodGet, "/api/v1/vulnerabilities/packages"}:          clientscope.ClientPool,
	{http.MethodGet, "/api/v1/vulnerabilities/hosts"}:             clientscope.ClientPool,
	{http.MethodGet, "/api/v1/vulnerabilities/hosts/{hostId}"}:    clientscope.ClientPool,
	{http.MethodGet, "/api/v1/vulnerabilities/findings"}:          clientscope.ClientPool,
}
