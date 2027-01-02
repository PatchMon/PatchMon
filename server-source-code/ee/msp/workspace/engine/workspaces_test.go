package engine_test

import (
	"bytes"
	stdctx "context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace/engine"
	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace/engine/enginetest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

const (
	wsA = "acme.example.test"
	wsB = "beta.example.test"
)

func row(id, address string, state engine.WorkspaceState) engine.Workspace {
	return engine.Workspace{ID: id, Address: address, State: state, DatabaseURL: "postgresql://u:p@db:5432/" + id}
}

type workspaceRig struct {
	src         *enginetest.Source
	ws          *engine.Workspaces
	main, a, b  *database.DB
	seen        stdctx.Context
	seenRequest *http.Request
}

func newWorkspaceRig(t *testing.T, rows ...engine.Workspace) *workspaceRig {
	t.Helper()
	r := &workspaceRig{src: enginetest.NewSource(rows...), main: &database.DB{}, a: &database.DB{}, b: &database.DB{}}
	r.ws = enginetest.Workspaces(t, r.src, map[string]*database.DB{wsA: r.a, wsB: r.b})
	return r
}

func (r *workspaceRig) get(host string, forwarded ...string) *httptest.ResponseRecorder {
	r.seen = nil
	h := r.ws.Middleware(r.main, nil)(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		r.seen, r.seenRequest = req.Context(), req
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = host
	for _, f := range forwarded {
		req.Header.Add("X-Forwarded-Host", f)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestWorkspaceHostRules(t *testing.T) {
	r := newWorkspaceRig(t,
		row("a", wsA, engine.WorkspaceActive),
		row("b", wsB, engine.WorkspaceActive),
		row("s", "suspended.example.test", engine.WorkspaceSuspended),
		row("d", "deleted.example.test", engine.WorkspaceDeleted),
		row("c", "creating.example.test", "creating"),
		row("r", "released.example.test", engine.WorkspaceReleased),
	)
	const main, refused = "main", "refused"
	for _, tc := range []struct {
		name, host string
		forwarded  []string
		want       string
	}{
		{"workspace", "patchmon:3000", []string{wsA}, wsA},
		{"other workspace", "patchmon:3000", []string{wsB}, wsB},
		{"case, spaces, port and final dot", "patchmon:3000", []string{" ACME.Example.Test.:8443 "}, wsA},
		{"the proxy's own value is the last one", "patchmon:3000", []string{"beta.example.test, acme.example.test"}, wsA},
		{"several header lines", "patchmon:3000", []string{"beta.example.test", "acme.example.test"}, wsA},
		{"no header, Host names a workspace", wsA + ":3000", nil, wsA},
		{"empty header, Host names a workspace", wsA, []string{""}, wsA},
		{"header of commas only, Host names a workspace", wsA, []string{" , ,"}, wsA},
		{"both name the same workspace", wsA + ":3000", []string{wsA}, wsA},
		{"header names one workspace, Host another", wsB, []string{wsA}, refused},
		{"header names main, Host a workspace", wsA, []string{"patch.example.test"}, refused},
		{"header names main, Host a suspended workspace", "suspended.example.test", []string{"patch.example.test"}, refused},
		{"header names main, Host a released address", "released.example.test", []string{"patch.example.test"}, main},
		{"header names a workspace, Host main", "patch.example.test", []string{wsA}, wsA},
		{"main through its proxy", "patchmon:3000", []string{"patch.example.test"}, main},
		{"main on the LAN", "192.168.1.10:3000", nil, main},
		{"main on IPv6", "[fd00::10]:3000", nil, main},
		{"no host at all", "", nil, main},
		{"part of a name is another name", "x." + wsA, nil, main},
		{"suspended", "patchmon:3000", []string{"suspended.example.test"}, refused},
		{"suspended without the header", "suspended.example.test", nil, refused},
		{"deleted", "patchmon:3000", []string{"DELETED.example.test:443"}, refused},
		{"deleted without the header, final dot", "deleted.example.test.", nil, refused},
		{"a state nobody knows", "patchmon:3000", []string{"creating.example.test"}, refused},
		{"released", "patchmon:3000", []string{"released.example.test"}, main},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := r.get(tc.host, tc.forwarded...)
			if tc.want == refused {
				var body map[string]string
				if rec.Code != http.StatusServiceUnavailable || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body["code"] != "host_not_found" || r.seen != nil {
					t.Fatalf("status %d body %s, handler ran: %v", rec.Code, rec.Body, r.seen != nil)
				}
				return
			}
			if r.seen == nil {
				t.Fatalf("status %d body %s", rec.Code, rec.Body)
			}
			db, kind, host, key, job := r.main, hostctx.KindMain, "", "k", ""
			if tc.want != main {
				db, kind, host, key, job = map[string]*database.DB{wsA: r.a, wsB: r.b}[tc.want], hostctx.KindWorkspace, tc.want, "t:"+tc.want+":k", tc.want
			}
			if hostctx.DBFromContext(r.seen) != db || hostctx.KindOf(r.seen) != kind || hostctx.TenantHostKey(r.seen) != host {
				t.Fatalf("served as %v %q", hostctx.KindOf(r.seen), hostctx.TenantHostKey(r.seen))
			}
			if got := hostctx.TenantKey(r.seen, "k"); got != key {
				t.Fatalf("Redis key %q", got)
			}
			if got := hostctx.JobHost(r.seenRequest); got != job {
				t.Fatalf("job host %q", got)
			}
		})
	}
}

func TestJobRule(t *testing.T) {
	r := newWorkspaceRig(t,
		row("a", wsA, engine.WorkspaceActive),
		row("s", "suspended.example.test", engine.WorkspaceSuspended),
		row("d", "deleted.example.test", engine.WorkspaceDeleted),
		row("r", "released.example.test", engine.WorkspaceReleased),
		row("old", wsB, engine.WorkspaceReleased),
		row("b", wsB, engine.WorkspaceActive),
	)
	mainCtx := hostctx.WithMain(stdctx.Background(), r.ws)
	for _, tc := range []struct {
		payload, want string
		refused       bool
	}{
		{"", "", false},
		{"  ", "", false},
		{"patch.example.test", "", false},
		{"192.168.1.10:3000", "", false},
		{wsA, wsA, false},
		{"ACME.example.test:443", wsA, false},
		{wsB, wsB, false},
		{"suspended.example.test", "", true},
		{"Deleted.example.test.", "", true},
		{"released.example.test", "", true},
	} {
		e, err := r.ws.JobEntry(tc.payload)
		if errors.Is(err, engine.ErrWorkspaceNotServed) != tc.refused || (err != nil && !tc.refused) {
			t.Errorf("%q: err %v", tc.payload, err)
		}
		got := ""
		if e != nil {
			got = e.Host
		}
		if got != tc.want {
			t.Errorf("%q belongs to %q, want %q", tc.payload, got, tc.want)
		}
		wantHere := tc.want == "" && !tc.refused
		if here := hostctx.PayloadHost(mainCtx, tc.payload) == ""; here != wantHere {
			t.Errorf("%q seen from main: here=%v", tc.payload, here)
		}
	}
	if got := hostctx.PayloadHost(hostctx.WithEntry(mainCtx, &hostctx.Entry{Host: wsA}), "patch.example.test"); got != "patch.example.test" {
		t.Errorf("a workspace must not take main's job as its own, got %q", got)
	}
	if got := hostctx.PayloadHost(stdctx.Background(), "patch.example.test"); got != "patch.example.test" {
		t.Errorf("without workspaces the host stays, got %q", got)
	}
}

// closable is a database that can be closed; a pool that was evicted closes its one after a minute.
func closable(t *testing.T) *database.DB {
	t.Helper()
	d := pgtest.OpenEmpty(t)
	if _, err := d.Exec(stdctx.Background(), `INSERT INTO install_state (id, setup_completed_at) VALUES (1, NOW())`); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestReloadEndsWhatStopped(t *testing.T) {
	a, b := row("a", wsA, engine.WorkspaceActive), row("b", wsB, engine.WorkspaceActive)
	r := newWorkspaceRig(t, a, b)
	r.a, r.b = closable(t), closable(t)
	r.ws = enginetest.Workspaces(t, r.src, map[string]*database.DB{wsA: r.a, wsB: r.b})
	var stopped []string
	r.ws.OnStop(func(old *hostctx.Entry) { stopped = append(stopped, old.ID+" "+old.Host) })
	reload := func(want ...string) {
		t.Helper()
		stopped = nil
		if err := r.ws.Reload(stdctx.Background()); err != nil {
			t.Fatal(err)
		}
		slices.Sort(stopped)
		if !slices.Equal(stopped, want) {
			t.Fatalf("stopped %v, want %v", stopped, want)
		}
	}
	reload()

	a.State = engine.WorkspaceSuspended
	r.src.Set(a, b)
	if r.get(wsA); r.seen == nil {
		t.Fatal("a change in the table counts after Reload, not before")
	}
	reload("a " + wsA)
	if rec := r.get(wsA); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("suspended workspace answers %d", rec.Code)
	}
	if r.get(wsB); hostctx.DBFromContext(r.seen) != r.b {
		t.Fatal("the other workspace must go on")
	}

	a.State = engine.WorkspaceActive
	r.src.Set(a, b)
	reload()
	if r.get(wsA); hostctx.DBFromContext(r.seen) != r.a {
		t.Fatal("a resumed workspace must answer again")
	}

	r.src.Fail(errors.New("read failed"))
	a.State = engine.WorkspaceSuspended
	r.src.Set(a, b)
	stopped = nil
	if err := r.ws.Reload(stdctx.Background()); err == nil || len(stopped) != 0 {
		t.Fatalf("err %v stopped %v", err, stopped)
	}
	if r.get(wsA); r.seen == nil {
		t.Fatal("the last list stays after a failed read")
	}
	if r.get(wsB); r.seen == nil {
		t.Fatal("the last list stays after a failed read")
	}
	r.src.Fail(nil)

	a.State, a.DatabaseURL = engine.WorkspaceActive, "postgresql://u:p@db:5432/moved"
	r.src.Set(a, b)
	reload("a " + wsA)
	b.Address = "new.example.test"
	r.src.Set(a, b)
	reload("b " + wsB)
}

func TestRowsThatContradictEachOtherAreNotServed(t *testing.T) {
	good := row("good", wsA, engine.WorkspaceActive)
	other := func(id, address, url string) engine.Workspace {
		return engine.Workspace{ID: id, Address: address, State: engine.WorkspaceActive, DatabaseURL: url}
	}
	for name, rows := range map[string][]engine.Workspace{
		"one address twice":                 {other("x", "x.example.test", "postgresql://u:p@db/x"), other("y", "X.example.test.", "postgresql://u:p@db/y")},
		"an active and a suspended address": {other("x", "x.example.test", "postgresql://u:p@db/x"), row("y", "x.example.test", engine.WorkspaceSuspended)},
		"one ID twice":                      {other("x", "x.example.test", "postgresql://u:p@db/x"), other("x", "y.example.test", "postgresql://u:p@db/y")},
		"one database twice":                {other("x", "x.example.test", "postgresql://u:p@db/x"), other("y", "y.example.test", "postgres://v:q@db:5432/x?sslmode=disable")},
		"main's database":                   {other("x", "x.example.test", "postgresql://u:p@main-db:5432/patchmon")},
		"no database":                       {other("x", "x.example.test", "")},
		"no ID":                             {other("", "x.example.test", "postgresql://u:p@db/x")},
	} {
		t.Run(name, func(t *testing.T) {
			var log bytes.Buffer
			src := enginetest.NewSource(append(rows, good, row("n", " ", engine.WorkspaceActive), row("l", "localhost", engine.WorkspaceActive), row("i", "192.168.1.10", engine.WorkspaceDeleted))...)
			ws, err := engine.NewWorkspaces(stdctx.Background(), src, &config.Config{DatabaseURL: "postgresql://patchmon:secret@main-db/patchmon"}, engine.Main{}, slog.New(slog.NewTextHandler(&log, nil)))
			if err != nil {
				t.Fatal(err)
			}
			if hosts := ws.Pools().ListHosts(); !slices.Equal(hosts, []string{wsA}) {
				t.Fatalf("served %v", hosts)
			}
			for _, r := range rows {
				if _, err := ws.JobEntry(r.Address); !errors.Is(err, engine.ErrWorkspaceNotServed) {
					t.Errorf("%s: a job must be refused, got %v", r.Address, err)
				}
			}
			for _, mains := range []string{"localhost:3000", "192.168.1.10:3000"} {
				if e, err := ws.JobEntry(mains); e != nil || err != nil {
					t.Errorf("%s must stay main's: %v %v", mains, e, err)
				}
			}
			if !strings.Contains(log.String(), "workspace not served") || strings.Contains(log.String(), "u:p") || strings.Contains(log.String(), "secret") {
				t.Errorf("log: %s", log.String())
			}
		})
	}
}

func TestAnAddressStaysClosedWhenItsRowIsGone(t *testing.T) {
	a, b := row("a", wsA, engine.WorkspaceActive), row("b", wsB, engine.WorkspaceSuspended)
	r := newWorkspaceRig(t, a, b, row("r", "released.example.test", engine.WorkspaceReleased))
	moved := row("a", "new.example.test", engine.WorkspaceActive)
	for name, rows := range map[string][]engine.Workspace{"the address changed": {moved, b}, "the list is empty": nil} {
		r.src.Set(rows...)
		for range 2 {
			if err := r.ws.Reload(stdctx.Background()); err != nil {
				t.Fatal(err)
			}
		}
		for _, address := range []string{wsA, wsB} {
			if rec := r.get(address); rec.Code != http.StatusServiceUnavailable || r.seen != nil {
				t.Errorf("%s: %s answers %d", name, address, rec.Code)
			}
			if e, err := r.ws.JobEntry(address); e != nil || !errors.Is(err, engine.ErrWorkspaceNotServed) {
				t.Errorf("%s: a job of %s: %v %v", name, address, e, err)
			}
		}
		if r.get("released.example.test"); r.seen == nil {
			t.Errorf("%s: a released address no longer opens main", name)
		}
	}
}

func TestAWorkspaceAddressInCORSOriginStaysClosed(t *testing.T) {
	var log bytes.Buffer
	r := &workspaceRig{main: &database.DB{}, src: enginetest.NewSource(row("l", "Listed.example.test", engine.WorkspaceActive), row("s", "second.example.test", engine.WorkspaceSuspended),
		row("r", "released.example.test", engine.WorkspaceReleased), row("a", wsA, engine.WorkspaceActive))}
	origins := "https://patch.example.test, https://listed.example.test:8443, http://second.example.test, https://released.example.test"
	var err error
	if r.ws, err = engine.NewWorkspaces(stdctx.Background(), r.src, &config.Config{}, engine.Main{Origins: origins}, slog.New(slog.NewTextHandler(&log, nil))); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"listed.example.test", "second.example.test"} {
		for _, rec := range []*httptest.ResponseRecorder{r.get(name), r.get("patchmon:3000", name)} {
			if rec.Code != http.StatusServiceUnavailable || r.seen != nil {
				t.Errorf("%s answers %d, handler ran: %v", name, rec.Code, r.seen != nil)
			}
		}
		if e, err := r.ws.JobEntry(name); e != nil || !errors.Is(err, engine.ErrWorkspaceNotServed) {
			t.Errorf("a job of %s: %v %v", name, e, err)
		}
	}
	for _, name := range []string{"patch.example.test", "released.example.test"} {
		if r.get(name); r.seen == nil || hostctx.DBFromContext(r.seen) != r.main {
			t.Errorf("%s must open main", name)
		}
	}
	if hosts := r.ws.Pools().ListHosts(); !slices.Equal(hosts, []string{wsA}) || strings.Count(log.String(), "does not belong in CORS_ORIGIN") != 2 {
		t.Errorf("served %v, log %s", hosts, log.String())
	}
}

func TestStartWorkspaces(t *testing.T) {
	broken := enginetest.NewSource()
	broken.Fail(errors.New("relation does not exist"))
	deleted := enginetest.NewSource(row("d", wsA, engine.WorkspaceDeleted))
	const registry = "postgresql://registry"
	for _, tc := range []struct {
		name    string
		cfg     config.Config
		src     engine.WorkspaceSource
		on      bool
		fail    bool
		mode    hostctx.Mode
		origins string
	}{
		{"plain", config.Config{}, enginetest.NewSource(), false, false, hostctx.ModePlain, "https://patch.example.test"},
		{"plain, build without workspaces", config.Config{}, nil, false, false, hostctx.ModePlain, "https://patch.example.test"},
		{"on, none yet", config.Config{MSPWorkspacesEnabled: true}, enginetest.NewSource(), true, false, hostctx.ModeWorkspaces, "https://patch.example.test"},
		{"on, build without workspaces", config.Config{MSPWorkspacesEnabled: true}, nil, false, true, hostctx.ModePlain, "https://patch.example.test"},
		{"setting gone, a deleted one exists", config.Config{}, deleted, true, false, hostctx.ModeWorkspaces, "https://patch.example.test"},
		{"list unreadable, setting on", config.Config{MSPWorkspacesEnabled: true}, broken, false, true, hostctx.ModePlain, "https://patch.example.test"},
		{"list unreadable, setting gone", config.Config{}, broken, false, true, hostctx.ModePlain, "https://patch.example.test"},
		{"Cloud never reads the list", config.Config{RegistryDatabaseURL: registry}, broken, false, false, hostctx.ModePlain, "https://patch.example.test"},
		{"Cloud ignores rows", config.Config{RegistryDatabaseURL: registry}, deleted, false, false, hostctx.ModePlain, "https://patch.example.test"},
		{"any origin, plain", config.Config{}, enginetest.NewSource(), false, false, hostctx.ModePlain, "*"},
		{"any origin, on", config.Config{MSPWorkspacesEnabled: true}, enginetest.NewSource(), false, true, hostctx.ModePlain, "*"},
		{"any origin among others, setting gone", config.Config{}, deleted, false, true, hostctx.ModePlain, "https://patch.example.test, *"},
		{"any origin on Cloud", config.Config{RegistryDatabaseURL: registry}, deleted, false, false, hostctx.ModePlain, "*"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			undo := hostctx.EnableWorkspaces()
			undo()
			t.Cleanup(undo)
			ws, err := engine.StartWorkspaces(stdctx.Background(), &tc.cfg, engine.Main{Origins: tc.origins}, tc.src, slog.New(slog.DiscardHandler))
			if (err != nil) != tc.fail || (ws != nil) != tc.on || hostctx.ProcessMode() != tc.mode {
				t.Fatalf("ws=%v err=%v mode=%v", ws != nil, err, hostctx.ProcessMode())
			}
		})
	}
	if got := engine.DecideMode(&config.Config{RegistryDatabaseURL: registry, MSPWorkspacesEnabled: true}, true); got != hostctx.ModeCloud {
		t.Errorf("a registry is always Cloud, got %v", got)
	}
}

func TestTheLicenceStartsWorkspaces(t *testing.T) {
	const own = "https://patch.example.test"
	yes := func(stdctx.Context) (bool, error) { return true, nil }
	no := func(stdctx.Context) (bool, error) { return false, nil }
	unreadable := func(stdctx.Context) (bool, error) { return false, errors.New("the licence is broken") }
	never := func(stdctx.Context) (bool, error) { t.Error("the licence was read"); return true, nil }
	none, deleted, broken := enginetest.NewSource(), enginetest.NewSource(row("d", wsA, engine.WorkspaceDeleted)), enginetest.NewSource()
	broken.Fail(errors.New("relation does not exist"))
	for _, tc := range []struct {
		name     string
		cfg      config.Config
		src      engine.WorkspaceSource
		licensed func(stdctx.Context) (bool, error)
		origins  string
		on, fail bool
		says     string
	}{
		{"licensed", config.Config{}, none, yes, own, true, false, ""},
		{"not licensed", config.Config{}, none, no, own, false, false, ""},
		{"unreadable", config.Config{}, none, unreadable, own, false, false, "the licence is broken"},
		{"unreadable, one was deleted", config.Config{}, deleted, unreadable, own, true, false, engine.WorkspacesStayOn},
		{"off", config.Config{MSPWorkspacesOff: true}, none, never, own, false, false, ""},
		{"off, one was deleted", config.Config{MSPWorkspacesOff: true}, deleted, never, own, true, false, engine.WorkspacesCannotGoOff},
		{"off, any origin", config.Config{MSPWorkspacesOff: true}, none, never, "*", false, false, ""},
		{"off, any origin, one was deleted", config.Config{MSPWorkspacesOff: true}, deleted, never, "*", false, true, ""},
		{"off, list unreadable", config.Config{MSPWorkspacesOff: true}, broken, never, own, false, true, ""},
		{"a typo", config.Config{MSPWorkspacesOff: true, MSPWorkspacesUnknown: "True"}, none, never, own, false, false, "allowed are true, false or empty"},
		{"licensed, build without workspaces", config.Config{}, nil, never, own, false, false, ""},
		{"set", config.Config{MSPWorkspacesEnabled: true}, none, never, own, true, false, ""},
		{"set, one was deleted", config.Config{MSPWorkspacesEnabled: true}, deleted, never, own, true, false, ""},
		{"Cloud", config.Config{RegistryDatabaseURL: "postgresql://registry"}, deleted, never, own, false, false, ""},
		{"a typo on Cloud", config.Config{RegistryDatabaseURL: "postgresql://registry", MSPWorkspacesOff: true, MSPWorkspacesUnknown: "True"}, deleted, never, own, false, false, ""},
		{"licensed, one was deleted", config.Config{}, deleted, yes, own, true, false, ""},
		{"licence gone, one was deleted", config.Config{}, deleted, no, own, true, false, engine.WorkspacesStayOn},
		{"licensed, any origin", config.Config{}, none, yes, "*", false, false, "CORS_ORIGIN is *"},
		{"not licensed, any origin", config.Config{}, none, no, "*", false, false, ""},
		{"licensed, any origin, one was deleted", config.Config{}, deleted, yes, own + ", *", false, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			undo := hostctx.EnableWorkspaces()
			undo()
			t.Cleanup(undo)
			var said bytes.Buffer
			ws, err := engine.StartWorkspaces(stdctx.Background(), &tc.cfg, engine.Main{Origins: tc.origins, Licensed: tc.licensed}, tc.src, slog.New(slog.NewTextHandler(&said, nil)))
			if (err != nil) != tc.fail || (ws != nil) != tc.on || (hostctx.ProcessMode() == hostctx.ModeWorkspaces) != tc.on {
				t.Fatalf("ws=%v err=%v mode=%v", ws != nil, err, hostctx.ProcessMode())
			}
			if !strings.Contains(said.String(), tc.says) || (tc.says == "" && said.Len() > 0) {
				t.Errorf("said %q, want %q", said.String(), tc.says)
			}
			if ws == nil {
				return
			}
			if kept := tc.says == engine.WorkspacesStayOn || tc.says == engine.WorkspacesCannotGoOff; (ws.Kept() != "") != kept {
				t.Errorf("kept %q", ws.Kept())
			}
			if e, err := ws.JobEntry("name-of-the-proxy.example.test"); e != nil || err != nil {
				t.Errorf("a job from before the new mode: %v %v", e, err)
			}
		})
	}
}

func TestKindOf(t *testing.T) {
	bg := stdctx.Background()
	r := newWorkspaceRig(t, row("a", wsA, engine.WorkspaceActive))
	workspace, err := r.ws.JobEntry(wsA)
	if err != nil {
		t.Fatal(err)
	}
	mainCtx := hostctx.WithMain(bg, r.ws)
	check := func(name string, ctx stdctx.Context, want hostctx.Kind) {
		t.Helper()
		if got := hostctx.KindOf(ctx); got != want {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
	check("main", mainCtx, hostctx.KindMain)
	check("unmarked on a server with workspaces", bg, hostctx.KindWorkspace)
	check("workspace", hostctx.WithEntry(bg, workspace), hostctx.KindWorkspace)
	check("workspace job", hostctx.WithEntry(bg, workspace.JobEntry(wsA)), hostctx.KindWorkspace)
	check("workspace on top of main", hostctx.WithEntry(mainCtx, workspace), hostctx.KindWorkspace)
	check("main on top of a workspace", hostctx.WithMain(hostctx.WithEntry(bg, workspace), r.ws), hostctx.KindMain)
	check("an entry somebody built", hostctx.WithEntry(bg, &hostctx.Entry{Host: wsA}), hostctx.KindWorkspace)

	if hostctx.WithMain(bg, nil) != bg {
		t.Error("without workspaces there is no main to mark")
	}
}
