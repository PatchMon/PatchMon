package msp

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	clientPoolMaxConns = 5
	clientConnTimeout  = 5 * time.Second
	clientQueryTimeout = 15 * time.Second

	setSessionSQL = `SELECT set_config('search_path', 'pg_temp', false), set_config('patchmon.client_id', $1, false),
	set_config('patchmon.client_role', $2, false), set_config('patchmon.user_id', $3, false), set_config('jit', 'off', false), set_config('role', $4, false)`
	resetSessionSQL = `RESET ROLE; RESET ALL`
)

var (
	errNoScope        = errors.New("no client on this request")
	errNotAllowedHere = errors.New("client logins are not allowed on this server")
)

const notAvailableHere = "Client logins are not available on this server."

// clientLoginsAllowed is the only place that decides whether this server may have client logins at all.
func clientLoginsAllowed(ctx context.Context) bool {
	return hostctx.KindOf(ctx).RunsInstall()
}

// clientPools keeps one pool per normal database, so a context can never be served from the pool of another.
type clientPools struct {
	mu    sync.Mutex
	byDB  map[*database.DB]*clientPool
	hooks testHooks
}

type clientPool struct {
	db      *database.DB
	turns   turns
	reports chan struct{}
	usable  atomic.Bool
	hooks   testHooks
}

type testHooks struct {
	maxConns int32
	reset    string
	failed   func(sql string, err error)
	ran      func(sql string)
}

func (ps *clientPools) get(ctx context.Context, normal *database.DB) (*database.DB, error) {
	p, err := ps.open(normal)
	if err != nil {
		return nil, err
	}
	if !p.usable.Load() {
		if err := p.db.Health(ctx); err != nil {
			return nil, err
		}
		p.usable.Store(true)
	}
	return p.db, nil
}

func (ps *clientPools) open(normal *database.DB) (*clientPool, error) {
	if normal == nil {
		return nil, database.ErrClosed
	}
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if p := ps.byDB[normal]; p != nil {
		return p, nil
	}
	p := &clientPool{hooks: ps.hooks, reports: make(chan struct{}, reportsRunning)}
	d, err := normal.Derive(context.Background(), p.configure, func() { ps.forget(normal) })
	if err != nil {
		return nil, err
	}
	p.db = d
	if ps.byDB == nil {
		ps.byDB = map[*database.DB]*clientPool{}
	}
	ps.byDB[normal] = p
	return p, nil
}

func (ps *clientPools) forget(normal *database.DB) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	delete(ps.byDB, normal)
}

func (p *clientPool) configure(c *pgxpool.Config) {
	c.MaxConns, c.MinConns, c.MinIdleConns = clientPoolMaxConns, 0, 0
	if p.hooks.maxConns > 0 {
		c.MaxConns = p.hooks.maxConns
	}
	c.MaxConnIdleTime = 2 * time.Minute
	c.ConnConfig.RuntimeParams["statement_timeout"] = strconv.FormatInt(clientQueryTimeout.Milliseconds(), 10)
	withoutJIT := c.AfterConnect
	c.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		if err := withoutJIT(ctx, conn); err != nil {
			return err
		}
		err := prepareSession(ctx, conn)
		if err != nil {
			p.usable.Store(false)
		}
		return err
	}
	c.PrepareConn = setSession
	c.AfterRelease = p.clearSession
	c.ConnConfig.Tracer = missingViewTracer{p}
}

func prepareSession(ctx context.Context, conn *pgx.Conn) error {
	st, err := inspectRole(ctx, conn)
	if err != nil {
		return err
	}
	if st.State != stateReady {
		return errors.New("client database connection refused: " + st.Message)
	}
	return createViews(ctx, conn)
}

// setSession must return false with every error: a connection that is kept could still carry another client.
func setSession(ctx context.Context, conn *pgx.Conn) (bool, error) {
	s, ok := clientscope.From(ctx)
	if !ok || s.ClientID == "" || s.Role == "" || s.UserID == "" {
		return false, errNoScope
	}
	if _, err := conn.Exec(ctx, setSessionSQL, s.ClientID, s.Role, s.UserID, clientDBRole); err != nil {
		return false, err
	}
	return true, nil
}

func (p *clientPool) clearSession(conn *pgx.Conn) bool {
	ctx, cancel := context.WithTimeout(context.Background(), clientConnTimeout)
	defer cancel()
	sql := p.hooks.reset
	if sql == "" {
		sql = resetSessionSQL
	}
	_, err := conn.Exec(ctx, sql)
	return err == nil
}

// missingViewTracer reports queries that hit a table without a client view, because several stores ignore query errors.
type missingViewTracer struct{ p *clientPool }

type tracedSQL struct{}

func (t missingViewTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, tracedSQL{}, data.SQL)
}

func (t missingViewTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	sql, _ := ctx.Value(tracedSQL{}).(string)
	if t.p.hooks.ran != nil {
		t.p.hooks.ran(sql)
	}
	var pgErr *pgconn.PgError
	if !errors.As(data.Err, &pgErr) {
		return
	}
	if t.p.hooks.failed != nil {
		t.p.hooks.failed(sql, data.Err)
	}
	if pgErr.Code == "42P01" || pgErr.Code == "42501" || pgErr.Code == "42703" {
		slog.Error("msp: a client page read something client users have no view of", "error", pgErr.Message, "code", pgErr.Code)
	}
}
