package database

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// BeginApart starts a transaction on a connection of its own. Use it for a lock that is held while the caller goes on
// using the pool: with a small pool, two such holders on pool connections would wait for each other. The connection closes
// with the transaction.
func (d *DB) BeginApart(ctx context.Context) (pgx.Tx, error) {
	cfg := d.pool.Config()
	conn, err := pgx.ConnectConfig(ctx, cfg.ConnConfig)
	if err != nil {
		return nil, err
	}
	if cfg.AfterConnect != nil {
		err = cfg.AfterConnect(ctx, conn)
	}
	var tx pgx.Tx
	if err == nil {
		tx, err = conn.Begin(ctx)
	}
	if err != nil {
		closeApart(conn)
		return nil, err
	}
	return &apartTx{Tx: tx, conn: conn}, nil
}

type apartTx struct {
	pgx.Tx
	conn *pgx.Conn
}

func (t *apartTx) Commit(ctx context.Context) error {
	defer closeApart(t.conn)
	return t.Tx.Commit(ctx)
}

func (t *apartTx) Rollback(ctx context.Context) error {
	defer closeApart(t.conn)
	return t.Tx.Rollback(ctx)
}

func closeApart(conn *pgx.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = conn.Close(ctx)
}
