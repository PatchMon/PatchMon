package queue

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type execRecorder struct{ statements []string }

func (e *execRecorder) Exec(_ context.Context, sql string, _ ...interface{}) (pgconn.CommandTag, error) {
	e.statements = append(e.statements, sql)
	return pgconn.CommandTag{}, nil
}

func (e *execRecorder) Query(context.Context, string, ...interface{}) (pgx.Rows, error) {
	return nil, pgx.ErrNoRows
}

func (e *execRecorder) QueryRow(context.Context, string, ...interface{}) pgx.Row { return noRow{} }

type noRow struct{}

func (noRow) Scan(...any) error { return pgx.ErrNoRows }

func (e *execRecorder) clearedQueuedScan() bool {
	for _, s := range e.statements {
		if strings.Contains(s, "DELETE FROM compliance_queued_scans") {
			return true
		}
	}
	return false
}

func TestRunScanKeepsItsQueuedRecordWhenTheHandlerPanics(t *testing.T) {
	task, err := NewRunScanTask(RunScanPayload{HostID: "host-1", ApiID: "api-1", ProfileType: "all"})
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	rec := &execRecorder{}
	d := &database.DB{Queries: db.New(rec)}
	panicking := NewRunScanHandler(nil, d, nil, nil, nil, log)
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("a handler without a registry was expected to panic")
			}
		}()
		_ = panicking.ProcessTask(context.Background(), task)
	}()
	if rec.clearedQueuedScan() {
		t.Fatal("a panicking attempt is retried, so its queued record must stay")
	}

	rec = &execRecorder{}
	d = &database.DB{Queries: db.New(rec)}
	gaveUp := NewRunScanHandler(agentregistry.New(), d, nil, nil, nil, log)
	if err := gaveUp.ProcessTask(context.Background(), task); err != nil {
		t.Fatalf("final attempt = %v", err)
	}
	if !rec.clearedQueuedScan() {
		t.Fatal("a scan that gave up waiting must no longer be recorded as queued")
	}
}
