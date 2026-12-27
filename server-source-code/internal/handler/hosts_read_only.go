package handler

import (
	"context"
	"net/http"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/go-chi/chi/v5"
)

func ReadOnlyHostsSummary(lic *license.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sum, err := lic.ReadOnlySummary(r.Context())
		if err != nil {
			Error(w, http.StatusInternalServerError, "Failed to load read-only hosts")
			return
		}
		JSON(w, http.StatusOK, sum)
	}
}

type HostByID interface {
	GetByID(ctx context.Context, id string) (*models.Host, error)
}

// RefuseReadOnlyHost refuses a command for the host named by the hostId URL parameter while that host is read-only.
func RefuseReadOnlyHost(hosts HostByID) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if id := chi.URLParam(r, "hostId"); id != "" {
				if host, err := hosts.GetByID(r.Context(), id); err == nil && host != nil && host.ReadOnlyAt != nil {
					if clientscope.IsClient(r.Context()) {
						writeRunRequestError(w, hostNotAvailable())
						return
					}
					JSON(w, http.StatusPaymentRequired, readOnlyHostBody())
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
