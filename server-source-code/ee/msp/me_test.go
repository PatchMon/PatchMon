package msp_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestMeOnTheClientConnection(t *testing.T) {
	for _, tc := range []struct {
		modules []string
		pmvas   string
	}{{[]string{"msp_clients"}, "false"}, {[]string{"msp", "pmvas"}, "true"}} {
		r := newRig(t, rigOptions{modules: tc.modules})
		for _, name := range []string{"Acme", "Beta"} {
			id := uuid.NewString()
			r.insert("msp_clients", map[string]any{"id": id, "name": name})
			r.user("user-"+name, "readonly", id)
		}
		for range 3 {
			for _, name := range []string{"Acme", "Beta"} {
				rec := r.do(r.login("user-"+name), http.MethodGet, "/api/v1/msp/me", "")
				want := `{"client_name":"` + name + `","modules":{"pmvas":` + tc.pmvas + `}}`
				if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != want {
					t.Errorf("%v: %d %s, want %s", tc.modules, rec.Code, rec.Body, want)
				}
			}
		}
		if errs := r.queryErrors(); len(errs) != 0 {
			t.Errorf("queries failed on the client connection: %v", errs)
		}
		r.user("staff", "superadmin", "")
		if rec := r.do(r.login("staff"), http.MethodGet, "/api/v1/msp/me", ""); rec.Code != http.StatusNotFound {
			t.Errorf("staff: %d %s", rec.Code, rec.Body)
		}
	}
}
