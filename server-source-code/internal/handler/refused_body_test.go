package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

// These handlers go on without a body they cannot read.
func TestARefusedBodyDoesNothing(t *testing.T) {
	alice, bob := uuid.NewString(), uuid.NewString()
	d := fourEyesDB(t, false, alice, bob)
	f := newFourEyesFixture(t, d)
	host := insertBulkTestHost(t, d, "apt")
	body := `{"x":[` + strings.Repeat("0,", 100_000) + `0]}`

	run := pendingRunWithDeadline(t, d, host, alice, time.Now().Add(time.Hour), nil)
	before := countRuns(t, d, host)
	if code, text := approveWith(f.h, d, run, bob, body); code != http.StatusRequestEntityTooLarge || countRuns(t, d, host) != before {
		t.Errorf("approval: %d %s, runs %d -> %d", code, text, before, countRuns(t, d, host))
	}
	if status := patchRunStatus(t, d, run); status != "pending_approval" {
		t.Errorf("the refused approval left the run %q", status)
	}

	mr := miniredis.RunT(t)
	client := asynq.NewClient(asynq.RedisClientOpt{Addr: mr.Addr()})
	defer func() { _ = client.Close() }()
	if _, err := d.Exec(context.Background(), `UPDATE hosts SET compliance_enabled = true WHERE id = $1`, host); err != nil {
		t.Fatal(err)
	}
	call := func(fn http.HandlerFunc, param, id, body string) *httptest.ResponseRecorder {
		rc := chi.NewRouteContext()
		rc.URLParams.Add(param, id)
		rec := httptest.NewRecorder()
		fn(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)).WithContext(context.WithValue(context.Background(), chi.RouteCtxKey, rc)))
		return rec
	}
	scans := NewComplianceHandler(store.NewComplianceStore(d), store.NewHostsStore(d), nil, client, nil, nil, "", nil, nil)
	if rec := call(scans.TriggerScan, "hostId", host, body); rec.Code != http.StatusRequestEntityTooLarge || len(mr.Keys()) != 0 {
		t.Errorf("scan: %d %s, queued %v", rec.Code, rec.Body, mr.Keys())
	}
	if rec := call(scans.TriggerScan, "hostId", host, ""); rec.Code != http.StatusOK {
		t.Errorf("a scan without a body: %d %s", rec.Code, rec.Body)
	}

	mails := NewNotificationsHandler(d, testEncryption(t), nil, nil, nil, nil, nil)
	if rec := call(mails.TestSMTP, "id", "none", body); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("mail test: %d %s", rec.Code, rec.Body)
	}
}
