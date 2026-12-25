package middleware

import (
	"context"
	"errors"
	"net/http"

	"github.com/PatchMon/PatchMon/server-source-code/internal/authfail"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/go-chi/chi/v5"
)

// ClientScopeCode marks a 403 for a route that client users may not call.
const ClientScopeCode = "client_scope"

// ClientUnlicensedCode marks a 403 for a client user while MSP mode is not licensed.
const ClientUnlicensedCode = "msp_not_licensed"

// ClientScope limits client users to the routes and hosts of their client. It must run directly after
// AuthWithSessionCheck, because everything later reads the role and database it sets.
func ClientScope(hook clientscope.Hook, normal database.DBProvider, licensed func(context.Context) bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()
			role, _ := ctx.Value(UserRoleKey).(string)
			userID, _ := ctx.Value(UserIDKey).(string)
			reserved := role == models.RoleMSPClient

			var scope *clientscope.Scope
			if hook != nil {
				var err error
				scope, err = hook.Lookup(ctx, normal.DB(ctx), userID)
				if err != nil && !errors.Is(err, clientscope.ErrNoClient) {
					authfail.WriteUnavailable(w, "auth: client scope", err, "user_id", userID)
					return
				}
				reserved = reserved || err != nil
			}
			if scope == nil {
				if reserved {
					refuseClient(w, ClientScopeCode)
					return
				}
				next.ServeHTTP(w, r)
				return
			}
			if licensed == nil || !licensed(ctx) {
				refuseClient(w, ClientUnlicensedCode)
				return
			}
			access := hook.Access(clientRoute(r))
			if access != clientscope.OwnAccount && access != clientscope.ClientPool {
				refuseClient(w, ClientScopeCode)
				return
			}
			ctx = clientscope.With(context.WithValue(ctx, UserRoleKey, scope.Role), *scope)
			if access == clientscope.ClientPool {
				d, err := hook.ClientDB(ctx, normal.DB(ctx))
				if err == nil && d == nil {
					err = errors.New("no client database")
				}
				if err != nil {
					authfail.WriteUnavailable(w, "auth: client database", err, "user_id", userID)
					return
				}
				ctx = hostctx.WithDB(ctx, d)
			}
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// clientRoute returns the method and full pattern chi serves the request with, or an empty pattern.
func clientRoute(r *http.Request) (method, pattern string) {
	rctx := chi.RouteContext(r.Context())
	if rctx == nil || rctx.Routes == nil {
		return r.Method, ""
	}
	path := r.URL.RawPath
	if path == "" {
		path = r.URL.Path
	}
	return rctx.RouteMethod, rctx.Routes.Find(chi.NewRouteContext(), rctx.RouteMethod, path)
}

func refuseClient(w http.ResponseWriter, code string) {
	msg := "This page is not available to your account"
	if code == ClientUnlicensedCode {
		msg = "Client sign-in is turned off on this server. Contact your provider."
	}
	writeAccountSetupRequired(w, code, msg)
}
