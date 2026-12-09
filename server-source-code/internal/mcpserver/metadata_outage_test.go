package mcpserver

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/ory/fosite"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

const metadataTestClient = "https://client.example/metadata.json"

var errStoreDown = errors.New("failed to connect to `host=database`: dial tcp: connect: connection refused")

type scriptedTX struct{ errs *[]error }

func (s scriptedTX) next() error {
	err := (*s.errs)[0]
	if len(*s.errs) > 1 {
		*s.errs = (*s.errs)[1:]
	}
	return err
}
func (s scriptedTX) Exec(context.Context, string, ...interface{}) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, s.next()
}
func (s scriptedTX) Query(context.Context, string, ...interface{}) (pgx.Rows, error) {
	return nil, s.next()
}
func (s scriptedTX) QueryRow(context.Context, string, ...interface{}) pgx.Row {
	return scriptedRow{s.next()}
}

type scriptedRow struct{ err error }

func (r scriptedRow) Scan(...any) error { return r.err }

func metadataStorage(d *database.DB, fetched *int) *storage {
	return &storage{
		db:  d,
		log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		fetch: func(context.Context, string) (Client, time.Duration, error) {
			*fetched++
			return Client{ID: metadataTestClient, Name: "Client", RedirectURIs: []string{"https://client.example/cb"}}, time.Hour, nil
		},
	}
}

func TestMetadataClientLookupFailureIsUnavailable(t *testing.T) {
	fetched := 0
	_, err := metadataStorage(pgtest.Failing(errStoreDown), &fetched).metadataClient(context.Background(), metadataTestClient)
	if ue := (unavailableError{}); !errors.As(err, &ue) {
		t.Fatalf("lookup outage: err = %v, want unavailableError", err)
	}
	if fetched != 0 {
		t.Error("the metadata document was fetched although the cache lookup could not run")
	}

	_, err = metadataStorage(pgtest.Failing(&pgconn.PgError{Code: "22021"}), &fetched).metadataClient(context.Background(), metadataTestClient)
	if !errors.Is(err, fosite.ErrNotFound) {
		t.Fatalf("malformed client ID: err = %v, want fosite.ErrNotFound", err)
	}
	if fetched != 0 {
		t.Error("the metadata document was fetched for a client ID the database rejected")
	}
}

func TestMetadataClientCacheWriteFailureIsUnavailable(t *testing.T) {
	cases := []struct {
		name            string
		errs            []error
		wantUnavailable bool
	}{
		{"upsert outage", []error{pgx.ErrNoRows, errStoreDown}, true},
		{"upsert rejects the document's values", []error{pgx.ErrNoRows, &pgconn.PgError{Code: "22021"}}, false},
		{"registered client lookup outage", []error{pgx.ErrNoRows, pgx.ErrNoRows, errStoreDown}, true},
		{"registered client disabled", []error{pgx.ErrNoRows, pgx.ErrNoRows, pgx.ErrNoRows}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fetched := 0
			errs := c.errs
			d := &database.DB{Queries: db.New(scriptedTX{&errs})}
			_, err := metadataStorage(d, &fetched).metadataClient(context.Background(), metadataTestClient)
			ue := unavailableError{}
			if got := errors.As(err, &ue); got != c.wantUnavailable {
				t.Fatalf("err = %v, unavailable = %v, want %v", err, got, c.wantUnavailable)
			}
			if !c.wantUnavailable && !errors.Is(err, fosite.ErrNotFound) {
				t.Fatalf("err = %v, want fosite.ErrNotFound", err)
			}
		})
	}
}
