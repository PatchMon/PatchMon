package msp

import (
	"context"
	"errors"
	"log/slog"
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

	setSessionSQL = `SELECT set_config('search_path', 'pg_temp', false), set_config('patchmon.client_id', $1, false),
	set_config('patchmon.client_role', $2, false), set_config('patchmon.user_id', $3, false), set_config('role', $4, false)`
	resetSessionSQL = `RESET ROLE; RESET ALL`
)

var (
	errNoScope      = errors.New("no client on this request")
	errMultiContext = errors.New("client logins are off while a context registry is configured")
	errOtherDB      = errors.New("the client pool belongs to another database")
)

type clientPool struct {
	mu     sync.Mutex
	src    *database.DB
	db     *database.DB
	usable atomic.Bool

	// Set only by tests.
	maxConns int32
	reset    string
	failed   func(sql string, err error)
}

func (p *clientPool) get(ctx context.Context, normal *database.DB) (*database.DB, error) {
	if hostctx.MultiContextEnabled() || hostctx.EntryFromContext(ctx) != nil {
		return nil, errMultiContext
	}
	d, err := p.open(normal)
	if err != nil {
		return nil, err
	}
	if !p.usable.Load() {
		if err := d.Health(ctx); err != nil {
			return nil, err
		}
		p.usable.Store(true)
	}
	return d, nil
}

func (p *clientPool) open(normal *database.DB) (*database.DB, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.db != nil {
		if p.src != normal {
			return nil, errOtherDB
		}
		return p.db, nil
	}
	d, err := normal.Derive(context.Background(), p.configure)
	if err != nil {
		return nil, err
	}
	p.src, p.db = normal, d
	return d, nil
}

func (p *clientPool) configure(c *pgxpool.Config) {
	c.MaxConns, c.MinConns, c.MinIdleConns = clientPoolMaxConns, 0, 0
	if p.maxConns > 0 {
		c.MaxConns = p.maxConns
	}
	c.MaxConnIdleTime = 2 * time.Minute
	c.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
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
	sql := p.reset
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
	var pgErr *pgconn.PgError
	if !errors.As(data.Err, &pgErr) {
		return
	}
	sql, _ := ctx.Value(tracedSQL{}).(string)
	if t.p.failed != nil {
		t.p.failed(sql, data.Err)
	}
	if pgErr.Code == "42P01" || pgErr.Code == "42501" || pgErr.Code == "42703" {
		slog.Error("msp: a client page read something client users have no view of", "error", pgErr.Message, "code", pgErr.Code)
	}
}
