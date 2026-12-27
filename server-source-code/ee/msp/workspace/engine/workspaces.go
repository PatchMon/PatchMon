// Package engine lets one install serve workspaces, each with its own address and database, beside main.
package engine

import (
	stdctx "context"
	"errors"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/jackc/pgx/v5"
)

// WorkspaceState decides what a workspace's address answers and what happens to its jobs.
type WorkspaceState string

// Suspended and deleted answer 503 and refuse the workspace's jobs, and so does any state that is not listed here.
const (
	WorkspaceActive    WorkspaceState = "active"
	WorkspaceSuspended WorkspaceState = "suspended"
	WorkspaceDeleted   WorkspaceState = "deleted"
	// WorkspaceReleased is a deleted workspace whose address opens main again, or serves a newer workspace. Its jobs stay refused.
	WorkspaceReleased WorkspaceState = "released"
)

type Workspace struct {
	// ID is never used for another workspace.
	ID          string
	Address     string
	State       WorkspaceState
	DatabaseURL string
}

type WorkspaceSource interface {
	// Workspaces returns every workspace this install ever had, deleted ones included: the jobs of a missing one run on main.
	Workspaces(ctx stdctx.Context) ([]Workspace, error)
}

var (
	ErrWorkspaceNotServed = errors.New("the job belongs to a workspace that is suspended or deleted")
	ErrNoAdministrator    = errors.New("the workspace has no administrator yet")
	ErrWorkspaceIsMain    = errors.New("the workspace's database is this server's own, or a copy of it")
)

// Main is the install that the workspaces are kept apart from.
type Main struct {
	DB *database.DB
	// Origins is the CORS_ORIGIN in force.
	Origins string
	// Licensed reports whether the stored licence of main turns workspaces on. It is asked only when the setting is empty.
	Licensed func(ctx stdctx.Context) (bool, error)
}

type Workspaces struct {
	cfg    *config.Config
	src    WorkspaceSource
	reg    *hostctx.Registry
	pools  *hostctx.PoolCache
	main   Main
	mainDB string
	log    *slog.Logger
	lives  sync.Map
	// known holds every address ever used, and whether requests to it may open main.
	known atomic.Pointer[map[string]bool]
	check atomic.Pointer[AddressChecks]
	count ElsewhereFunc
	kept  string

	reloadMu sync.Mutex
	hooksMu  sync.Mutex
	hooks    []func(*hostctx.Entry)
}

// DecideMode turns the settings into one mode. haveWorkspaces keeps ModeWorkspaces when the setting is gone but workspaces exist. The licence can still turn ModePlain into ModeWorkspaces.
func DecideMode(cfg *config.Config, haveWorkspaces bool) hostctx.Mode {
	switch {
	case cfg.RegistryDatabaseURL != "":
		return hostctx.ModeCloud
	case cfg.MSPWorkspacesEnabled || haveWorkspaces:
		return hostctx.ModeWorkspaces
	}
	return hostctx.ModePlain
}

// These are said at every start of a server that has or had workspaces while neither the setting nor its licence turns them on.
const (
	WorkspacesStayOn       = "MSP_WORKSPACES_ENABLED is not set but this server has or had workspaces; they stay on"
	WorkspacesCannotGoOff  = "MSP_WORKSPACES_ENABLED turns workspaces off but this server has or had some; they stay on"
	workspacesNeedOrigins  = "own workspaces stay off although the licence includes them: CORS_ORIGIN is *. List the addresses of this server there and restart, or set MSP_WORKSPACES_ENABLED=false"
	workspacesLicenceError = "own workspaces stay off unless they are used already: the stored licence cannot be read or is not valid here"
)

// Kept is WorkspacesStayOn, WorkspacesCannotGoOff or "".
func (w *Workspaces) Kept() string { return w.kept }

func licensed(ctx stdctx.Context, cfg *config.Config, main Main, log *slog.Logger) bool {
	if cfg.MSPWorkspacesEnabled || cfg.MSPWorkspacesOff || main.Licensed == nil {
		return false
	}
	on, err := main.Licensed(ctx)
	if err != nil {
		if log != nil {
			log.Warn(workspacesLicenceError, "error", err)
		}
		return false
	}
	return on
}

// StartWorkspaces returns nil on PatchMon Cloud and on a plain install. An error must stop the start: without the list, requests and jobs of a workspace would reach main.
func StartWorkspaces(ctx stdctx.Context, cfg *config.Config, main Main, src WorkspaceSource, log *slog.Logger) (*Workspaces, error) {
	if DecideMode(cfg, false) == hostctx.ModeCloud {
		return nil, nil
	}
	if src == nil {
		if cfg.MSPWorkspacesEnabled {
			return nil, errors.New("MSP_WORKSPACES_ENABLED is set but this build has no workspaces")
		}
		return nil, nil
	}
	if cfg.MSPWorkspacesUnknown != "" && log != nil {
		log.Warn("MSP_WORKSPACES_ENABLED has an unknown value and counts as false; allowed are true, false or empty", "value", cfg.MSPWorkspacesUnknown)
	}
	ws, err := NewWorkspaces(ctx, src, cfg, main, log)
	if err != nil {
		return nil, err
	}
	rows := len(*ws.known.Load())
	decided, byLicence := DecideMode(cfg, rows > 0) == hostctx.ModeWorkspaces, licensed(ctx, cfg, main, log)
	if !decided && !byLicence {
		return nil, nil
	}
	if slices.Contains(splitOrigins(main.Origins), "*") {
		if !decided {
			if log != nil {
				log.Warn(workspacesNeedOrigins)
			}
			return nil, nil
		}
		return nil, errors.New("CORS_ORIGIN is *, but with workspaces it must list the addresses of this server, or any unknown name would open it")
	}
	switch {
	case cfg.MSPWorkspacesOff:
		ws.kept = WorkspacesCannotGoOff
	case !cfg.MSPWorkspacesEnabled && !byLicence:
		ws.kept = WorkspacesStayOn
	}
	if ws.kept != "" && log != nil {
		log.Warn(ws.kept, "active", len(ws.reg.ListHosts()), "all", rows)
	}
	hostctx.EnableWorkspaces()
	ws.warnConnections(ctx)
	return ws, nil
}

func NewWorkspaces(ctx stdctx.Context, src WorkspaceSource, cfg *config.Config, main Main, log *slog.Logger) (*Workspaces, error) {
	ws := &Workspaces{cfg: cfg, src: src, main: main, mainDB: databaseKey(cfg.DatabaseURL), log: log}
	var err error
	if ws.reg, ws.pools, err = hostctx.NewWorkspacePools(ctx, ws, workspaceEntries{ws}, cfg, log, ws.open); err != nil {
		return nil, err
	}
	return ws, nil
}

func (w *Workspaces) open(ctx stdctx.Context, e *hostctx.Entry, usual func(stdctx.Context, *hostctx.Entry) (*database.DB, error)) (*database.DB, error) {
	db, err := usual(ctx, e)
	if err == nil {
		if err = w.admit(ctx, db); err == nil {
			return db, nil
		}
		db.Close()
	}
	if w.log != nil && ctx.Err() == nil && !errors.Is(err, hostctx.ErrUpgrading) {
		w.log.Error("workspace not served", "workspace_id", e.ID, "address", e.Host, "error", err)
	}
	return nil, err
}

// RequireAdministrator fails until the first administrator of a workspace was created. Without it the first visitor could
// become that administrator. It reads the stored mark and not the users, because users can be deleted.
func RequireAdministrator(ctx stdctx.Context, db *database.DB) error {
	var done bool
	if err := db.RawQueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM install_state)`).Scan(&done); err != nil {
		return err
	}
	if !done {
		return ErrNoAdministrator
	}
	return nil
}

func (w *Workspaces) Registry() *hostctx.Registry { return w.reg }

// Suspended is Registry.Suspended for workspaces.
func (w *Workspaces) Suspended(ctx stdctx.Context) ([]*hostctx.Entry, error) {
	rows, err := w.src.Workspaces(ctx)
	if err != nil {
		return nil, err
	}
	var out []*hostctx.Entry
	for _, r := range rows {
		address := workspaceAddress(r)
		if r.State != WorkspaceSuspended || address == "" || databaseKey(r.DatabaseURL) == w.mainDB {
			continue
		}
		out = append(out, &hostctx.Entry{ID: r.ID, Host: address, DatabaseURL: r.DatabaseURL, Status: string(WorkspaceSuspended)})
	}
	return out, nil
}

// Pools never holds main.
func (w *Workspaces) Pools() *hostctx.PoolCache {
	if w == nil {
		return nil
	}
	return w.pools
}

func (w *Workspaces) Config() *config.Config { return w.cfg }

// AddressCheckPath is answered for every address, whatever it belongs to and before CORS_ORIGIN applies.
const AddressCheckPath = "/api/v1/msp/address-check/"

type AddressChecks struct {
	// Open reports whether an answer is expected. Without one the path is like any other, so nobody can tell from outside that this server serves workspaces.
	Open   func() bool
	Answer http.HandlerFunc
}

func (w *Workspaces) AnswerAddressChecks(c AddressChecks) { w.check.Store(&c) }

// InOrigins is the first address in a CORS_ORIGIN value that a workspace has or had, or "".
func (w *Workspaces) InOrigins(origins string) string {
	for _, address := range slices.Sorted(maps.Keys(Main{Origins: origins}.hosts())) {
		if w.reserved(address) {
			return address
		}
	}
	return ""
}

// InCORSOrigin reports whether the CORS_ORIGIN in force holds address back from its workspace.
func (w *Workspaces) InCORSOrigin(address string) bool {
	return w.main.hosts()[normaliseAddress(address)]
}

// Hostname is host as a workspace address, or "" when it cannot be one.
func Hostname(host string) string { return workspaceAddress(Workspace{Address: host}) }

func (w *Workspaces) admit(ctx stdctx.Context, db *database.DB) error {
	if err := RequireAdministrator(ctx, db); err != nil || w.main.DB == nil {
		return err
	}
	// Two spellings of one address look like two databases, the ID of the install does not.
	const installID = `SELECT COALESCE((SELECT install_id::text FROM install_identity LIMIT 1), '')`
	var own, mains string
	if err := db.RawQueryRow(ctx, installID).Scan(&own); err != nil {
		return err
	}
	if err := w.main.DB.RawQueryRow(ctx, installID).Scan(&mains); err != nil {
		return err
	}
	if own != "" && own == mains {
		return ErrWorkspaceIsMain
	}
	return nil
}

// OnStop adds f, called for every workspace that is suspended, deleted, or moved to another address or database. f must not call Reload.
func (w *Workspaces) OnStop(f func(old *hostctx.Entry)) {
	w.hooksMu.Lock()
	defer w.hooksMu.Unlock()
	w.hooks = append(w.hooks, f)
}

// Reload reads the list again, then ends the pools and connections of workspaces that stopped.
// After an error nothing has changed: a workspace that was just suspended still answers, so the caller must try again.
func (w *Workspaces) Reload(ctx stdctx.Context) error {
	w.reloadMu.Lock()
	defer w.reloadMu.Unlock()
	var before []*hostctx.Entry
	for _, host := range w.reg.ListHosts() {
		before = append(before, w.reg.GetByHost(host))
	}
	if err := w.reg.Reload(ctx); err != nil {
		return err
	}
	w.hooksMu.Lock()
	hooks := w.hooks
	w.hooksMu.Unlock()
	for _, old := range before {
		if w.reg.GetByHost(old.Host).Identity() == old.Identity() {
			continue
		}
		// The pool goes first: a request that finds no life to share any more must not find the pool either.
		w.pools.EvictStopped(normaliseAddress(old.Host))
		w.end(old)
		for _, f := range hooks {
			f(old)
		}
	}
	w.warnConnections(ctx)
	return nil
}

// stopGrace lets short requests finish. What is still open then, such as live output, is ended.
var stopGrace = 5 * time.Second

type life struct {
	ctx stdctx.Context
	end stdctx.CancelFunc
}

// within ends ctx some seconds after e's workspace stopped.
func (w *Workspaces) within(ctx stdctx.Context, e *hostctx.Entry) (stdctx.Context, stdctx.CancelFunc) {
	v, ok := w.lives.Load(e.Identity())
	if !ok {
		c, end := stdctx.WithCancel(stdctx.Background())
		v, _ = w.lives.LoadOrStore(e.Identity(), &life{c, end})
	}
	ctx, cancel := stdctx.WithCancel(ctx)
	stop := stdctx.AfterFunc(v.(*life).ctx, cancel)
	return ctx, func() { stop(); cancel() }
}

func (w *Workspaces) end(e *hostctx.Entry) {
	if v, ok := w.lives.LoadAndDelete(e.Identity()); ok {
		time.AfterFunc(stopGrace, v.(*life).end)
	}
}

// request returns the workspace that answers r. refused is true when nothing may answer; nil and false is main.
func (w *Workspaces) request(r *http.Request) (e *hostctx.Entry, refused bool) {
	name := RequestAddress(r)
	// A proxy that passes the client's own X-Forwarded-Host on would let everybody choose the context.
	if own := normaliseAddress(r.Host); own != name && w.reserved(own) {
		return nil, true
	}
	if e := w.reg.GetByHost(name); e != nil {
		return e, false
	}
	return nil, w.reserved(name)
}

func (w *Workspaces) reserved(name string) bool {
	opensMain, known := (*w.known.Load())[name]
	return known && !opensMain
}

// JobEntry is the one rule for the host in a job's payload. It returns the workspace the job belongs to, nil for main, or
// ErrWorkspaceNotServed. A name nobody knows is main's: a plain install puts its proxy's hostname there.
func (w *Workspaces) JobEntry(payloadHost string) (*hostctx.Entry, error) {
	name := normaliseAddress(payloadHost)
	if e := w.reg.GetByHost(name); e != nil {
		return e, nil
	}
	if _, known := (*w.known.Load())[name]; known {
		return nil, ErrWorkspaceNotServed
	}
	return nil, nil
}

// RequestAddress is the hostname the workspace rules read from r: X-Forwarded-Host, else Host, in lower case and without a port.
func RequestAddress(r *http.Request) string { return normaliseAddress(requestedHost(r)) }

func requestedHost(r *http.Request) string {
	if h := hostctx.ForwardedHost(r); h != "" {
		return h
	}
	return r.Host
}

func normaliseAddress(host string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	if name, _, err := net.SplitHostPort(h); err == nil {
		h = name
	}
	return strings.TrimRight(strings.TrimSuffix(strings.TrimPrefix(h, "["), "]"), ".")
}

type workspaceEntries struct{ w *Workspaces }

func (workspaceEntries) CustomDomains(stdctx.Context) ([]hostctx.CustomDomain, []string, error) {
	return nil, nil, nil
}

func (s workspaceEntries) Entries(ctx stdctx.Context) ([]*hostctx.Entry, error) {
	rows, err := s.w.src.Workspaces(ctx)
	if err != nil {
		return nil, err
	}
	known := make(map[string]bool, len(rows))
	claims := map[string]int{}
	mains := s.w.main.hosts()
	for _, r := range rows {
		address := workspaceAddress(r)
		if address == "" {
			s.w.error("workspace ignored: its address is not a hostname", r)
			continue
		}
		if r.State == WorkspaceReleased {
			if _, claimed := known[address]; !claimed {
				known[address] = true
			}
			continue
		}
		known[address] = false
		if mains[address] {
			s.w.error("workspace not served: its address is in CORS_ORIGIN; remove it there and restart, a workspace's address does not belong in CORS_ORIGIN", r)
			continue
		}
		claims["address "+address]++
		if r.State == WorkspaceActive {
			claims["id "+r.ID]++
			claims["database "+databaseKey(r.DatabaseURL)]++
		}
	}
	var entries []*hostctx.Entry
	for _, r := range rows {
		address, db := workspaceAddress(r), databaseKey(r.DatabaseURL)
		if address == "" || mains[address] || r.State != WorkspaceActive {
			continue
		}
		switch {
		case r.ID == "" || r.DatabaseURL == "":
			s.w.error("workspace not served: it has no ID or no database", r)
		case claims["address "+address] > 1 || claims["id "+r.ID] > 1 || claims["database "+db] > 1:
			s.w.error("workspace not served: another one has the same address, ID or database", r)
		case db == s.w.mainDB:
			s.w.error("workspace not served: it points at main's database", r)
		default:
			entries = append(entries, &hostctx.Entry{ID: r.ID, Host: address, DatabaseURL: r.DatabaseURL, Status: string(WorkspaceActive)})
		}
	}
	// A name that was a workspace's and is not in the list any more must not turn into main's.
	if last := s.w.known.Load(); last != nil {
		for address, opensMain := range *last {
			if _, still := known[address]; !still {
				known[address] = opensMain
				if !opensMain && s.w.log != nil {
					s.w.log.Error("a workspace is missing from the list; its address stays closed", "address", address)
				}
			}
		}
	}
	// Before the registry swaps its map: an address must be refused, never main's, while the two disagree.
	s.w.known.Store(&known)
	return entries, nil
}

func splitOrigins(origins string) []string {
	parts := strings.Split(origins, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func (m Main) hosts() map[string]bool {
	out := map[string]bool{}
	for _, o := range splitOrigins(m.Origins) {
		if u, err := url.Parse(o); err == nil && u.Host != "" {
			out[normaliseAddress(u.Host)] = true
		}
	}
	return out
}

// Connections compares what this server may open with what the database server allows.
type Connections struct{ Needed, Allowed int }

// clientLoginConnections is the pool for client logins on main.
const clientLoginConnections = 5

func (w *Workspaces) Connections(ctx stdctx.Context) (Connections, error) {
	c := Connections{Needed: w.MainConnections() + len(w.reg.ListHosts())*w.ConnectionsEach()}
	err := w.main.DB.RawQueryRow(ctx, `SELECT COALESCE(sum(CASE WHEN name = 'max_connections' THEN setting::int ELSE -setting::int END), 0)::int
		FROM pg_settings WHERE name IN ('max_connections', 'superuser_reserved_connections', 'reserved_connections')`).Scan(&c.Allowed)
	return c, err
}

func (w *Workspaces) MainConnections() int {
	return max(w.cfg.DBConnectionLimit, 1) + clientLoginConnections
}

func (w *Workspaces) ConnectionsEach() int {
	if w.cfg.HostPoolMaxConns > 0 {
		return w.cfg.HostPoolMaxConns
	}
	return 5
}

func (w *Workspaces) warnConnections(ctx stdctx.Context) {
	if w.main.DB == nil || w.log == nil {
		return
	}
	c, err := w.Connections(ctx)
	switch {
	case err != nil:
		w.log.Warn("the connection limit of the database server cannot be read", "error", err)
	case c.Needed > c.Allowed:
		w.log.Error("this server and its workspaces can open more database connections than PostgreSQL allows; raise max_connections, or lower HOST_POOL_MAX_CONNS",
			"needed", c.Needed, "allowed", c.Allowed, "active_workspaces", len(w.reg.ListHosts()))
	}
}

// workspaceAddress is empty for a name that could be main's, such as localhost or an IP address.
func workspaceAddress(r Workspace) string {
	if a := normaliseAddress(r.Address); hostctx.ValidHostname(a) {
		return a
	}
	return ""
}

func (w *Workspaces) error(msg string, r Workspace) {
	if w.log != nil {
		w.log.Error(msg, "workspace_id", r.ID, "address", r.Address)
	}
}

func databaseKey(dsn string) string {
	cfg, err := pgx.ParseConfig(database.NormalizeURL(dsn))
	if err != nil {
		return dsn
	}
	return net.JoinHostPort(cfg.Host, strconv.Itoa(int(cfg.Port))) + "/" + cfg.Database
}
