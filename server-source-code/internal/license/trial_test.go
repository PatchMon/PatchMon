package license

import (
	"context"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestTrialPendingOnlyWhileTheCodeIsValid(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	past, future := now.Add(-time.Minute), now.Add(time.Minute)
	cases := []struct {
		name string
		st   store.LicenseState
		want bool
	}{
		{"none", store.LicenseState{}, false},
		{"id without expiry", store.LicenseState{TrialRequestID: "tr_1"}, false},
		{"expired", store.LicenseState{TrialRequestID: "tr_1", TrialRequestExpiresAt: &past}, false},
		{"expires now", store.LicenseState{TrialRequestID: "tr_1", TrialRequestExpiresAt: &now}, false},
		{"valid", store.LicenseState{TrialRequestID: "tr_1", TrialRequestExpiresAt: &future}, true},
		{"expiry without id", store.LicenseState{TrialRequestExpiresAt: &future}, false},
	}
	for _, c := range cases {
		if got := trialPending(&c.st, now); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

type recordingAuditor struct {
	events []string
	oks    []bool
}

func (a *recordingAuditor) Record(_ context.Context, e store.AuditEntry) error {
	a.events = append(a.events, e.Event)
	a.oks = append(a.oks, e.Success)
	return nil
}

func trialFixture(t *testing.T) (*Service, context.Context, *store.LicenseStore, *recordingAuditor) {
	t.Helper()
	d := pgtest.OpenEmpty(t)
	kr, _ := testKey(t)
	st := store.NewLicenseStore(d)
	svc := NewService(st, kr, nil, Config{ServerURL: "https://licence.example.invalid", Online: true}, nil)
	a := &recordingAuditor{}
	svc.SetDeps(Deps{Audit: a})
	return svc, hostctx.WithDB(context.Background(), d), st, a
}

func TestExpiredPendingTrialOffersTheTrialAgain(t *testing.T) {
	svc, ctx, st, _ := trialFixture(t)
	past := time.Now().UTC().Add(-time.Minute)
	if err := st.SetPendingTrial(ctx, "tr_old", &past, "admin@example.invalid"); err != nil {
		t.Fatal(err)
	}
	status, err := svc.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.PendingTrial != nil || status.Actions["trial"] != true {
		t.Fatalf("expired request: pending=%v trial=%v", status.PendingTrial, status.Actions["trial"])
	}
	state, err := st.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.TrialRequestID != "tr_old" {
		t.Fatalf("status wrote on read: request id %q", state.TrialRequestID)
	}

	future := time.Now().UTC().Add(10 * time.Minute)
	if err := st.SetPendingTrial(ctx, "tr_new", &future, "admin@example.invalid"); err != nil {
		t.Fatal(err)
	}
	status, err = svc.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.PendingTrial == nil || status.Actions["trial"] != false {
		t.Fatalf("valid request: pending=%v trial=%v", status.PendingTrial, status.Actions["trial"])
	}
}

func TestCancelTrialClearsThePendingRequest(t *testing.T) {
	svc, ctx, st, audit := trialFixture(t)
	future := time.Now().UTC().Add(10 * time.Minute)
	if err := st.SetPendingTrial(ctx, "tr_1", &future, "admin@example.invalid"); err != nil {
		t.Fatal(err)
	}
	if err := svc.CancelTrial(ctx, ""); err != nil {
		t.Fatal(err)
	}
	state, err := st.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.TrialRequestID != "" || state.TrialRequestExpiresAt != nil || state.TrialEmail != "" {
		t.Fatalf("pending trial left after cancel: %+v", state)
	}
	status, err := svc.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.PendingTrial != nil || status.Actions["trial"] != true {
		t.Fatalf("after cancel: pending=%v trial=%v", status.PendingTrial, status.Actions["trial"])
	}
	if len(audit.events) != 1 || audit.events[0] != "license.trial_cancelled" {
		t.Fatalf("audit events %v", audit.events)
	}
}

func TestCancelTrialWithNothingPendingWritesNothing(t *testing.T) {
	svc, ctx, st, audit := trialFixture(t)
	before, err := st.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.CancelTrial(ctx, ""); err != nil {
		t.Fatal(err)
	}
	after, err := st.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after.Revision != before.Revision || len(audit.events) != 0 {
		t.Fatalf("revision %d -> %d, audit %v", before.Revision, after.Revision, audit.events)
	}
}

func TestCancelTrialRefusedWhenTheLicenceIsManaged(t *testing.T) {
	svc := NewService(nil, nil, nil, Config{AdminMode: true}, nil)
	if err := svc.CancelTrial(context.Background(), ""); flowCode(err) != "license_managed" {
		t.Fatalf("admin mode: %v", err)
	}
	svc = NewService(nil, nil, nil, Config{File: "/etc/patchmon/licence"}, nil)
	if err := svc.CancelTrial(context.Background(), ""); flowCode(err) != "license_env_managed" {
		t.Fatalf("env file: %v", err)
	}
}
