package store

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
)

func TestPatchRunMacOSScopeRoundTrip(t *testing.T) {
	d, hosts := identityTestDB(t)
	ctx := context.Background()
	host := pendingHost(t, hosts)
	runs := NewPatchRunsStore(d)
	scope := []byte(`{"formulae":true,"casks":false,"app_store":true,"system_updates":false}`)
	id := uuid.New().String()
	if _, err := runs.CreateRun(ctx, id, host.ID, "job-"+id, "patch_all", nil, nil, nil, true, nil, nil, nil, nil, &CreateRunOpts{MacOSScope: scope}); err != nil {
		t.Fatal(err)
	}
	got, err := runs.GetByID(ctx, id)
	if err != nil || got == nil {
		t.Fatalf("get: %v", err)
	}
	var a, b map[string]bool
	if err := json.Unmarshal(got.MacosScope, &a); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(scope, &b)
	if len(a) != 4 || a["casks"] != b["casks"] || a["formulae"] != b["formulae"] {
		t.Errorf("stored scope = %s", got.MacosScope)
	}
	list, _, err := runs.List(ctx, host.ID, "", "", "", "", 10, 0)
	if err != nil || len(list) != 1 || len(list[0].MacosScope) == 0 {
		t.Errorf("list scope = %+v %v", list, err)
	}
}
