package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"patchmon-agent/internal/privileged"
)

type oldHelper struct{ seen []privileged.Request }

func (h *oldHelper) Run(_ context.Context, req *privileged.Request, _, _ io.Writer) (json.RawMessage, error) {
	h.seen = append(h.seen, *req)
	if hasRunOptions(req) {
		return nil, &privileged.RemoteError{Code: privileged.ExitBadRequest, Msg: `bad request: malformed request: json: unknown field "autoremove"`}
	}
	return nil, nil
}

func TestAnOldHelperGetsThePatchWithoutRunOptions(t *testing.T) {
	h := &oldHelper{}
	saved := patchRunner
	t.Cleanup(func() { patchRunner = saved })
	patchRunner = func() privileged.Runner { return h }
	req := &privileged.Request{Op: privileged.OpPkgPatch, Manager: "apt", Kind: privileged.KindAll, Autoremove: true, AptLockWaitSeconds: 30}
	var out bytes.Buffer
	if _, err := runPatchRequest(context.Background(), req, writerSink{w: &out}); err != nil {
		t.Fatal(err)
	}
	if len(h.seen) != 2 || hasRunOptions(&h.seen[1]) || !strings.Contains(out.String(), "older than the agent") {
		t.Errorf("requests %+v output %q", h.seen, out.String())
	}
	h.seen = nil
	if _, err := runPatchRequest(context.Background(), &privileged.Request{Op: privileged.OpPkgPatch, Manager: "apt", Kind: privileged.KindAll}, writerSink{w: &out}); err != nil || len(h.seen) != 1 {
		t.Errorf("a request without options is sent once: %v %d", err, len(h.seen))
	}
	h.seen = nil
	out.Reset()
	pinned := &privileged.Request{Op: privileged.OpPkgPatch, Manager: "apt", Kind: privileged.KindNamed, Packages: []string{"openssl"}, Versions: map[string]string{"openssl": "3.0.13-1"}}
	if _, err := runPatchRequest(context.Background(), pinned, writerSink{w: &out}); err == nil || len(h.seen) != 1 || !strings.Contains(out.String(), "cannot install pinned versions") {
		t.Errorf("an old helper must not get a pinned run without its versions: %v, %d requests, %q", err, len(h.seen), out.String())
	}
}
