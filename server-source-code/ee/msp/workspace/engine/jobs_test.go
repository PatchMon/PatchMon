package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace/engine"
	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace/engine/enginetest"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/hibiken/asynq"
)

const (
	wsAcme = "acme.example.test"
	wsBeta = "beta.example.test"
)

func workspaceRow(id, address string, state engine.WorkspaceState) engine.Workspace {
	return engine.Workspace{ID: id, Address: address, State: state, DatabaseURL: "postgresql://u:p@db/" + id}
}

func workspacePools(t *testing.T) (ws *engine.Workspaces, dbs map[string]*database.DB) {
	t.Helper()
	dbs = map[string]*database.DB{"": {}, wsAcme: {}, wsBeta: {}}
	return enginetest.Workspaces(t, enginetest.NewSource(
		workspaceRow("a", wsAcme, engine.WorkspaceActive),
		workspaceRow("b", wsBeta, engine.WorkspaceActive),
		workspaceRow("s", "suspended.example.test", engine.WorkspaceSuspended),
		workspaceRow("d", "deleted.example.test", engine.WorkspaceDeleted),
		workspaceRow("r", "released.example.test", engine.WorkspaceReleased),
	), dbs), dbs
}

var workspaceJobCases = []struct {
	name, host, want string
	refused          bool
}{
	{"queued before the switch, no host", "", "", false},
	{"queued before the switch, the proxy's name", "patch.example.test", "", false},
	{"queued before the switch, a LAN address", "192.168.1.10:3000", "", false},
	{"a workspace", wsAcme, wsAcme, false},
	{"a workspace, other case and a port", "ACME.example.test:443", wsAcme, false},
	{"the other workspace", wsBeta, wsBeta, false},
	{"suspended", "suspended.example.test", "", true},
	{"deleted", "deleted.example.test", "", true},
	{"deleted, other case", "Deleted.Example.Test", "", true},
	{"deleted, then released", "released.example.test", "", true},
}

func TestWorkspaceJobsRunInTheirOwnContext(t *testing.T) {
	ws, dbs := workspacePools(t)
	type run struct {
		db         *database.DB
		host, name string
		kind       hostctx.Kind
	}
	var ran *run
	mux := queue.Mux(queue.MuxOpts{DB: dbs[""], PoolCache: ws.Pools(), PolicySweep: func(ctx context.Context, d *database.DB, contextHost, _ string) error {
		ran = &run{db: d, host: contextHost, name: hostctx.TenantHostKey(ctx), kind: hostctx.KindOf(ctx)}
		return nil
	}})
	for _, tc := range workspaceJobCases {
		t.Run(tc.name, func(t *testing.T) {
			ran = nil
			task, err := queue.NewPolicySchedulerHostTask(tc.host, "h1")
			if err != nil {
				t.Fatal(err)
			}
			err = mux.ProcessTask(context.Background(), task)
			if tc.refused {
				if ran != nil || !errors.Is(err, asynq.SkipRetry) || !errors.Is(err, engine.ErrWorkspaceNotServed) {
					t.Fatalf("ran %+v, err %v", ran, err)
				}
				return
			}
			kind := hostctx.KindMain
			if tc.want != "" {
				kind = hostctx.KindWorkspace
			}
			if want := (run{db: dbs[tc.want], host: tc.want, name: tc.want, kind: kind}); err != nil || ran == nil || *ran != want {
				t.Fatalf("ran %+v, err %v", ran, err)
			}
		})
	}
}

func TestResolveDBForHostOnAServerWithWorkspaces(t *testing.T) {
	ws, dbs := workspacePools(t)
	for _, tc := range workspaceJobCases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, d, err := queue.ResolveDBForHost(context.Background(), tc.host, dbs[""], ws.Pools())
			if tc.refused {
				if d != nil || !errors.Is(err, asynq.SkipRetry) {
					t.Fatalf("db %p err %v", d, err)
				}
				return
			}
			if err != nil || d != dbs[tc.want] || hostctx.TenantHostKey(ctx) != tc.want {
				t.Fatalf("db %p err %v host %q", d, err, hostctx.TenantHostKey(ctx))
			}
			if want := map[bool]hostctx.Kind{true: hostctx.KindMain, false: hostctx.KindWorkspace}[tc.want == ""]; hostctx.KindOf(ctx) != want {
				t.Fatalf("kind %v", hostctx.KindOf(ctx))
			}
		})
	}
}

func TestPayloadKeepsItsOtherFields(t *testing.T) {
	ws, _ := workspacePools(t)
	var got map[string]json.RawMessage
	h := ws.JobMiddleware(asynq.HandlerFunc(func(_ context.Context, t *asynq.Task) error {
		got = nil
		return json.Unmarshal(t.Payload(), &got)
	}))
	if err := h.ProcessTask(context.Background(), asynq.NewTask(queue.TypeRunPatch, []byte(`{"hostId":"h1","host":"patch.example.test","packages":["a"],"n":18446744073709551615}`))); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{"hostId": `"h1"`, "host": `""`, "packages": `["a"]`, "n": `18446744073709551615`} {
		if string(got[k]) != want {
			t.Errorf("%s = %s, want %s", k, got[k], want)
		}
	}
}

func TestAWorkspaceThatStopsBetweenLookupAndOpeningIsRefused(t *testing.T) {
	ws, dbs := workspacePools(t)
	delete(dbs, wsAcme)
	mainDB := dbs[""]
	ctx, d, err := queue.ResolveDBForHost(context.Background(), wsAcme, mainDB, ws.Pools())
	if d != nil || !errors.Is(err, asynq.SkipRetry) || !errors.Is(err, engine.ErrWorkspaceNotServed) || hostctx.KindOf(ctx) == hostctx.KindMain {
		t.Fatalf("db %v err %v kind %v", d != nil, err, hostctx.KindOf(ctx))
	}
}
