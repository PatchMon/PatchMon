package workspace

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	goredis "github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace/engine"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const entitlementsPath = "/api/v1/license/entitlements"

var mspModules = []string{"core", "msp", "pmvas"}

func (r *rig) entitlements(user string) map[string]any {
	r.t.Helper()
	r.as(user, http.MethodGet, "", nil)
	out := r.send(mainHost, r.tokens[user], http.MethodGet, entitlementsPath, nil)
	var body map[string]any
	if err := json.Unmarshal(out.Body.Bytes(), &body); err != nil || out.Code != http.StatusOK {
		r.t.Fatalf("%d %s", out.Code, out.Body)
	}
	return body
}

func (r *rig) wantNeed(what, user string, want any) {
	r.t.Helper()
	if got := r.entitlements(user)["own_workspaces_need"]; got != want {
		r.t.Errorf("%s: %v, want %v", what, got, want)
	}
}

func TestStaffAreToldWhyThereAreNoOwnWorkspaces(t *testing.T) {
	r := newRig(t, rigOptions{off: true, unlicensed: true})
	r.cfg.MSPWorkspacesEnabled = false
	r.wantNeed("no licence", "root", nil)
	r.hold([]string{"core", "msp_clients"}, "community", time.Hour)
	r.wantNeed("client logins only", "root", nil)
	r.hold(mspModules, "community", time.Hour)
	r.wantNeed("the licence came while the server ran", "root", "restart")
	r.wantNeed("somebody who cannot open the Fleet page", "reader", nil)
	if r.want(r.as("root", http.MethodGet, "", nil), http.StatusNotFound, "not_found"); hostctx.ProcessMode() != hostctx.ModePlain {
		t.Error("the mode changed while the server ran")
	}
	r.hold(mspModules, "community", 90*24*time.Hour)
	r.wantNeed("it ran out", "root", "licence_ended")
	r.hold(mspModules, "community", time.Hour)
	r.exec(`UPDATE license_state SET revision = revision + 1, clock_high_water_at = NOW() + interval '5 days'`)
	r.lic.EvictHost("")
	r.wantNeed("clock back", "root", "clock")
	r.exec(`UPDATE license_state SET revision = revision + 1, clock_high_water_at = NULL`)
	r.lic.EvictHost("")
	t.Setenv("CORS_ORIGIN", "https://"+mainHost+", *")
	r.wantNeed("any origin", "root", "cors_origin")
	r.cfg.MSPWorkspacesOff = true
	r.wantNeed("switched off", "root", nil)
	r.cfg.MSPWorkspacesOff = false
	if err := r.lic.Release(context.Background(), "", true); err != nil {
		t.Fatal(err)
	}
	r.wantNeed("removed", "root", nil)
}

func TestALicenceThatEndsWhileWorkspacesAreOn(t *testing.T) {
	r := newRig(t, rigOptions{})
	on := func(what string) {
		t.Helper()
		if e := r.entitlements("root"); e["own_workspaces"] != true || e["own_workspaces_need"] != nil || hostctx.ProcessMode() != hostctx.ModeWorkspaces {
			t.Errorf("%s: %v", what, e)
		}
	}
	on("licensed")
	r.hold(mspModules, "community", 90*24*time.Hour)
	on("ended")
	r.want(r.as("root", http.MethodPost, "", map[string]string{}), http.StatusPaymentRequired, "module_not_available")
	if err := r.lic.Release(hostctx.WithMain(context.Background(), r.ws), "", true); err != nil {
		t.Fatal(err)
	}
	on("removed")
}

func (r *rig) start(licensed func(context.Context) (bool, error)) {
	r.t.Helper()
	undo := hostctx.EnableWorkspaces()
	undo()
	r.t.Cleanup(undo)
	ctx, log := context.Background(), slog.New(slog.DiscardHandler)
	ws, err := engine.StartWorkspaces(ctx, r.cfg, engine.Main{DB: r.d, Origins: r.cfg.CORSOrigin, Licensed: licensed}, NewSource(r.d, r.cfg), log)
	if err != nil {
		r.t.Fatal(err)
	}
	mr := miniredis.RunT(r.t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	r.t.Cleanup(func() { _ = rdb.Close() })
	r.ws = ws
	var pools *hostctx.PoolCache
	if ws != nil {
		ws.CountWith(Elsewhere(r.d, ws, log))
		r.lic.ServeWorkspaces(ws)
		pools = ws.Pools()
	}
	r.h = server.NewRouter(ctx, r.cfg, r.d, rdb, nil, r.queue, nil, nil, pools, nil, nil, log, nil, r.lic)
	r.api = built
}

var moving = regexp.MustCompile(`\d{4}-\d\d-\d\d[T ]\d\d:\d\d(:\d\d(\.\d+)?)?(Z|[+-]\d\d:?\d\d)?|[0-9a-f]{32,}|eyJ[\w-]+\.[\w-]+\.[\w-]+`)

// sameInAnotherOrder is for lists that every answer shuffles.
func sameInAnotherOrder(a, b string) bool {
	x, y := []byte(a), []byte(b)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}

func TestMainAnswersTheSameWhenTheLicenceTurnsWorkspacesOn(t *testing.T) {
	r := newRig(t, rigOptions{off: true})
	r.cfg.MSPWorkspacesEnabled = false
	r.exec(`INSERT INTO hosts (id, machine_id, friendly_name, os_type, os_version, last_update, status, api_id, api_key, created_at, updated_at)
		VALUES ('h1', 'm1', 'till', 'linux', '1', NOW(), 'active', 'api-1', 'key-1', NOW(), NOW())`)
	// Roles belong to the whole PostgreSQL server: another test package may create this one halfway through the comparison.
	r.exec(`DO $$ BEGIN CREATE ROLE patchmon_client NOLOGIN NOINHERIT; EXCEPTION WHEN duplicate_object OR unique_violation THEN NULL; END $$`)
	names := []string{mainHost, "192.0.2.10", "192.0.2.10:3000", "localhost", "localhost:3000", "second-proxy.example.test", "patchmon", "[2001:db8::1]:3000"}
	ask := func(direct bool, host, token, method, path, body string, header map[string]string) string {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "patchmon:3000"
		if direct {
			req.Host = host
		} else {
			req.Header.Set("X-Forwarded-Host", host)
			req.Header.Set("X-Forwarded-Proto", "https")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		for k, v := range header {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		r.h.ServeHTTP(rec, req)
		head := []string{}
		for k, v := range rec.Header() {
			if k != "Date" && k != "X-Request-Id" && !strings.HasPrefix(k, "X-Ratelimit") && !strings.HasPrefix(k, "Ratelimit") {
				head = append(head, k+": "+strings.Join(v, ","))
			}
		}
		slices.Sort(head)
		answer, _ := io.ReadAll(rec.Body)
		return moving.ReplaceAllString(fmt.Sprintf("%d %s %s", rec.Code, strings.Join(head, "; "), answer), "#")
	}
	all := func() map[string]string {
		out := map[string]string{}
		r.tokens = map[string]string{}
		for _, user := range []string{"root", "reader"} {
			token, rec := r.login(mainHost, user, testPassword)
			if token == "" {
				t.Fatalf("%s: %d %s", user, rec.Code, rec.Body)
			}
			r.tokens[user] = token
		}
		err := chi.Walk(r.h.(chi.Routes), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
			if method != http.MethodGet || strings.ContainsAny(route, "{*") {
				return nil
			}
			for _, user := range []string{"root", "reader", ""} {
				out["GET "+route+" as "+user] = ask(false, mainHost, r.tokens[user], method, route, "", nil)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		agent := map[string]string{"X-API-ID": "api-1", "X-API-KEY": "key-1", "Content-Type": "application/json"}
		login := `{"username":"root","password":"` + testPassword + `"}`
		for _, name := range names {
			for _, direct := range []bool{false, true} {
				at := fmt.Sprintf(" at %s, direct %v", name, direct)
				out["sign-in"+at] = ask(direct, name, "", http.MethodPost, "/api/v1/auth/login", login, map[string]string{"Content-Type": "application/json"})
				out["wrong password"+at] = ask(direct, name, "", http.MethodPost, "/api/v1/auth/login", `{"username":"root","password":"x"}`, map[string]string{"Content-Type": "application/json"})
				out["ping"+at] = ask(direct, name, "", http.MethodPost, "/api/v1/hosts/ping", `{}`, agent)
				out["report"+at] = ask(direct, name, "", http.MethodPost, "/api/v1/hosts/update", `{"hostname":"till","osType":"Ubuntu","osVersion":"24.04","architecture":"x86_64","packages":[{"name":"curl","currentVersion":"1","needsUpdate":false}],"repositories":[]}`, agent)
				for _, path := range []string{"/health", "/api/v1/auth/profile", "/api/v1/dashboard/hosts", "/api/v1/settings/login-settings", engine.AddressCheckPath + "x"} {
					out[path+at] = ask(direct, name, r.tokens["root"], http.MethodGet, path, "", nil)
				}
			}
		}
		return out
	}
	never := func(context.Context) (bool, error) { return false, nil }
	stored := func(ctx context.Context) (bool, error) {
		return license.StoredModule(ctx, store.NewLicenseStore(r.d), r.keyring, "msp")
	}
	r.start(never)
	all()
	first, second := all(), all()
	if r.ws != nil {
		t.Fatal("the plain server has workspaces")
	}
	r.start(stored)
	if r.ws == nil {
		t.Fatal("the licence did not turn them on")
	}
	on := all()
	wanted := map[string]string{
		"GET " + entitlementsPath + " as root":   `"own_workspaces":true`,
		"GET " + entitlementsPath + " as reader": "",
		"GET /api/v1/msp/workspaces as root":     `"workspaces":[]`,
		"GET /api/v1/msp/workspaces as reader":   "",
		"GET /api/v1/msp/workspaces/ as root":    `"workspaces":[]`,
		"GET /api/v1/msp/workspaces/ as reader":  "",
	}
	unsteady := 0
	for key, before := range second {
		after, asked := on[key]
		text, expected := wanted[key]
		switch {
		case expected && strings.Contains(after, text):
		case !asked && strings.HasPrefix(key, "GET /api/v1/msp/workspaces"):
		case !asked:
			t.Errorf("%s is gone", key)
		case first[key] != before:
			unsteady++
			t.Logf("by status only: %s", key)
			if after[:3] != before[:3] {
				t.Errorf("%s: %.200s\nwas %.200s", key, after, before)
			}
		case after != before && !sameInAnotherOrder(after, before):
			t.Errorf("%s: %.600s\nwas %.600s", key, after, before)
		}
	}
	for key := range on {
		if _, asked := second[key]; !asked && !strings.Contains(key, "/api/v1/msp/") {
			t.Errorf("%s is new", key)
		}
	}
	t.Logf("%d answers compared, %d of them by status only", len(second), unsteady)
	if len(second) < 300 || unsteady > len(second)/20 {
		t.Error("too few answers to prove anything")
	}
}

func TestAServerWithAProvidedLicenceHasBothKindsOfClients(t *testing.T) {
	r := newRig(t, rigOptions{modules: []string{"core", "macos", "msp_clients", "pmvas"}, plan: license.ProvidedPlan, clients: true})
	if w := r.entitlements("root"); w["provided"] != true || w["own_workspaces"] != true {
		t.Fatalf("%v", w)
	}
	api := func(status int, token, method, path string, body any) map[string]any {
		t.Helper()
		rec := r.send(mainHost, token, method, "/api/v1"+path, body)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if rec.Code != status {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
		}
		return out
	}
	root := r.tokens["root"]
	names := []string{"north", "south"}
	for _, n := range names {
		r.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ($1, $1, NOW())`, n)
		r.exec(`INSERT INTO hosts (id, machine_id, friendly_name, os_type, os_version, last_update, status, api_id, api_key, created_at, updated_at)
			VALUES ($1, $1, $1 || '-host', 'linux', '1', NOW(), 'active', $1, $1, NOW(), NOW())`, n)
		r.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ($1, $1, $1)`, n)
		c := api(http.StatusCreated, root, http.MethodPost, "/msp/clients", map[string]any{"name": n, "host_group_ids": []string{n}})
		id, _ := c["id"].(string)
		if id == "" {
			inner, _ := c["client"].(map[string]any)
			id, _ = inner["id"].(string)
		}
		api(http.StatusCreated, root, http.MethodPost, "/msp/clients/"+id+"/users", map[string]any{"username": n + "-user", "email": n + "@example.test", "password": testPassword, "first_name": n, "last_name": "U", "role": "readonly"})
	}
	sees := func(when string) {
		t.Helper()
		for i, n := range names {
			token, rec := r.login(mainHost, n+"-user", testPassword)
			if token == "" {
				t.Fatalf("%s, %s: %d %s", when, n, rec.Code, rec.Body)
			}
			list := r.send(mainHost, token, http.MethodGet, "/api/v1/dashboard/hosts", nil).Body.String()
			if !strings.Contains(list, n+"-host") || strings.Contains(list, names[1-i]+"-host") {
				t.Errorf("%s, %s sees %s", when, n, list)
			}
		}
	}
	answers := func(status int) {
		t.Helper()
		if rec := r.send(acmeHost, "", http.MethodGet, loginPage, nil); rec.Code != status {
			t.Errorf("the workspace answers %d, want %d", rec.Code, status)
		}
	}
	sees("before the workspace")
	w, password := r.active("Acme Ltd", acmeHost)
	if _, rec := r.login(acmeHost, "ana", password); rec.Code != http.StatusOK {
		t.Errorf("sign-in to the workspace: %d", rec.Code)
	}
	if token, _ := r.login(acmeHost, "north-user", testPassword); token != "" {
		t.Error("a client user of main signs in to the workspace")
	}
	sees("beside the workspace")
	for _, step := range []struct {
		method, path string
		status       int
	}{{http.MethodPost, "/suspend", http.StatusServiceUnavailable}, {http.MethodPost, "/resume", http.StatusOK}, {http.MethodPost, "/suspend", http.StatusServiceUnavailable}, {http.MethodDelete, "", http.StatusServiceUnavailable}} {
		r.want(r.as("root", step.method, "/"+w.ID+step.path, map[string]string{"confirm": "Acme Ltd"}), http.StatusOK, "")
		answers(step.status)
		sees("after " + step.method + step.path)
	}
}
