package mcpserver

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/ory/fosite"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

const metadataTestClient = "https://client.example/metadata.json"

var errStoreDown = errors.New("failed to connect to `host=database`: dial tcp: connect: connection refused")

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
