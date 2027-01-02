package vuln

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"testing"
)

type ctxKey struct{}

type fakeGate struct {
	on      map[string]bool
	err     error
	calls   int
	gotCtx  context.Context
	gotHost []string
}

func (f *fakeGate) VulnScanningEnabled(ctx context.Context, hostID string) (bool, error) {
	f.calls++
	f.gotCtx = ctx
	f.gotHost = append(f.gotHost, hostID)
	if f.err != nil {
		return false, f.err
	}
	return f.on[hostID], nil
}

func (f *fakeGate) VulnScanningEnabledFor(ctx context.Context, hostIDs []string) (map[string]bool, error) {
	f.calls++
	f.gotCtx = ctx
	f.gotHost = append(f.gotHost, hostIDs...)
	if f.err != nil {
		return nil, f.err
	}
	out := map[string]bool{}
	for _, id := range hostIDs {
		if f.on[id] {
			out[id] = true
		}
	}
	return out, nil
}

func TestIngestGate(t *testing.T) {
	ctx := context.WithValue(context.Background(), ctxKey{}, "request")
	for name, tc := range map[string]struct {
		gate   *fakeGate
		status int
	}{
		"nil gate":    {nil, 0},
		"enabled":     {&fakeGate{on: map[string]bool{"h1": true}}, 0},
		"disabled":    {&fakeGate{on: map[string]bool{}}, http.StatusForbidden},
		"gate errors": {&fakeGate{on: map[string]bool{"h1": true}, err: errors.New("db down")}, http.StatusServiceUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			var status int
			if tc.gate == nil {
				status, _ = ingestGate(ctx, nil, "h1")
			} else {
				status, _ = ingestGate(ctx, tc.gate, "h1")
				if tc.gate.gotCtx != ctx {
					t.Fatal("gate was not called with the request context")
				}
			}
			if status != tc.status {
				t.Fatalf("status = %d, want %d", status, tc.status)
			}
		})
	}
}

func TestScanGateReasons(t *testing.T) {
	ctx := context.WithValue(context.Background(), ctxKey{}, "request")
	ids := []string{"on", "off", "unknown"}

	g := &fakeGate{on: map[string]bool{"on": true}}
	got := scanGateReasons(ctx, g, ids)
	if want := map[string]string{"off": "policy_off", "unknown": "policy_off"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("reasons = %v, want %v", got, want)
	}
	if g.calls != 1 || g.gotCtx != ctx || !reflect.DeepEqual(g.gotHost, ids) {
		t.Fatalf("calls = %d hosts = %v: want one batch call with the request context", g.calls, g.gotHost)
	}

	g = &fakeGate{on: map[string]bool{"on": true}, err: errors.New("db down")}
	got = scanGateReasons(ctx, g, ids)
	if want := map[string]string{"on": "policy_error", "off": "policy_error", "unknown": "policy_error"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("reasons on error = %v, want %v", got, want)
	}

	if got := scanGateReasons(ctx, nil, ids); len(got) != 0 {
		t.Fatalf("nil gate skipped %v", got)
	}
	g = &fakeGate{}
	if got := scanGateReasons(ctx, g, nil); len(got) != 0 || g.calls != 0 {
		t.Fatalf("no hosts: reasons = %v calls = %d", got, g.calls)
	}
}
