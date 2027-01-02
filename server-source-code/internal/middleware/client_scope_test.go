package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/go-chi/chi/v5"
)

type fakeHook struct {
	clientscope.Hook
	scope          *clientscope.Scope
	lookup, dbErr  error
	access         clientscope.Access
	db             *database.DB
	enter          error
	left           bool
	method, routed string
	unlicensed     bool
}

func (f *fakeHook) Licensed(context.Context) bool { return !f.unlicensed }

func (f *fakeHook) Lookup(context.Context, *database.DB, string) (*clientscope.Scope, error) {
	return f.scope, f.lookup
}

func (f *fakeHook) Access(method, pattern string) clientscope.Access {
	f.method, f.routed = method, pattern
	return f.access
}

func (f *fakeHook) ClientDB(context.Context, *database.DB) (*database.DB, error) {
	return f.db, f.dbErr
}

func (*fakeHook) HasClients(context.Context, clientscope.QueryRow) (bool, error) { return false, nil }

func (*fakeHook) BelongsToClient(context.Context, clientscope.QueryRow, string) (bool, error) {
	return false, nil
}

func (*fakeHook) HeldToWindow(context.Context, clientscope.QueryRow, string, string) (string, error) {
	return "", nil
}

func (f *fakeHook) Enter(context.Context, *database.DB) (func(), error) {
	return func() { f.left = true }, f.enter
}

func TestClientScope(t *testing.T) {
	normal, client := &database.DB{}, &database.DB{}
	member := &clientscope.Scope{ClientID: "c", Role: "readonly", UserID: "u"}
	for name, c := range map[string]struct {
		hook     clientscope.Hook
		role     string
		status   int
		code     string
		seenRole string
		seenDB   *database.DB
	}{
		"staff without a hook":         {nil, "admin", 200, "", "admin", normal},
		"reserved role without a hook": {nil, models.RoleMSPClient, 403, ClientScopeCode, "", nil},
		"staff":                        {&fakeHook{unlicensed: true}, "admin", 200, "", "admin", normal},
		"reserved role with no client": {&fakeHook{}, models.RoleMSPClient, 403, ClientScopeCode, "", nil},
		"unassigned, stale token":      {&fakeHook{lookup: clientscope.ErrNoClient}, "admin", 403, ClientUnassignedCode, "", nil},
		"unassigned":                   {&fakeHook{lookup: clientscope.ErrNoClient}, models.RoleMSPClient, 403, ClientUnassignedCode, "", nil},
		"unassigned and not licensed":  {&fakeHook{lookup: clientscope.ErrNoClient, unlicensed: true}, models.RoleMSPClient, 403, ClientUnassignedCode, "", nil},
		"client busy":                  {&fakeHook{scope: member, access: clientscope.ClientPool, db: client, enter: clientscope.ErrBusy}, models.RoleMSPClient, 429, ClientBusyCode, "", nil},
		"no turn":                      {&fakeHook{scope: member, access: clientscope.ClientPool, db: client, enter: errors.New("down")}, models.RoleMSPClient, 503, "", "", nil},
		"lookup failed for staff":      {&fakeHook{lookup: errors.New("down")}, "admin", 503, "", "", nil},
		"not licensed":                 {&fakeHook{scope: member, access: clientscope.OwnAccount, unlicensed: true}, models.RoleMSPClient, 403, ClientUnlicensedCode, "", nil},
		"closed route":                 {&fakeHook{scope: member}, models.RoleMSPClient, 403, ClientScopeCode, "", nil},
		"unknown access value":         {&fakeHook{scope: member, access: 9}, models.RoleMSPClient, 403, ClientScopeCode, "", nil},
		"own account":                  {&fakeHook{scope: member, access: clientscope.OwnAccount}, models.RoleMSPClient, 200, "", "readonly", normal},
		"client pool":                  {&fakeHook{scope: member, access: clientscope.ClientPool, db: client}, models.RoleMSPClient, 200, "", "readonly", client},
		"client with a staff token":    {&fakeHook{scope: member, access: clientscope.ClientPool, db: client}, "superadmin", 200, "", "readonly", client},
		"client pool failed":           {&fakeHook{scope: member, access: clientscope.ClientPool, dbErr: errors.New("down")}, models.RoleMSPClient, 503, "", "", nil},
		"client pool missing":          {&fakeHook{scope: member, access: clientscope.ClientPool}, models.RoleMSPClient, 503, "", "", nil},
	} {
		t.Run(name, func(t *testing.T) {
			var role string
			var db *database.DB
			var scoped bool
			m := chi.NewRouter()
			m.Group(func(g chi.Router) {
				g.Use(func(next http.Handler) http.Handler {
					return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						ctx := hostctx.WithDB(context.WithValue(r.Context(), UserIDKey, "u"), normal)
						next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, UserRoleKey, c.role)))
					})
				})
				g.Use(ClientScope(c.hook, normal))
				g.Get("/x", func(_ http.ResponseWriter, r *http.Request) {
					role, _ = r.Context().Value(UserRoleKey).(string)
					db = hostctx.DBFromContext(r.Context())
					_, scoped = clientscope.From(r.Context())
				})
			})
			rec := httptest.NewRecorder()
			m.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
			if rec.Code != c.status || (c.code != "" && !strings.Contains(rec.Body.String(), `"code":"`+c.code+`"`)) {
				t.Fatalf("%d %s", rec.Code, rec.Body.String())
			}
			if f, ok := c.hook.(*fakeHook); ok && f.left != (c.seenDB == client) {
				t.Errorf("turn given back: %v", f.left)
			}
			if role != c.seenRole || db != c.seenDB || scoped != (c.seenRole == "readonly") {
				t.Errorf("handler saw role %q, scoped %v, client database %v", role, scoped, db == client)
			}
		})
	}
}

func TestClientScopeAsksChiForTheFullPattern(t *testing.T) {
	for _, c := range []struct{ method, path, want string }{
		{"GET", "/api/v1/hosts", "/api/v1/hosts"},
		{"GET", "/api/v1/hosts/abc", "/api/v1/hosts/{hostId}"},
		{"GET", "/api/v1/hosts/options", "/api/v1/hosts/options"},
		{"GET", "/api/v1/hosts/a%2Fb", "/api/v1/hosts/{hostId}"},
		{"DELETE", "/api/v1/hosts/options", "/api/v1/hosts/{hostId}"},
		{"GET", "/api/v1/vulnerabilities/cves/1", "/api/v1/vulnerabilities/cves/{id}"},
		{"GET", "/api/v1/docs/a/b", "/api/v1/docs/*"},
	} {
		hook := &fakeHook{scope: &clientscope.Scope{ClientID: "c", Role: "r", UserID: "u"}}
		none := func(http.ResponseWriter, *http.Request) { t.Error("a closed route was served") }
		m := chi.NewRouter()
		m.Route("/api/v1", func(r chi.Router) {
			r.Group(func(r chi.Router) {
				r.Use(ClientScope(hook, &database.DB{}))
				r.Get("/hosts", none)
				r.Get("/hosts/options", none)
				r.Get("/hosts/{hostId}", none)
				r.Delete("/hosts/{hostId}", none)
				r.Get("/docs/*", none)
				r.Route("/vulnerabilities", func(r chi.Router) { r.Get("/cves/{id}", none) })
			})
		})
		rec := httptest.NewRecorder()
		m.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		if rec.Code != http.StatusForbidden || hook.method != c.method || hook.routed != c.want {
			t.Errorf("%s %s: %d, asked for %s %q, want %q", c.method, c.path, rec.Code, hook.method, hook.routed, c.want)
		}
	}
}

func (*fakeHook) Act(context.Context, clientscope.QueryRow, clientscope.QueryRow, clientscope.ActionRequest) (clientscope.Verdict, error) {
	return clientscope.Verdict{}, nil
}

func (*fakeHook) StillMay(context.Context, pgx.Tx, clientscope.Scope, clientscope.Action) (bool, error) {
	return false, nil
}

func (*fakeHook) RunRefusal(context.Context, clientscope.QueryRow, string) (string, error) {
	return "", nil
}

func (*fakeHook) RebootRefusal(context.Context, clientscope.QueryRow, string) (string, error) {
	return "", nil
}
