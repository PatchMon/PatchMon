package servertest

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"
	"github.com/hibiken/asynq"
	goredis "github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace/engine"
	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace/engine/enginetest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	proxyName = "patch.example.test"
	lanName   = "192.168.1.10:3000"
	acme      = "acme.example.test"
	beta      = "beta.example.test"
	hostOne   = "11111111-1111-4111-8111-111111111111"
	hostTwo   = "22222222-2222-4222-8222-222222222222"
)

// install is one server with its databases and Redis; start gives it a new process.
type install struct {
	t      *testing.T
	cfg    *config.Config
	redis  asynq.RedisClientOpt
	rdb    *goredis.Client
	dbs    map[string]*database.DB
	src    *enginetest.Source
	hashes map[string]string
}

type process struct {
	*install
	h         http.Handler
	srv       *httptest.Server
	agents    *agentregistry.Registry
	ws        *engine.Workspaces
	mux       *asynq.ServeMux
	client    *asynq.Client
	inspector *asynq.Inspector
}

func workspace(id, address string, state engine.WorkspaceState) engine.Workspace {
	return engine.Workspace{ID: id, Address: address, State: state, DatabaseURL: "postgresql://u:p@127.0.0.1:1/" + id}
}

func newInstall(t *testing.T) *install {
	t.Helper()
	for k, v := range map[string]string{"ENV_FILE": "/nonexistent", "DATABASE_URL": pgtest.URL(t), "JWT_SECRET": "router-test-secret-0123456789abcdef",
		"AI_ENCRYPTION_KEY": "router-test-encryption-key-0123456", "APP_ENV": "development", "AUTH_RATE_LIMIT_MAX": "10000", "RATE_LIMIT_MAX": "10000",
		"MAX_LOGIN_ATTEMPTS": "3", "CORS_ORIGIN": "https://" + proxyName + ",http://" + lanName, "TRUST_PROXY": "false",
		"PATCHMON_SSH_KNOWN_HOSTS": filepath.Join(t.TempDir(), "known_hosts")} {
		t.Setenv(k, v)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	mr := miniredis.RunT(t)
	in := &install{t: t, cfg: cfg, redis: asynq.RedisClientOpt{Addr: mr.Addr()}, rdb: goredis.NewClient(&goredis.Options{Addr: mr.Addr()}),
		dbs: map[string]*database.DB{}, hashes: map[string]string{},
		src: enginetest.NewSource(workspace("a", acme, engine.WorkspaceActive), workspace("b", beta, engine.WorkspaceActive))}
	t.Cleanup(func() { _ = in.rdb.Close() })
	for _, address := range []string{"", acme, beta} {
		in.dbs[address] = pgtest.OpenEmpty(t)
		in.exec(address, `INSERT INTO install_state (id, setup_completed_at) VALUES (1, NOW())`)
		for _, name := range []string{"admin", "locked"} {
			in.exec(address, `INSERT INTO users (id, username, email, first_name, role, is_active, updated_at, password_hash) VALUES ($1, $2, $3, $4, 'superadmin', true, NOW(), $5)`,
				"id-"+name, name, name+"@example.test", "of "+address, in.hash(password(address)))
		}
		for id, api := range map[string]string{hostOne: "api-1", hostTwo: "api-2"} {
			in.exec(address, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, last_update, api_id, api_key, compliance_enabled, compliance_openscap_enabled, status)
				VALUES ($1, $2, 'linux', '1', NOW(), NOW(), $2, $3, true, true, 'active')`, id, api, apiKey(address, api))
		}
	}
	return in
}

func password(address string) string { return "Workspace-Pass-9!" + address }
func apiKey(address, apiID string) string {
	return "key/" + address + "/" + apiID
}

func (in *install) hash(p string) string {
	if in.hashes[p] == "" {
		in.hashes[p] = bcryptHash(in.t, p, 4)
	}
	return in.hashes[p]
}

func (in *install) exec(address, sql string, args ...any) {
	in.t.Helper()
	if _, err := in.dbs[address].Exec(context.Background(), sql, args...); err != nil {
		in.t.Fatalf("%q %s: %v", address, sql, err)
	}
}

func (in *install) count(address, from string) (n int) {
	in.t.Helper()
	if err := in.dbs[address].RawQueryRow(context.Background(), `SELECT COUNT(*) FROM `+from).Scan(&n); err != nil {
		in.t.Fatalf("%q %s: %v", address, from, err)
	}
	return n
}

// counts is count in main, acme and beta.
func (in *install) counts(from string) [3]int {
	in.t.Helper()
	return [3]int{in.count("", from), in.count(acme, from), in.count(beta, from)}
}

func (in *install) start(workspaces bool) *process {
	in.t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	p := &process{install: in, agents: agentregistry.New(), client: asynq.NewClient(in.redis), inspector: asynq.NewInspector(in.redis)}
	in.t.Cleanup(func() { _ = p.client.Close(); _ = p.inspector.Close() })
	var pools *hostctx.PoolCache
	var redisCache *hostctx.RedisCache
	if workspaces {
		p.ws = enginetest.Workspaces(in.t, in.src, in.dbs)
		p.ws.CountWith(func(context.Context, string, bool) (license.Usage, error) { return license.Usage{}, nil })
		pools, redisCache = p.ws.Pools(), hostctx.NewRedisCache(nil, in.rdb, 0, log)
	}
	emit := notifications.NewEmitter(p.client, in.rdb, log)
	p.h = server.NewRouter(context.Background(), in.cfg, in.dbs[""], in.rdb, p.agents, p.client, p.inspector, nil, pools, redisCache, emit, log, nil, nil)
	p.mux = queue.Mux(queue.MuxOpts{Registry: p.agents, DB: in.dbs[""], RDB: in.rdb, RedisCache: redisCache, PoolCache: pools, QueueClient: p.client, Log: log, Emit: emit})
	p.srv = httptest.NewServer(p.h)
	in.t.Cleanup(p.srv.Close)
	return p
}

// via is how a request reaches the server: the proxy's header, or only the name in Host.
type via struct{ forwarded, host string }

var (
	byProxy = via{forwarded: proxyName, host: "patchmon:3000"}
	byLAN   = via{host: lanName}
	inAcme  = via{forwarded: acme, host: "patchmon:3000"}
	inBeta  = via{forwarded: beta, host: "patchmon:3000"}
)

func addressOf(v via) string {
	switch v {
	case inAcme:
		return acme
	case inBeta:
		return beta
	}
	return ""
}

func (p *process) send(v via, method, path, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = v.host
	if v.forwarded != "" {
		req.Header.Set("X-Forwarded-Host", v.forwarded)
		req.Header.Set("X-Forwarded-Proto", "https")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	p.h.ServeHTTP(rec, req)
	return rec
}

func (p *process) signIn(v via, name, pass string) (token string, code int) {
	body, _ := json.Marshal(map[string]string{"username": name, "password": pass})
	rec := p.send(v, http.MethodPost, "/api/v1/auth/login", "", string(body))
	var out struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out.Token, rec.Code
}

func (p *process) token(v via) string {
	p.t.Helper()
	token, code := p.signIn(v, "admin", password(addressOf(v)))
	if token == "" {
		p.t.Fatalf("sign in at %+v: %d", v, code)
	}
	return token
}

type agent struct {
	conn *websocket.Conn
	mu   sync.Mutex
	got  []string
	gone chan struct{}
}

func (a *agent) messages() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.got)
}

func (p *process) dial(v via, apiID, key string) (*agent, int) {
	return p.socket(v, "/api/v1/agents/ws", http.Header{"X-Api-Id": {apiID}, "X-Api-Key": {key}})
}

func (p *process) terminal(v via, token, hostID string) *agent {
	p.t.Helper()
	rec := p.send(v, http.MethodPost, "/api/v1/auth/ssh-ticket", token, `{"hostId":"`+hostID+`"}`)
	c, code := p.socket(v, "/api/v1/ssh-terminal/"+hostID+"?ticket="+jsonField(p.t, rec, "ticket"), http.Header{})
	if c == nil {
		p.t.Fatalf("terminal at %+v: %d", v, code)
	}
	return c
}

func (p *process) socket(v via, path string, h http.Header) (*agent, int) {
	h.Set("Host", v.host)
	if v.forwarded != "" {
		h.Set("X-Forwarded-Host", v.forwarded)
	}
	conn, res, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(p.srv.URL, "http")+path, h)
	if err != nil {
		if res == nil {
			return nil, 0
		}
		return nil, res.StatusCode
	}
	a := &agent{conn: conn, gone: make(chan struct{})}
	p.t.Cleanup(func() { _ = conn.Close() })
	go func() {
		defer close(a.gone)
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var m struct {
				Type string `json:"type"`
			}
			_ = json.Unmarshal(data, &m)
			a.mu.Lock()
			a.got = append(a.got, m.Type)
			a.mu.Unlock()
		}
	}()
	return a, http.StatusSwitchingProtocols
}

func (p *process) connect(v via, apiID string) *agent {
	p.t.Helper()
	a, code := p.dial(v, apiID, apiKey(addressOf(v), apiID))
	if a == nil {
		p.t.Fatalf("agent %s at %+v: %d", apiID, v, code)
	}
	return a
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("never happened: %s", what)
}

func (p *process) connected(v via, token string) int {
	p.t.Helper()
	rec := p.send(v, http.MethodGet, "/api/v1/ws/status/summary", token, "")
	var out map[string]int
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		p.t.Fatalf("connected agents at %+v: %d %s", v, rec.Code, rec.Body)
	}
	return out["connected"]
}

// work starts real queue workers; it stops with the test.
func (p *process) work() {
	p.t.Helper()
	srv := queue.NewWorkers(p.redis)
	if err := srv.Start(p.mux); err != nil {
		p.t.Fatal(err)
	}
	p.t.Cleanup(srv.Shutdown)
}

// reports counts the report jobs that main, acme and beta ran, and statistics the snapshots they took.
func (in *install) reports() [3]int    { return in.counts(`job_history WHERE job_name = 'report_now'`) }
func (in *install) statistics() [3]int { return in.counts("system_statistics") }

func (p *process) enqueue(task *asynq.Task, err error) {
	p.t.Helper()
	if err == nil {
		_, err = p.client.Enqueue(task)
	}
	if err != nil {
		p.t.Fatal(err)
	}
}

func (p *process) ok(rec *httptest.ResponseRecorder, what string) {
	p.t.Helper()
	if rec.Code != http.StatusOK {
		p.t.Fatalf("%s: %d %s", what, rec.Code, rec.Body)
	}
}

func fetchReport(id string) string { return "/api/v1/hosts/" + id + "/fetch-report" }

func TestSwitchingWorkspacesOnForARunningInstall(t *testing.T) {
	in := newInstall(t)
	old := in.start(false)

	session := old.token(byProxy)
	lanSession := old.token(byLAN)
	locked := false
	for range 5 {
		if _, code := old.signIn(byProxy, "locked", "wrong"); code == http.StatusTooManyRequests {
			locked = true
		}
	}
	if _, code := old.signIn(byProxy, "locked", password("")); !locked || code != http.StatusTooManyRequests {
		t.Fatalf("the account must be locked before the switch: %v %d", locked, code)
	}
	old.connect(byProxy, "api-1")
	old.connect(byLAN, "api-2")
	eventually(t, "two agents before the switch", func() bool { return old.connected(byProxy, session) == 2 })

	const reports, compliance, statistics = queue.QueueAgentCommands, queue.QueueCompliance, queue.QueueSystemStatistics
	old.ok(old.send(byProxy, http.MethodPost, fetchReport(hostOne), session, ""), "a job through the proxy")
	old.ok(old.send(via{forwarded: lanName, host: "patchmon:3000"}, http.MethodPost, fetchReport(hostTwo), session, ""), "a job with a LAN address")
	old.ok(old.send(byLAN, http.MethodPost, fetchReport(hostTwo), lanSession, ""), "a job without a host")
	old.ok(old.send(byProxy, http.MethodPost, "/api/v1/compliance/trigger/"+hostOne, session, `{"profile_type":"openscap"}`), "a scan through the proxy")
	old.enqueue(asynq.NewTask(queue.TypeSystemStatistics, nil, asynq.Queue(statistics)), nil)
	hosts := map[string]int{}
	pending, err := old.inspector.ListPendingTasks(reports)
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range pending {
		var p struct{ Host string }
		if err := json.Unmarshal(task.Payload, &p); err != nil {
			t.Fatal(err)
		}
		hosts[p.Host]++
	}
	if want := map[string]int{proxyName: 1, lanName: 1, "": 1}; !maps.Equal(hosts, want) {
		t.Fatalf("jobs queued before the switch name %v, want %v", hosts, want)
	}
	keys := in.rdb.Keys(context.Background(), "login:lockout:*").Val()
	if len(keys) == 0 {
		t.Fatal("no lockout key")
	}
	old.srv.CloseClientConnections()
	old.srv.Close()

	now := in.start(true)
	for name, v := range map[string]via{"proxy": byProxy, "LAN": byLAN} {
		for which, token := range map[string]string{"proxy": session, "LAN": lanSession} {
			if rec := now.send(v, http.MethodGet, "/api/v1/auth/profile", token, ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"of "`) {
				t.Errorf("%s session at the %s name: %d %s", which, name, rec.Code, rec.Body)
			}
		}
		if _, code := now.signIn(v, "locked", password("")); code != http.StatusTooManyRequests {
			t.Errorf("the locked account at the %s name: %d", name, code)
		}
	}
	if got := in.rdb.Keys(context.Background(), "*login:lockout:*").Val(); !slices.Equal(got, keys) {
		t.Errorf("lockout keys %v, before the switch %v", got, keys)
	}
	if rec := now.send(inAcme, http.MethodGet, "/api/v1/auth/profile", session, ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("main's session in a workspace: %d", rec.Code)
	}
	if _, code := now.signIn(inAcme, "locked", password(acme)); code != http.StatusOK {
		t.Errorf("main's lock must not reach a workspace: %d", code)
	}

	var body struct {
		ActiveScans []struct {
			HostID string `json:"hostId"`
			Status string `json:"status"`
		} `json:"activeScans"`
	}
	rec := now.send(byLAN, http.MethodGet, "/api/v1/compliance/scans/active", session, "")
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.ActiveScans) != 1 || body.ActiveScans[0].HostID != hostOne {
		t.Errorf("the scan queued before the switch: %d %s", rec.Code, rec.Body)
	}

	one, two := now.connect(byProxy, "api-1"), now.connect(byLAN, "api-2")
	acmeSession := now.token(inAcme)
	eventually(t, "both agents are main's", func() bool { return now.connected(byProxy, session) == 2 })
	if n := now.connected(inAcme, acmeSession); n != 0 {
		t.Errorf("a workspace sees %d of main's agents", n)
	}
	now.work()
	eventually(t, "every report job queued before the switch ran on main", func() bool { return in.reports() == [3]int{3, 0, 0} })
	eventually(t, "the agents got the scan and their reports", func() bool {
		return slices.Contains(one.messages(), "report_now") && slices.Contains(one.messages(), "compliance_scan") && slices.Contains(two.messages(), "report_now")
	})
	eventually(t, "the scheduled job ran once per database", func() bool { return in.statistics() == [3]int{1, 1, 1} })
	for _, q := range []string{reports, compliance} {
		if archived, err := now.inspector.ListArchivedTasks(q); err != nil || len(archived) != 0 {
			t.Errorf("%s: dropped jobs %d, %v", q, len(archived), err)
		}
	}
}

// inOrder sorts every list of v, because some pages build theirs from a map.
func inOrder(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for k := range v {
			v[k] = inOrder(v[k])
		}
	case []any:
		for i := range v {
			v[i] = inOrder(v[i])
		}
		slices.SortFunc(v, func(a, b any) int { return strings.Compare(fmt.Sprint(a), fmt.Sprint(b)) })
	}
	return v
}

// Every page main can read answers the same with workspaces as without, but for one key that turns their pages on.
func TestMainAnswersAsAPlainInstall(t *testing.T) {
	const entitlements, onlyOnMain = "/api/v1/license/entitlements", "own_workspaces"
	in := newInstall(t)
	type answer struct{ body, shape string }
	answers := func(p *process, token string) map[string]answer {
		out := map[string]answer{}
		err := chi.Walk(p.h.(chi.Routes), func(method, pattern string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
			path := strings.NewReplacer("{hostId}", hostOne, "{hostID}", hostOne, "{id}", hostOne, "{apiId}", "api-1").Replace(pattern)
			if method != http.MethodGet || strings.ContainsAny(path, "{*") || strings.HasSuffix(path, "/ws") || strings.HasSuffix(path, "/stream") {
				return nil
			}
			rec := p.send(byProxy, method, path, token, "")
			body, shape := rec.Body.String(), ""
			var v any
			if json.Unmarshal(rec.Body.Bytes(), &v) == nil {
				if m, ok := v.(map[string]any); ok && pattern == entitlements {
					told, there := m[onlyOnMain]
					if there != (p.ws != nil) || (there && told != true) {
						t.Errorf("%s: with workspaces %v, %s is %v", pattern, p.ws != nil, onlyOnMain, told)
					}
					delete(m, onlyOnMain)
				}
				b, _ := json.Marshal(inOrder(v))
				body = string(b)
				if m, ok := v.(map[string]any); ok {
					shape = fmt.Sprint(slices.Sorted(maps.Keys(m)))
				}
			}
			out[pattern] = answer{fmt.Sprintf("%d %s", rec.Code, scrub(body)), fmt.Sprintf("%d %s", rec.Code, shape)}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	plain := in.start(false)
	token := plain.token(byProxy)
	answers(plain, token)
	first, before := answers(plain, token), answers(plain, token)
	after := answers(in.start(true), token)
	if _, ok := before[entitlements]; !ok {
		t.Errorf("%s was not asked", entitlements)
	}
	if len(before) < 150 || len(after) != len(before) {
		t.Errorf("%d pages before, %d after", len(before), len(after))
	}
	var random []string
	for pattern, want := range before {
		got := after[pattern]
		if first[pattern].body != want.body {
			random = append(random, pattern)
			if got.shape != want.shape {
				t.Errorf("%s: plain %s, main %s", pattern, want.shape, got.shape)
			}
			continue
		}
		if got.body != want.body {
			t.Errorf("%s\n plain %.300s\n main  %.300s", pattern, want.body, got.body)
		}
	}
	if len(random) > 1 {
		t.Errorf("pages that differ from one request to the next, compared only by their fields: %v", random)
	}
}

func TestTwoWorkspacesAndMainDoNotCross(t *testing.T) {
	in := newInstall(t)
	p := in.start(true)
	contexts := []via{byProxy, inAcme, inBeta}
	tokens := map[via]string{}
	for _, v := range contexts {
		tokens[v] = p.token(v)
	}
	var wg sync.WaitGroup
	const rounds = 4
	for _, v := range contexts {
		for range rounds {
			wg.Go(func() {
				token := tokens[v]
				rec := p.send(v, http.MethodGet, "/api/v1/auth/profile", token, "")
				if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), fmt.Sprintf("%q", "of "+addressOf(v))) {
					t.Errorf("%q got another profile: %d %s", addressOf(v), rec.Code, rec.Body)
				}
				if rec := p.send(v, http.MethodPost, fetchReport(hostOne), token, ""); rec.Code != http.StatusOK {
					t.Errorf("%q job: %d %s", addressOf(v), rec.Code, rec.Body)
				}
				for _, other := range contexts {
					if other == v {
						continue
					}
					if rec := p.send(other, http.MethodGet, "/api/v1/auth/profile", token, ""); rec.Code != http.StatusUnauthorized {
						t.Errorf("session of %q in %q: %d", addressOf(v), addressOf(other), rec.Code)
					}
					if a, code := p.dial(other, "api-1", apiKey(addressOf(v), "api-1")); a != nil {
						t.Errorf("agent of %q in %q: %d", addressOf(v), addressOf(other), code)
					}
				}
			})
		}
	}
	wg.Wait()
	for _, v := range contexts {
		for _, other := range contexts {
			if _, code := p.signIn(other, "admin", password(addressOf(v))); (code == http.StatusOK) != (v == other) {
				t.Errorf("password of %q in %q: %d", addressOf(v), addressOf(other), code)
			}
		}
	}
	p.work()
	// A report that is still waiting is not queued twice, for each context on its own.
	eventually(t, "each context ran its own job", func() bool { return in.reports() == [3]int{1, 1, 1} })

	for _, victim := range []via{inAcme, byProxy} {
		for range 5 {
			p.signIn(victim, "locked", "wrong")
		}
		if _, code := p.signIn(victim, "locked", password(addressOf(victim))); code != http.StatusTooManyRequests {
			t.Errorf("%q: the account must be locked, got %d", addressOf(victim), code)
		}
		if _, code := p.signIn(inBeta, "locked", password(beta)); code != http.StatusOK {
			t.Errorf("a lock of %q reached another workspace: %d", addressOf(victim), code)
		}
		if victim == inAcme {
			if _, code := p.signIn(byProxy, "locked", password("")); code != http.StatusOK {
				t.Errorf("a workspace's lock reached main: %d", code)
			}
		}
	}

	namespace := func(key string) string {
		for _, address := range []string{acme, beta} {
			if rest, ok := strings.CutPrefix(key, "t:"+address+":"); ok {
				return address + " " + strings.SplitN(rest, ":", 2)[0]
			}
		}
		return "main " + strings.SplitN(key, ":", 2)[0]
	}
	spaces := map[string]bool{}
	for _, k := range in.rdb.Keys(context.Background(), "*").Val() {
		if !strings.HasPrefix(k, "asynq:") && !strings.HasPrefix(k, "agent:") {
			spaces[namespace(k)] = true
		}
		if strings.Contains(k, proxyName) {
			t.Errorf("main's key names its proxy: %s", k)
		}
	}
	if !spaces["main login"] || !spaces[acme+" login"] || !spaces[beta+" ratelimit"] || spaces["main t"] {
		t.Errorf("Redis keys %v", spaces)
	}
}

// Two contexts can hold one API ID only when a database was copied. The last agent to connect is the one that is served.
func TestOneAPIIDInThreeContexts(t *testing.T) {
	in := newInstall(t)
	p := in.start(true)
	tokens := map[via]string{byProxy: p.token(byProxy), inAcme: p.token(inAcme), inBeta: p.token(inBeta)}
	p.work()
	agents := map[via]*agent{}
	for i, last := range []via{byProxy, inAcme, inBeta, byLAN} {
		agents[last] = p.connect(last, "api-1")
		eventually(t, "the last agent is registered", func() bool { return p.agents.Get("api-1").Scope == addressOf(last) })
		before := map[via]int{}
		for v, a := range agents {
			before[v] = len(a.messages())
		}
		for v, token := range tokens {
			want := 0
			if addressOf(v) == addressOf(last) {
				want = 1
			}
			if n := p.connected(v, token); n != want {
				t.Errorf("%q sees %d agents while %q holds the ID", addressOf(v), n, addressOf(last))
			}
			p.ok(p.send(v, http.MethodPost, fetchReport(hostOne), token, ""), "job")
		}
		eventually(t, "every context ran its job", func() bool { return in.reports() == [3]int{i + 1, i + 1, i + 1} })
		eventually(t, "the next jobs are no duplicates of these", func() bool {
			active, err := p.inspector.ListActiveTasks(queue.QueueAgentCommands)
			return err == nil && len(active) == 0
		})
		eventually(t, "the last agent got its report", func() bool { return len(agents[last].messages()) > before[last] })
		for v, a := range agents {
			want := before[v]
			if v == last {
				want++
			}
			if got := len(a.messages()); got != want {
				t.Errorf("the agent of %q got %d commands while %q holds the ID", addressOf(v), got-before[v], addressOf(last))
			}
		}
		eventually(t, "the queue let go of the jobs", func() bool {
			info, err := p.inspector.GetQueueInfo(queue.QueueAgentCommands)
			return err == nil && info.Size == 0
		})
	}
}

func TestAStoppedWorkspaceIsCutOffAndItsJobsNeverRunOnMain(t *testing.T) {
	in := newInstall(t)
	in.exec(beta, `UPDATE hosts SET api_id = 'api-3', api_key = $2 WHERE id = $1`, hostTwo, apiKey(beta, "api-3"))
	p := in.start(true)
	mainToken, acmeToken, betaToken := p.token(byProxy), p.token(inAcme), p.token(inBeta)
	mainAgent, acmeAgent, betaAgent := p.connect(byProxy, "api-1"), p.connect(inAcme, "api-2"), p.connect(inBeta, "api-3")
	eventually(t, "every agent is registered", func() bool {
		return p.connected(byProxy, mainToken) == 1 && p.connected(inAcme, acmeToken) == 1 && p.connected(inBeta, betaToken) == 1
	})
	queueForAcme := func(delay time.Duration) {
		p.enqueue(queue.NewReportNowTask("api-2", acme))
		p.enqueue(queue.NewReportNowTask("api-1", "ACME.example.test:443"))
		p.enqueue(queue.NewSystemStatisticsTask(acme))
		later, err := queue.NewReportNowTask("api-1", acme)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.client.Enqueue(later, asynq.ProcessIn(delay)); err != nil {
			t.Fatal(err)
		}
	}
	set := func(rows ...engine.Workspace) {
		t.Helper()
		in.src.Set(append(rows, workspace("b", beta, engine.WorkspaceActive))...)
		if err := p.ws.Reload(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	refused := func(state string) {
		t.Helper()
		var archived []*asynq.TaskInfo
		eventually(t, "four jobs are refused while the workspace is "+state, func() bool {
			archived = nil
			for _, q := range []string{queue.QueueAgentCommands, queue.QueueSystemStatistics} {
				if tasks, err := p.inspector.ListArchivedTasks(q); err == nil {
					archived = append(archived, tasks...)
				}
			}
			return len(archived) == 4
		})
		for _, a := range archived {
			if !strings.Contains(a.LastErr, engine.ErrWorkspaceNotServed.Error()) {
				t.Errorf("%s: %s", state, a.LastErr)
			}
			if err := p.inspector.DeleteTask(a.Queue, a.ID); err != nil {
				t.Fatal(err)
			}
		}
		if ran, snapshots := in.reports(), in.statistics(); ran != [3]int{} || snapshots != [3]int{} {
			t.Errorf("%s: jobs of the workspace ran: %v %v", state, ran, snapshots)
		}
	}

	acmeTerminal, betaTerminal := p.terminal(inAcme, acmeToken, hostOne), p.terminal(inBeta, betaToken, hostOne)
	queueForAcme(0)
	set(workspace("a", acme, engine.WorkspaceSuspended))
	p.work()
	for name, c := range map[string]*agent{"agent": acmeAgent, "terminal": acmeTerminal} {
		select {
		case <-c.gone:
		case <-time.After(10 * time.Second):
			t.Fatalf("the %s of a suspended workspace stays connected", name)
		}
	}
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"page":           p.send(inAcme, http.MethodGet, "/api/v1/settings/login-settings", "", ""),
		"session":        p.send(inAcme, http.MethodGet, "/api/v1/auth/profile", acmeToken, ""),
		"without header": p.send(via{host: acme}, http.MethodGet, "/api/v1/settings/login-settings", "", ""),
	} {
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s of a suspended workspace: %d", name, rec.Code)
		}
	}
	if _, code := p.dial(inAcme, "api-2", apiKey(acme, "api-2")); code != http.StatusServiceUnavailable {
		t.Errorf("agent of a suspended workspace: %d", code)
	}
	refused("suspended")

	queueForAcme(time.Second)
	set(workspace("a", acme, engine.WorkspaceDeleted))
	refused("deleted")

	set(workspace("a", acme, engine.WorkspaceReleased))
	queueForAcme(0)
	refused("released")
	if a, code := p.dial(inAcme, "api-2", apiKey(acme, "api-2")); a != nil {
		t.Errorf("an agent of the deleted workspace got into main: %d", code)
	}
	if rec := p.send(inAcme, http.MethodGet, "/api/v1/auth/profile", acmeToken, ""); rec.Code == http.StatusOK {
		t.Errorf("a session of the deleted workspace got into main")
	}

	for name, a := range map[string]*agent{"main's agent": mainAgent, "the other workspace's agent": betaAgent, "the other workspace's terminal": betaTerminal} {
		select {
		case <-a.gone:
			t.Errorf("%s was cut off", name)
		default:
		}
		if got := a.messages(); len(got) != 0 {
			t.Errorf("%s got %v", name, got)
		}
	}
	p.ok(p.send(byProxy, http.MethodPost, fetchReport(hostOne), mainToken, ""), "main goes on")
	p.ok(p.send(inBeta, http.MethodPost, fetchReport(hostTwo), betaToken, ""), "the other workspace goes on")
	eventually(t, "main and the other workspace go on", func() bool {
		return len(mainAgent.messages()) == 1 && len(betaAgent.messages()) == 1 && in.reports() == [3]int{1, 0, 1}
	})

	set(workspace("a", acme, engine.WorkspaceReleased), workspace("c", acme, engine.WorkspaceActive))
	if _, code := p.signIn(inAcme, "admin", password(acme)); code != http.StatusOK {
		t.Errorf("a new workspace on a released address: %d", code)
	}
}

func (p *process) setUp(v via, name string) int {
	body, _ := json.Marshal(map[string]string{"firstName": "Ana", "lastName": "Ruiz", "username": name, "email": name + "@example.test", "password": "First-Admin-Pass-9!"})
	return p.send(v, http.MethodPost, "/api/v1/auth/setup-admin", "", string(body)).Code
}

func TestMainsFirstSetUpStaysOpenWithWorkspaces(t *testing.T) {
	in := newInstall(t)
	p := in.start(true)
	for name, v := range map[string]via{"proxy": byProxy, "LAN": byLAN} {
		in.exec("", `DELETE FROM users`)
		in.exec("", `DELETE FROM install_state`)
		if code := p.setUp(v, "first"); code >= 300 {
			t.Errorf("first set-up at the %s name: %d", name, code)
		}
		if code := p.setUp(v, "second"); code != http.StatusBadRequest {
			t.Errorf("second set-up at the %s name: %d", name, code)
		}
		if got := in.counts("users"); got != [3]int{1, 2, 2} {
			t.Errorf("%s: users %v", name, got)
		}
	}
}

func TestAWorkspaceWithoutAnAdministratorAnswersNobody(t *testing.T) {
	in := newInstall(t)
	in.exec(acme, `DELETE FROM users`)
	in.exec(acme, `DELETE FROM install_state`)
	in.exec(acme, `UPDATE settings SET signup_enabled = true`)
	p := in.start(true)
	routes := map[[2]string]bool{{http.MethodGet, "/login"}: true}
	if err := chi.Walk(p.h.(chi.Routes), func(method, pattern string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		routes[[2]string{method, pattern}] = true
		return nil
	}); err != nil || len(routes) < 300 {
		t.Fatalf("%d routes, %v", len(routes), err)
	}
	for _, state := range []engine.WorkspaceState{engine.WorkspaceActive, engine.WorkspaceSuspended, engine.WorkspaceDeleted, "creating"} {
		in.src.Set(workspace("a", acme, state), workspace("b", beta, engine.WorkspaceActive))
		if err := p.ws.Reload(context.Background()); err != nil {
			t.Fatal(err)
		}
		for _, v := range []via{inAcme, {host: acme}} {
			if code := p.setUp(v, "intruder"); code != http.StatusServiceUnavailable {
				t.Errorf("%s: set-up answers %d", state, code)
			}
			for route := range routes {
				if rec := p.send(v, route[0], route[1], "", `{"username":"intruder","email":"i@example.test","password":"First-Admin-Pass-9!"}`); rec.Code != http.StatusServiceUnavailable {
					t.Errorf("%s: %s %s answers %d", state, route[0], route[1], rec.Code)
				}
			}
		}
	}
	if got := in.count(acme, "users") + in.count(acme, "install_state"); got != 0 {
		t.Errorf("somebody was created: %d", got)
	}
	if code := p.setUp(byProxy, "intruder"); code != http.StatusBadRequest {
		t.Errorf("main is set up already: %d", code)
	}

	hash := in.hash(password(acme))
	if err := store.NewUsersStore(in.dbs[acme]).CreateFirstAdmin(context.Background(), &models.User{ID: "first", Username: "admin", Email: "first@example.test", Role: "superadmin", IsActive: true, PasswordHash: &hash}, store.AuditEntry{Event: "setup"}); err != nil {
		t.Fatal(err)
	}
	in.src.Set(workspace("a", acme, engine.WorkspaceActive), workspace("b", beta, engine.WorkspaceActive))
	if err := p.ws.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, code := p.signIn(inAcme, "admin", password(acme)); code != http.StatusOK {
		t.Errorf("the administrator signs in: %d", code)
	}
	if code := p.setUp(inAcme, "intruder"); code != http.StatusBadRequest {
		t.Errorf("a second set-up: %d", code)
	}
}

func TestAWorkspaceKeepsItsOwnOrigin(t *testing.T) {
	in := newInstall(t)
	p := in.start(true)
	origin := func(v via, from string) (int, string) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/settings/login-settings", nil)
		req.Host = v.host
		req.Header.Set("X-Forwarded-Proto", "https")
		if v.forwarded != "" {
			req.Header.Set("X-Forwarded-Host", v.forwarded)
		}
		req.Header.Set("Origin", from)
		rec := httptest.NewRecorder()
		p.h.ServeHTTP(rec, req)
		return rec.Code, rec.Header().Get("Access-Control-Allow-Origin")
	}
	for _, tc := range []struct {
		name  string
		v     via
		from  string
		code  int
		allow string
	}{
		{"main", byProxy, "https://" + proxyName, 200, "https://" + proxyName},
		{"main, a workspace's page", byProxy, "https://" + acme, 200, ""},
		{"workspace", inAcme, "https://" + acme, 200, "https://" + acme},
		{"workspace, main's page", inAcme, "https://" + proxyName, 200, ""},
		{"workspace, another one's page", inAcme, "https://" + beta, 200, ""},
		{"workspace without the header", via{host: acme}, "https://" + acme, 200, "https://" + acme},
		{"workspace on another port", via{forwarded: acme + ":8443", host: "patchmon:3000"}, "https://" + acme + ":8443", 200, "https://" + acme + ":8443"},
		{"a name CORS_ORIGIN does not list, as on a plain install", via{forwarded: "other.example.test"}, "https://other.example.test", 403, "https://other.example.test"},
	} {
		if code, allow := origin(tc.v, tc.from); code != tc.code || allow != tc.allow {
			t.Errorf("%s: %d %q", tc.name, code, allow)
		}
	}
}

// everybody is a client user of one client, and sees that client's hosts through the database db.
type everybody struct {
	clientscope.Hook
	db *database.DB
}

func (everybody) Licensed(context.Context) bool { return true }
func (everybody) Lookup(_ context.Context, _ *database.DB, userID string) (*clientscope.Scope, error) {
	return &clientscope.Scope{ClientID: "c", Role: "superadmin", UserID: userID}, nil
}
func (everybody) BelongsToClient(context.Context, clientscope.QueryRow, string) (bool, error) {
	return true, nil
}
func (everybody) HasClients(context.Context, clientscope.QueryRow) (bool, error) { return true, nil }
func (everybody) Enter(context.Context, *database.DB) (func(), error)            { return func() {}, nil }
func (everybody) Access(string, string) clientscope.Access                       { return clientscope.ClientPool }
func (e everybody) ClientDB(context.Context, *database.DB) (*database.DB, error) { return e.db, nil }

func TestMainReadsItsLicenceWithItsOwnConnection(t *testing.T) {
	in := newInstall(t)
	if _, err := in.dbs[acme].Exec(context.Background(), `ALTER TABLE install_identity DISABLE TRIGGER USER; UPDATE install_identity SET install_id = gen_random_uuid()`); err != nil {
		t.Fatal(err)
	}
	installed := clientscope.Installed()
	clientscope.Install(everybody{db: in.dbs[acme]})
	t.Cleanup(func() { clientscope.Install(installed) })
	p := in.start(true)
	var own, asked string
	if err := in.dbs[""].RawQueryRow(context.Background(), `SELECT install_id::text FROM install_identity`).Scan(&own); err != nil {
		t.Fatal(err)
	}
	rec := p.send(byProxy, http.MethodGet, "/api/v1/license/request-file", p.token(byProxy), "")
	if asked = jsonField(t, rec, "install_id"); asked != own {
		t.Errorf("a client user's request reads the licence of install %s, main is %s", asked, own)
	}
}

func TestWhatTheRouterLeavesOutAndPassesOn(t *testing.T) {
	const secret = "reload-secret-0123456789"
	t.Setenv("REGISTRY_RELOAD_SECRET", secret)
	in := newInstall(t)
	var deps *server.ModuleDeps
	server.RegisterModuleRoutes(server.ModuleRoutes{User: func(_ chi.Router, d server.ModuleDeps) { deps = &d }})
	reload := func(p *process) int {
		req := httptest.NewRequest(http.MethodPost, "/internal/reload-tenant?host="+acme, nil)
		req.Host = lanName
		req.Header.Set("X-Registry-Reload-Secret", secret)
		rec := httptest.NewRecorder()
		p.h.ServeHTTP(rec, req)
		return rec.Code
	}
	if p := in.start(false); deps.Workspaces != nil || reload(p) == http.StatusOK {
		t.Errorf("plain: list %v, reload route %d", deps.Workspaces != nil, reload(p))
	}
	if p := in.start(true); deps.Workspaces != p.ws || deps.MultiContext || reload(p) == http.StatusOK {
		t.Errorf("with workspaces: list %v, a registry %v, reload route %d", deps.Workspaces == p.ws, deps.MultiContext, reload(p))
	}
}

func TestAResumedWorkspaceStartsWithoutOldSettings(t *testing.T) {
	in := newInstall(t)
	t.Setenv("MAX_LOGIN_ATTEMPTS", "")
	in.exec(acme, `UPDATE settings SET max_login_attempts = 3`)
	p := in.start(true)
	attempts := func() int {
		n := 0
		for ; n < 20; n++ {
			if _, code := p.signIn(inAcme, "nobody", "wrong"); code == http.StatusTooManyRequests {
				break
			}
		}
		in.rdb.FlushAll(context.Background())
		return n
	}
	first := attempts()
	in.exec(acme, `UPDATE settings SET max_login_attempts = 9`)
	if again := attempts(); again != first {
		t.Fatalf("the settings must still be cached: %d and %d", first, again)
	}
	for _, state := range []engine.WorkspaceState{engine.WorkspaceSuspended, engine.WorkspaceActive} {
		in.src.Set(workspace("a", acme, state), workspace("b", beta, engine.WorkspaceActive))
		if err := p.ws.Reload(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if now := attempts(); now <= first {
		t.Errorf("after a suspension the old settings still count: %d and %d", first, now)
	}
}

func TestLiveOutputEndsWithTheWorkspace(t *testing.T) {
	in := newInstall(t)
	const run = "33333333-3333-4333-8333-333333333333"
	for _, address := range []string{"", acme} {
		in.exec(address, `INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, shell_output, created_at, updated_at) VALUES ($1, $2, $1, 'patch_all', 'running', '', NOW(), NOW())`, run, hostOne)
	}
	p := in.start(true)
	open := func(v via, token string) *agent {
		t.Helper()
		c, code := p.socket(v, "/api/v1/patching/runs/"+run+"/stream", http.Header{"Authorization": {"Bearer " + token}})
		if c == nil {
			t.Fatalf("live output at %+v: %d", v, code)
		}
		return c
	}
	acmes, mains := open(inAcme, p.token(inAcme)), open(byProxy, p.token(byProxy))
	in.src.Set(workspace("a", acme, engine.WorkspaceSuspended), workspace("b", beta, engine.WorkspaceActive))
	if err := p.ws.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-acmes.gone:
	case <-time.After(3 * time.Second):
		t.Error("the live output is not closed at once when its workspace is suspended")
	}
	select {
	case <-mains.gone:
		t.Error("main's live output was closed")
	default:
	}
}
