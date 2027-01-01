package fleet

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	goredis "github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/netguard"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

const testPassword = "Fleet-test-password-1"

var (
	world    = newFakeNet()
	clock    atomic.Int64
	testUnit *module
	logs     lockedBuffer
	testLog  = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
)

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestMain(m *testing.M) {
	license.RegisterModule(Module, "MSP mode", "Manage many customers from one server")
	testUnit = &module{net: network{roots: world.roots, dial: world.dial},
		now: func() time.Time { return time.Now().UTC().Add(time.Duration(clock.Load())) }}
	testUnit.register(nil, false)
	workspace.Register()
	code := pgtest.Main(m)
	if code != 0 && testing.Verbose() {
		_, _ = os.Stderr.WriteString(logs.String())
	}
	os.Exit(code)
}

func advance(t *testing.T, d time.Duration) {
	t.Helper()
	clock.Add(int64(d))
	t.Cleanup(func() { clock.Add(-int64(d)) })
}

type fakeNet struct {
	mu    sync.Mutex
	addrs map[string]string
	dials atomic.Int64
	roots *x509.CertPool
	ca    *x509.Certificate
	caKey *ecdsa.PrivateKey
}

func newFakeNet() *fakeNet {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Fleet test CA"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IsCA: true, KeyUsage: x509.KeyUsageCertSign, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		panic(err)
	}
	ca, _ := x509.ParseCertificate(der)
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	return &fakeNet{addrs: map[string]string{}, roots: roots, ca: ca, caKey: key}
}

func (f *fakeNet) cert(names ...string) tls.Certificate {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: names[0]}, DNSNames: names,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, _ := x509.CreateCertificate(rand.Reader, tpl, f.ca, &key.PublicKey, f.caKey)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func (f *fakeNet) dial(ctx context.Context, network, address string) (net.Conn, error) {
	f.dials.Add(1)
	host, _, _ := net.SplitHostPort(address)
	f.mu.Lock()
	to, known := f.addrs[host]
	f.mu.Unlock()
	if !known {
		return netguard.Dialer(callTimeout).DialContext(ctx, network, address)
	}
	return (&net.Dialer{Timeout: callTimeout}).DialContext(ctx, network, to)
}

func (f *fakeNet) set(host, addr string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.addrs[host] = addr
}

// serveTLS makes h answer on https://host/ for the members in this process.
func serveTLS(t *testing.T, host string, h http.Handler, cert *tls.Certificate) {
	t.Helper()
	c := world.cert(host)
	if cert != nil {
		c = *cert
	}
	srv := httptest.NewUnstartedServer(h)
	srv.Config.ErrorLog = slog.NewLogLogger(slog.NewTextHandler(io.Discard, nil), slog.LevelError)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{c}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	world.set(host, srv.Listener.Addr().String())
}

type node struct {
	t         *testing.T
	host      string
	d         *database.DB
	h         http.Handler
	lic       *license.Service
	enc       *util.Encryption
	redis     *miniredis.Miniredis
	poolCache *hostctx.PoolCache
	token     string
	between   atomic.Pointer[func(w http.ResponseWriter, r *http.Request, next http.Handler)]
}

func (n *node) exec(sql string, args ...any) {
	n.t.Helper()
	if _, err := n.d.Exec(context.Background(), sql, args...); err != nil {
		n.t.Fatalf("%s: %v", sql, err)
	}
}

func (n *node) scan(sql string, args []any, into ...any) {
	n.t.Helper()
	if err := n.d.RawQueryRow(context.Background(), sql, args...).Scan(into...); err != nil {
		n.t.Fatalf("%s: %v", sql, err)
	}
}

func (n *node) count(sql string, args ...any) int {
	n.t.Helper()
	var c int
	n.scan(sql, args, &c)
	return c
}

func setInstallID(t *testing.T, d *database.DB, id string) {
	t.Helper()
	for _, sql := range []string{"ALTER TABLE install_identity DISABLE TRIGGER USER", "UPDATE install_identity SET install_id = '" + id + "'", "ALTER TABLE install_identity ENABLE TRIGGER USER"} {
		if _, err := d.Exec(context.Background(), sql); err != nil {
			t.Fatal(err)
		}
	}
}

func nodeEnv(t *testing.T, host string) *config.Config {
	t.Helper()
	t.Setenv("ENV_FILE", "/nonexistent")
	t.Setenv("DATABASE_URL", pgtest.URL(t))
	t.Setenv("JWT_SECRET", "fleet-test-secret-0123456789abcdef")
	t.Setenv("AI_ENCRYPTION_KEY", "fleet-test-key-"+uuid.NewString())
	t.Setenv("APP_ENV", "development")
	t.Setenv("CORS_ORIGIN", "http://example.com,https://"+host)
	t.Setenv("AUTH_RATE_LIMIT_MAX", "1000")
	t.Setenv("RATE_LIMIT_MAX", "100000")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

var licenceKeys = sync.OnceValues(func() (licfmt.Keyring, ed25519.PrivateKey) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	kr, err := licfmt.NewKeyring(
		licfmt.Key{Kid: "off-unit", Class: licfmt.ClassOffline, PublicKey: pub},
		licfmt.Key{Kid: "on-unit", Class: licfmt.ClassOnline, PublicKey: pub},
	)
	if err != nil {
		panic(err)
	}
	return kr, priv
})

func licenceFor(t *testing.T, ctx context.Context, lic *license.Service, customer string, modules ...string) {
	t.Helper()
	id, err := lic.InstallID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, priv := licenceKeys()
	now := time.Now().UTC().Truncate(time.Second)
	tok, err := licfmt.Sign("off-unit", &licfmt.Payload{Customer: customer, CustomerID: "cus_00000000000000000000000001", DocID: "ldoc_00000000000000000000000001",
		LicenceID: "lic_00000000000000000000000001", InstallID: id, Issued: now.Add(-time.Hour), NotBefore: now.Add(-time.Hour), Expires: now.Add(30 * 24 * time.Hour), TermEnd: now.Add(30 * 24 * time.Hour),
		GraceDays: 14, Mode: licfmt.ModeOffline, Modules: modules, Plan: "msp", V: licfmt.Version, OverLimit: licfmt.OverLimitWarn}, priv)
	if err != nil {
		t.Fatal(err)
	}
	if err := lic.Upload(ctx, "", tok); err != nil {
		t.Fatal(err)
	}
}

func emptyDatabase(t *testing.T, address string) *database.DB {
	t.Helper()
	d := pgtest.OpenEmpty(t)
	setInstallID(t, d, uuid.NewString())
	if _, err := d.Exec(context.Background(), `UPDATE settings SET server_url = $1`, address); err != nil {
		t.Fatal(err)
	}
	return d
}

// newNode starts a whole server on https://<name>.example.test with its own database, Redis, licence and encryption key.
func newNode(t *testing.T, name string, modules ...string) *node {
	t.Helper()
	return newNodeWith(t, name, license.Config{}, nil, modules...)
}

func newNodeWith(t *testing.T, name string, licCfg license.Config, licHTTP *http.Client, modules ...string) *node {
	t.Helper()
	host := name + "-" + uuid.NewString()[:8] + ".example.test"
	cfg := nodeEnv(t, host)
	n := &node{t: t, host: host, d: emptyDatabase(t, "https://"+host)}
	resolver := &hostctx.DBResolver{Default: n.d}
	kr, _ := licenceKeys()
	n.lic = license.NewService(store.NewLicenseStore(resolver), kr, nil, licCfg, testLog)
	if licHTTP != nil {
		enc, err := util.NewEncryption()
		if err != nil {
			t.Fatal(err)
		}
		n.lic.SetDeps(license.Deps{Enc: enc, HTTP: licHTTP})
	}
	if len(modules) > 0 {
		licenceFor(t, context.Background(), n.lic, "Example MSP", modules...)
	}
	n.start(cfg, nil)
	serveTLS(t, host, http.HandlerFunc(n.serve), nil)
	n.token = n.signIn("superadmin", nil)
	return n
}

func (n *node) start(cfg *config.Config, registry *hostctx.Registry) {
	n.t.Helper()
	enc, err := util.NewEncryption()
	if err != nil {
		n.t.Fatal(err)
	}
	n.enc = enc
	n.redis = miniredis.RunT(n.t)
	rdb := goredis.NewClient(&goredis.Options{Addr: n.redis.Addr()})
	n.t.Cleanup(func() { _ = rdb.Close() })
	spa := fstest.MapFS{"static/frontend/dist/index.html": {Data: []byte("<html>spa</html>")}}
	var redisCache *hostctx.RedisCache
	if registry != nil {
		redisCache = hostctx.NewRedisCache(registry, rdb, 0, testLog)
	}
	n.h = server.NewRouter(context.Background(), cfg, n.d, rdb, nil, nil, nil, registry, n.poolCache, redisCache, nil, testLog, spa, n.lic)
}

// serve stands in for the reverse proxy in front of the server.
func (n *node) serve(w http.ResponseWriter, r *http.Request) {
	r.Header.Set("X-Forwarded-Host", r.Host)
	if f := n.between.Load(); f != nil {
		(*f)(w, r, n.h)
		return
	}
	n.h.ServeHTTP(w, r)
}

func (n *node) intercept(f func(w http.ResponseWriter, r *http.Request, next http.Handler)) {
	n.between.Store(&f)
}

func (n *node) direct() { n.between.Store(nil) }

func (n *node) goDown() { world.set(n.host, "127.0.0.1:1") }

type reply struct {
	status int
	body   []byte
	json   map[string]any
	header http.Header
}

func (r reply) code() string {
	s, _ := r.json["code"].(string)
	return s
}

func (r reply) get(path string) any {
	var v any = r.json
	for p := range strings.SplitSeq(path, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[p]
	}
	return v
}

func (n *node) request(method, path, token string, body any, headers map[string]string) reply {
	n.t.Helper()
	var rd io.Reader = http.NoBody
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	default:
		j, err := json.Marshal(b)
		if err != nil {
			n.t.Fatal(err)
		}
		rd = bytes.NewReader(j)
	}
	req := httptest.NewRequest(method, "/api/v1"+path, rd)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	n.h.ServeHTTP(rec, req)
	out := reply{status: rec.Code, body: rec.Body.Bytes(), header: rec.Header()}
	_ = json.Unmarshal(out.body, &out.json)
	return out
}

func (n *node) api(method, path string, body any) reply {
	n.t.Helper()
	return n.request(method, path, n.token, body, nil)
}

func (n *node) must(status int, method, path string, body any) reply {
	n.t.Helper()
	out := n.api(method, path, body)
	if out.status != status {
		n.t.Fatalf("%s %s: %d %s, want %d", method, path, out.status, out.body, status)
	}
	return out
}

func (n *node) signIn(role string, headers map[string]string) string {
	n.t.Helper()
	return signInOn(n, n.d, role, headers)
}

func signInOn(n *node, d *database.DB, role string, headers map[string]string) string {
	n.t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(testPassword), bcrypt.MinCost)
	if err != nil {
		n.t.Fatal(err)
	}
	h := string(hash)
	u := &models.User{ID: uuid.NewString(), Username: "u" + uuid.NewString()[:10], Email: uuid.NewString()[:10] + "@example.com", Role: role, IsActive: true, PasswordHash: &h}
	if err := store.NewUsersStore(d).Create(context.Background(), u); err != nil {
		n.t.Fatal(err)
	}
	out := n.request("POST", "/auth/login", "", map[string]string{"username": u.Username, "password": testPassword}, headers)
	token, _ := out.json["token"].(string)
	if out.status != http.StatusOK || token == "" {
		n.t.Fatalf("sign in as %s: %d %s", role, out.status, out.body)
	}
	return token
}

func (n *node) addHosts(outdated, security int) {
	n.t.Helper()
	for i := range outdated {
		id := uuid.NewString()
		n.exec(`INSERT INTO hosts (id, machine_id, friendly_name, os_type, os_version, last_update, status, api_id, api_key, created_at, updated_at)
			VALUES ($1, $1, 'secret-host-name', 'linux', '1', NOW(), 'active', $1, $1, NOW(), NOW())`, id)
		pkg := uuid.NewString()
		n.exec(`INSERT INTO packages (id, name, created_at, updated_at) VALUES ($1, $1, NOW(), NOW())`, pkg)
		n.exec(`INSERT INTO host_packages (id, host_id, package_id, current_version, needs_update, is_security_update, last_checked) VALUES ($1, $2, $3, '1', true, $4, NOW())`,
			uuid.NewString(), id, pkg, i < security)
	}
}

func (n *node) options() queue.MuxOpts {
	return queue.MuxOpts{DB: n.d, PoolCache: n.poolCache, Enc: n.enc, Log: testLog}
}

// send runs the report job for one context as the queue would.
func (n *node) send(contextHost, envCode string) {
	n.t.Helper()
	payload, _ := json.Marshal(sendPayload{Host: contextHost})
	s := &sender{worker: testUnit.worker(n.options(), n.lic), envCode: envCode}
	if err := s.ProcessTask(context.Background(), asynq.NewTask(taskSend, payload)); err != nil {
		n.t.Fatalf("report job: %v", err)
	}
}

// report makes the next report due and sends it.
func (n *node) report() {
	n.t.Helper()
	n.exec(`UPDATE msp_fleet_homes SET next_at = '2000-01-01' WHERE next_at IS NOT NULL OR state = 'joined'`)
	n.send("", "")
}

func (n *node) current() db.MspFleetHome {
	n.t.Helper()
	row, err := n.d.Queries.GetCurrentFleetHome(context.Background())
	if err != nil {
		n.t.Fatalf("current fleet: %v", err)
	}
	return row
}

func (n *node) state() string {
	n.t.Helper()
	s, _ := n.must(200, "GET", "/fleet-membership", nil).json["state"].(string)
	return s
}

func (n *node) addClient(name string, confirmsItself bool) (id, code string) {
	n.t.Helper()
	out := n.must(201, "POST", "/fleet/clients", map[string]any{"name": name, "confirms_itself": confirmsItself})
	id, _ = out.get("client.id").(string)
	code, _ = out.json["code"].(string)
	return id, code
}

func (n *node) clientView(id string) reply {
	n.t.Helper()
	return n.must(200, "GET", "/fleet/clients/"+id, nil)
}

func (n *node) wantStatus(id, want string) reply {
	n.t.Helper()
	v := n.clientView(id)
	if got := v.get("client.status"); got != want {
		n.t.Fatalf("client status %v, want %s: %s", got, want, v.body)
	}
	return v
}

func (n *node) join(code string) reply {
	n.t.Helper()
	return n.api("POST", "/fleet-membership/join", map[string]any{"code": code, "licence_included": true})
}

func (n *node) mustJoin(code string) {
	n.t.Helper()
	if out := n.join(code); out.status != 200 || out.json["state"] != "joined" {
		n.t.Fatalf("join: %d %s", out.status, out.body)
	}
}

func (n *node) membershipID(clientID string) string {
	n.t.Helper()
	id, _ := n.clientView(clientID).get("client.member.membership_id").(string)
	return id
}

func (n *node) confirm(clientID string) {
	n.t.Helper()
	v := n.clientView(clientID)
	n.must(200, "POST", "/fleet/clients/"+clientID+"/confirm", map[string]any{"membership_id": v.get("client.member.membership_id"), "address": v.get("client.member.new_address")})
}

func (n *node) audits(event string) int {
	n.t.Helper()
	return n.count(`SELECT COUNT(*) FROM audit_logs WHERE event = $1`, event)
}

func (n *node) secretOf() string {
	n.t.Helper()
	row := n.current()
	install, err := n.lic.InstallID(context.Background())
	if err != nil {
		n.t.Fatal(err)
	}
	m := &member{enc: n.enc, install: install}
	token, ok := m.unseal(row.HomeHost, deref(row.TokenEnc))
	if !ok {
		n.t.Fatal("stored token cannot be read")
	}
	return token
}

// copyOf is a clone of n: same membership row, install ID and encryption key, running as a second server.
func copyOf(n *node) *node {
	n.t.Helper()
	d := emptyDatabase(n.t, "https://"+n.host)
	install, err := n.lic.InstallID(context.Background())
	if err != nil {
		n.t.Fatal(err)
	}
	setInstallID(n.t, d, install)
	row := n.current()
	if _, err := d.Exec(context.Background(), `INSERT INTO msp_fleet_homes (id, state, code_hash, home_host, token_enc, membership_id, joined_with, started_at, joined_at, report_number, report_id, next_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`, row.ID, row.State, row.CodeHash, row.HomeHost, row.TokenEnc, row.MembershipID, row.JoinedWith, row.StartedAt, row.JoinedAt,
		row.ReportNumber, row.ReportID, row.NextAt); err != nil {
		n.t.Fatal(err)
	}
	kr, _ := licenceKeys()
	return &node{t: n.t, host: n.host, d: d, enc: n.enc, lic: license.NewService(store.NewLicenseStore(d), kr, nil, license.Config{}, testLog)}
}

// loseAnswers lets the server handle a request and then drops the connection instead of answering.
func (n *node) loseAnswers(path string, times int) *atomic.Int64 {
	var seen atomic.Int64
	n.intercept(func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		if strings.HasSuffix(r.URL.Path, path) && seen.Add(1) <= int64(times) {
			next.ServeHTTP(httptest.NewRecorder(), r)
			panic(http.ErrAbortHandler)
		}
		next.ServeHTTP(w, r)
	})
	return &seen
}

type sharedServer struct {
	*node
	contexts []*contextNode
}

type contextNode struct {
	host  string
	d     *database.DB
	token string
}

func (c *contextNode) in() map[string]string { return map[string]string{"X-Forwarded-Host": c.host} }

// newSharedServer is one process that serves several contexts from a registry.
func newSharedServer(t *testing.T, contexts int, modules ...string) *sharedServer {
	t.Helper()
	cfg := nodeEnv(t, "shared.example.test")
	n := &node{t: t, d: emptyDatabase(t, "")}
	s := &sharedServer{node: n}
	var entries []*hostctx.Entry
	dbs := map[string]*database.DB{}
	for range contexts {
		host := "ctx-" + uuid.NewString()[:8] + ".example.test"
		c := &contextNode{host: host, d: emptyDatabase(t, "")}
		s.contexts = append(s.contexts, c)
		dbs[host] = c.d
		entries = append(entries, &hostctx.Entry{ID: host, Slug: host, Host: host, DatabaseURL: "postgresql://u:p@127.0.0.1:1/x"})
	}
	reg := hostctxtest.Registry(t, entries...)
	n.poolCache = hostctxtest.PoolCache(reg, dbs)
	kr, _ := licenceKeys()
	n.lic = license.NewService(store.NewLicenseStore(&hostctx.DBResolver{Default: n.d}), kr, reg, license.Config{}, testLog)
	for _, c := range s.contexts {
		if len(modules) > 0 {
			licenceFor(t, context.Background(), license.NewService(store.NewLicenseStore(c.d), kr, nil, license.Config{}, testLog), "Context "+c.host, modules...)
		}
	}
	n.start(cfg, reg)
	for _, c := range s.contexts {
		serveTLS(t, c.host, http.HandlerFunc(n.serve), nil)
		c.token = signInOn(n, c.d, "superadmin", c.in())
	}
	return s
}

func allowRegistry(t *testing.T) {
	t.Helper()
	testUnit.registryAllowed = true
	t.Cleanup(func() { testUnit.registryAllowed = false })
}

func listenOnly(t *testing.T) net.Listener {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}

func (n *node) recordBodies(into *strings.Builder) {
	var mu sync.Mutex
	n.intercept(func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		into.Write(b)
		mu.Unlock()
		r.Body = io.NopCloser(bytes.NewReader(b))
		next.ServeHTTP(w, r)
	})
}
