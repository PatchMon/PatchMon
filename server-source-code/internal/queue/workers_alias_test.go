package queue

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/hibiken/asynq"
)

func aliasPoolCache(t *testing.T, aliases ...string) (*hostctx.PoolCache, *database.DB, *database.DB) {
	reg := hostctxtest.Registry(t,
		&hostctx.Entry{ID: "c1", Host: "ctx1.example.test", DatabaseURL: "postgresql://u:p@127.0.0.1:1/one", Aliases: aliases},
		&hostctx.Entry{ID: "c2", Host: "ctx2.example.test", DatabaseURL: "postgresql://u:p@127.0.0.1:1/two"},
	)
	db1, db2 := &database.DB{}, &database.DB{}
	return hostctxtest.PoolCache(reg, map[string]*database.DB{"ctx1.example.test": db1, "ctx2.example.test": db2}), db1, db2
}

func TestResolveDBForHostTreatsACustomDomainAsItsContext(t *testing.T) {
	pc, db1, db2 := aliasPoolCache(t, "patch.customer.test")
	def := &database.DB{}

	for _, host := range []string{"ctx1.example.test", "patch.customer.test", "PATCH.customer.test"} {
		ctx, d, err := resolveDBForHost(context.Background(), host, def, pc)
		if err != nil || d != db1 {
			t.Fatalf("%q: db=%p err=%v", host, d, err)
		}
		if got := hostctx.TenantHostKey(ctx); got != "ctx1.example.test" {
			t.Fatalf("%q: worker identity %q", host, got)
		}
		if got := hostctx.TenantKey(ctx, "k"); got != "t:ctx1.example.test:k" {
			t.Fatalf("%q: worker key %q", host, got)
		}
	}

	ctx, d, err := resolveDBForHost(context.Background(), "ctx2.example.test", def, pc)
	if err != nil || d != db2 || hostctx.TenantHostKey(ctx) != "ctx2.example.test" {
		t.Fatalf("other context: db=%p err=%v", d, err)
	}

	ctx, d, err = resolveDBForHost(context.Background(), "gone.customer.test", def, pc)
	if d != nil || !errors.Is(err, asynq.SkipRetry) || hostctx.TenantHostKey(ctx) != "" {
		t.Fatalf("unknown host must return nil DB and SkipRetry, got db=%v err=%v", d, err)
	}
}

func TestResolveDBForHostWithoutCustomDomainsKeepsThePayloadHost(t *testing.T) {
	pc, db1, _ := aliasPoolCache(t)
	ctx, d, err := resolveDBForHost(context.Background(), "CTX1.example.test", nil, pc)
	if err != nil || d != db1 || hostctx.TenantHostKey(ctx) != "CTX1.example.test" {
		t.Fatalf("db=%p err=%v identity=%q", d, err, hostctx.TenantHostKey(ctx))
	}
	_, d, err = resolveDBForHost(context.Background(), "patch.customer.test", nil, pc)
	if d != nil || !errors.Is(err, asynq.SkipRetry) {
		t.Fatalf("a hostname with no active row must not resolve, got db=%v err=%v", d, err)
	}
}

func TestCanonicalPayloadHost(t *testing.T) {
	pc, _, _ := aliasPoolCache(t, "patch.customer.test")

	in := asynq.NewTask(TypeRunPatch, []byte(`{"hostId":"h1","host":"patch.customer.test","packages":["a","b"],"n":18446744073709551615}`))
	out := withCanonicalPayloadHost(in, pc)
	if out.Type() != TypeRunPatch {
		t.Fatalf("type %q", out.Type())
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(out.Payload(), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"hostId": `"h1"`, "host": `"ctx1.example.test"`, "packages": `["a","b"]`, "n": `18446744073709551615`}
	if len(got) != len(want) {
		t.Fatalf("payload %s", out.Payload())
	}
	for k, v := range want {
		if string(got[k]) != v {
			t.Fatalf("%s = %s, want %s", k, got[k], v)
		}
	}

	for name, task := range map[string]*asynq.Task{
		"sign-up hostname":  asynq.NewTask(TypeRunPatch, []byte(`{"host":"ctx1.example.test","hostId":"h1"}`)),
		"other case":        asynq.NewTask(TypeRunPatch, []byte(`{"host":"CTX1.example.test"}`)),
		"unknown host":      asynq.NewTask(TypeRunPatch, []byte(`{"host":"gone.customer.test"}`)),
		"no host":           asynq.NewTask(TypeRunPatch, []byte(`{"hostId":"h1"}`)),
		"empty":             asynq.NewTask(TypeRunPatch, nil),
		"not an object":     asynq.NewTask(TypeRunPatch, []byte(`["patch.customer.test"]`)),
		"host not a string": asynq.NewTask(TypeRunPatch, []byte(`{"host":{"name":"patch.customer.test"}}`)),
	} {
		if withCanonicalPayloadHost(task, pc) != task {
			t.Errorf("%s: task must pass through untouched", name)
		}
	}
	if withCanonicalPayloadHost(in, nil) != in {
		t.Error("single-context: task must pass through untouched")
	}

	var seen string
	h := canonicalPayloadHost(pc)(asynq.HandlerFunc(func(_ context.Context, t *asynq.Task) error {
		seen = tenantHostFromPayload(t.Payload())
		return nil
	}))
	if err := h.ProcessTask(context.Background(), in); err != nil || seen != "ctx1.example.test" {
		t.Fatalf("handler saw %q, err %v", seen, err)
	}
}

func TestForEachDBRunsOncePerContext(t *testing.T) {
	pc, db1, db2 := aliasPoolCache(t, "patch.customer.test", "second.customer.test")
	calls := map[string]int{}
	forEachDB(context.Background(), nil, pc, func(ctx context.Context, d *database.DB, host string) {
		if host == "" {
			return
		}
		calls[host]++
		if (host == "ctx1.example.test" && d != db1) || (host == "ctx2.example.test" && d != db2) {
			t.Errorf("%s got the wrong database", host)
		}
		if hostctx.TenantHostKey(ctx) != host {
			t.Errorf("%s ran as %q", host, hostctx.TenantHostKey(ctx))
		}
	})
	if len(calls) != 2 || calls["ctx1.example.test"] != 1 || calls["ctx2.example.test"] != 1 {
		t.Fatalf("calls = %v", calls)
	}
}

func TestMuxRunsHandlersUnderTheSignUpHostname(t *testing.T) {
	pc, db1, _ := aliasPoolCache(t, "patch.customer.test")
	var sweptHost, identity string
	var sweptDB *database.DB
	mux := Mux(MuxOpts{PoolCache: pc, PolicySweep: func(ctx context.Context, d *database.DB, contextHost, _ string) error {
		sweptHost, sweptDB, identity = contextHost, d, hostctx.TenantHostKey(ctx)
		return nil
	}})
	task, err := NewPolicySchedulerHostTask("patch.customer.test", "h1")
	if err != nil {
		t.Fatal(err)
	}
	if err := mux.ProcessTask(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	if sweptHost != "ctx1.example.test" || identity != "ctx1.example.test" || sweptDB != db1 {
		t.Fatalf("handler ran as %q (payload host %q) on db %p", identity, sweptHost, sweptDB)
	}
}
