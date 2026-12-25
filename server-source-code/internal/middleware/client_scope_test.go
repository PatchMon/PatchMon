package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/go-chi/chi/v5"
)

type fakeHook struct {
	scope          *clientscope.Scope
	lookup, dbErr  error
	access         clientscope.Access
	db             *database.DB
	method, routed string
}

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

func TestClientScope(t *testing.T) {
	normal, client := &database.DB{}, &database.DB{}
	member := &clientscope.Scope{ClientID: "c", Role: "readonly", UserID: "u"}
	yes := func(context.Context) bool { return true }
	no := func(context.Context) bool { return false }
	for name, c := range map[string]struct {
		hook     clientscope.Hook
		role     string
		licensed func(context.Context) bool
		status   int
		code     string
		seenRole string
		seenDB   *database.DB
	}{
		"staff without a hook":              {nil, "admin", yes, 200, "", "admin", normal},
		"reserved role without a hook":      {nil, models.RoleMSPClient, yes, 403, ClientScopeCode, "", nil},
		"staff":                             {&fakeHook{}, "admin", no, 200, "", "admin", normal},
		"reserved role with no client":      {&fakeHook{}, models.RoleMSPClient, yes, 403, ClientScopeCode, "", nil},
		"stored reserved role, stale token": {&fakeHook{lookup: clientscope.ErrNoClient}, "admin", yes, 403, ClientScopeCode, "", nil},
		"lookup failed for staff":           {&fakeHook{lookup: errors.New("down")}, "admin", yes, 503, "", "", nil},
		"not licensed":                      {&fakeHook{scope: member, access: clientscope.OwnAccount}, models.RoleMSPClient, no, 403, ClientUnlicensedCode, "", nil},
		"no licence check":                  {&fakeHook{scope: member, access: clientscope.OwnAccount}, models.RoleMSPClient, nil, 403, ClientUnlicensedCode, "", nil},
		"closed route":                      {&fakeHook{scope: member}, models.RoleMSPClient, yes, 403, ClientScopeCode, "", nil},
		"unknown access value":              {&fakeHook{scope: member, access: 9}, models.RoleMSPClient, yes, 403, ClientScopeCode, "", nil},
		"own account":                       {&fakeHook{scope: member, access: clientscope.OwnAccount}, models.RoleMSPClient, yes, 200, "", "readonly", normal},
		"client pool":                       {&fakeHook{scope: member, access: clientscope.ClientPool, db: client}, models.RoleMSPClient, yes, 200, "", "readonly", client},
		"client with a staff token":         {&fakeHook{scope: member, access: clientscope.ClientPool, db: client}, "superadmin", yes, 200, "", "readonly", client},
		"client pool failed":                {&fakeHook{scope: member, access: clientscope.ClientPool, dbErr: errors.New("down")}, models.RoleMSPClient, yes, 503, "", "", nil},
		"client pool missing":               {&fakeHook{scope: member, access: clientscope.ClientPool}, models.RoleMSPClient, yes, 503, "", "", nil},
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
				g.Use(ClientScope(c.hook, normal, c.licensed))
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
				r.Use(ClientScope(hook, &database.DB{}, func(context.Context) bool { return true }))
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
