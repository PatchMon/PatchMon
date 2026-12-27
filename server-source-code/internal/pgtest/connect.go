package pgtest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"syscall"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ConnectTimeout is the DBConnectTimeout, in seconds, for tests that connect to the test database.
const ConnectTimeout = 20

// Connect is database.NewFromURL for a build server that is too busy to answer at once.
func Connect(ctx context.Context, url string, maxConns, minConns int) (*database.DB, error) {
	return connecting.pool(ctx, url, maxConns, minConns)
}

// Conn is pgx.Connect for a build server that is too busy to answer at once.
func Conn(ctx context.Context, url string) (*pgx.Conn, error) { return connecting.conn(ctx, url) }

var connecting = &patience{seconds: ConnectTimeout, busy: time.Minute, refused: 10 * time.Second, pause: time.Second}

type patience struct {
	// seconds is the limit of one try. No try starts later than busy, or than refused when nothing listens.
	seconds              int
	busy, refused, pause time.Duration

	mu   sync.Mutex
	gone error
}

func (p *patience) pool(ctx context.Context, url string, maxConns, minConns int) (d *database.DB, err error) {
	err = p.keepTrying(ctx, func() error {
		d, err = database.NewFromURL(ctx, url, maxConns, minConns, &config.Config{DBConnectTimeout: p.seconds})
		return err
	})
	return d, err
}

func (p *patience) conn(ctx context.Context, url string) (conn *pgx.Conn, err error) {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	cfg.ConnectTimeout = time.Duration(p.seconds) * time.Second
	err = p.keepTrying(ctx, func() error {
		conn, err = pgx.ConnectConfig(ctx, cfg)
		return err
	})
	return conn, err
}

// keepTrying gives up for the whole test binary, so that an outage costs its time once and not in every test.
func (p *patience) keepTrying(ctx context.Context, connect func() error) error {
	p.mu.Lock()
	gone := p.gone
	p.mu.Unlock()
	if gone != nil {
		return gone
	}
	began := time.Now()
	for tries := 1; ; tries++ {
		err := connect()
		if err == nil || ctx.Err() != nil || !passing(err) {
			return err
		}
		limit := p.busy
		if errors.Is(err, syscall.ECONNREFUSED) {
			limit = p.refused
		}
		if time.Since(began)+p.pause >= limit {
			err = fmt.Errorf("the test database is not available, %d tries in %s: %w", tries, time.Since(began).Round(time.Second), err)
			p.mu.Lock()
			p.gone = err
			p.mu.Unlock()
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(p.pause):
		}
	}
}

func passing(err error) bool {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code == "53300" || pe.Code == "57P03"
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout() || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}
