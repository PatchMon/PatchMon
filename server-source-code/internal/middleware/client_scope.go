package middleware

import (
	"context"
	"errors"
	"net/http"

	"github.com/PatchMon/PatchMon/server-source-code/internal/authfail"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientip"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/go-chi/chi/v5"
)

// ClientScopeCode marks a 403 for a route that client users may not call.
const ClientScopeCode = "client_scope"

// ClientUnlicensedCode marks a 403 for a client user while client logins are not licensed.
const ClientUnlicensedCode = "msp_not_licensed"

// ClientUnassignedCode marks a 403 for an account that holds the client role and belongs to no client.
const ClientUnassignedCode = "msp_not_assigned"

// ClientBusyCode marks a 429 for a client with too many requests at once.
const ClientBusyCode = "client_busy"

// ClientScope limits client users to the routes and hosts of their client. It must run directly after
// AuthWithSessionCheck, because everything later reads the role and database it sets.
func ClientScope(hook clientscope.Hook, normal database.DBProvider) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()
			role, _ := ctx.Value(UserRoleKey).(string)
			userID, _ := ctx.Value(UserIDKey).(string)
			reserved := role == models.RoleMSPClient

			var scope *clientscope.Scope
			unassigned := false
			if hook != nil {
				var err error
				scope, err = hook.Lookup(ctx, normal.DB(ctx), userID)
				unassigned = errors.Is(err, clientscope.ErrNoClient)
				if err != nil && !unassigned {
					authfail.WriteUnavailable(w, "auth: client scope", err, "user_id", userID)
					return
				}
			}
			if scope == nil && !unassigned {
				if reserved {
					refuseClient(w, ClientScopeCode)
					return
				}
				next.ServeHTTP(w, r)
				return
			}
			if !hook.Licensed(ctx) {
				refuseClient(w, ClientUnlicensedCode)
				return
			}
			if unassigned {
				refuseClient(w, ClientUnassignedCode)
				return
			}
			method, pattern, param := clientRoute(r)
			access := hook.Access(method, pattern)
			if access != clientscope.OwnAccount && access != clientscope.ClientPool && access != clientscope.ClientAction {
				refuseClient(w, ClientScopeCode)
				return
			}
			ctx = clientscope.With(context.WithValue(ctx, UserRoleKey, scope.Role), *scope)
			if access != clientscope.OwnAccount {
				d, err := hook.ClientDB(ctx, normal.DB(ctx))
				if err == nil && d == nil {
					err = errors.New("no client database")
				}
				if err != nil {
					authfail.WriteUnavailable(w, "auth: client database", err, "user_id", userID)
					return
				}
				leave, err := hook.Enter(ctx, normal.DB(ctx))
				if errors.Is(err, clientscope.ErrBusy) {
					w.Header().Set("Retry-After", "1")
					writeCodedError(w, http.StatusTooManyRequests, ClientBusyCode, "Too many requests at once. Try again in a moment.")
					return
				}
				if err != nil {
					authfail.WriteUnavailable(w, "auth: client turn", err, "user_id", userID)
					return
				}
				defer leave()
				all := normal.DB(ctx)
				ctx = clientscope.WithNormal(hostctx.WithDB(ctx, d), all)
				if access == clientscope.ClientAction {
					v, err := hook.Act(ctx, d.RawQueryRow, all.RawQueryRow, clientscope.ActionRequest{Request: r, Pattern: pattern, Param: param, IP: clientip.FromRequest(r)})
					if err != nil {
						authfail.WriteUnavailable(w, "auth: client action", err, "user_id", userID)
						return
					}
					if v.Refusal != nil {
						writeCodedError(w, http.StatusForbidden, v.Refusal.Code, v.Refusal.Message)
						return
					}
					if v.Action != nil {
						ctx = clientscope.WithAction(hostctx.WithDB(ctx, all), *v.Action)
					}
				}
			}
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// clientRoute returns the method and full pattern chi serves the request with, or an empty pattern, and the pattern's parameters.
func clientRoute(r *http.Request) (method, pattern string, param func(string) string) {
	found := chi.NewRouteContext()
	rctx := chi.RouteContext(r.Context())
	if rctx == nil || rctx.Routes == nil {
		return r.Method, "", found.URLParam
	}
	path := r.URL.RawPath
	if path == "" {
		path = r.URL.Path
	}
	pattern = rctx.Routes.Find(found, rctx.RouteMethod, path)
	return rctx.RouteMethod, pattern, found.URLParam
}

func refuseClient(w http.ResponseWriter, code string) {
	msg := "This page is not available to your account"
	switch code {
	case ClientUnlicensedCode:
		msg = "Client sign-in is turned off on this server. Contact your provider."
	case ClientUnassignedCode:
		msg = "This account has no access yet"
	}
	writeCodedError(w, http.StatusForbidden, code, msg)
}
