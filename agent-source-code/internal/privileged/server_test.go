//go:build !windows

package privileged

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type testHelper struct {
	path   string
	calls  atomic.Int32
	cancel context.CancelFunc
	done   chan error
}

// startHelper serves on a short socket path: macOS limits sun_path to 104 bytes.
func startHelper(t *testing.T, policy string, peer uint32, h Handler) *testHelper {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "pmh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	policyPath := filepath.Join(dir, "policy.yaml")
	if policy != "" {
		if err := os.WriteFile(policyPath, []byte(policy), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ln, err := net.Listen("unix", filepath.Join(dir, "h.sock"))
	if err != nil {
		t.Fatal(err)
	}
	th := &testHelper{path: filepath.Join(dir, "h.sock"), done: make(chan error, 1)}
	srv := &Server{
		Handler: func(ctx context.Context, req *Request, g Grant, stdout, stderr io.Writer) (any, error) {
			th.calls.Add(1)
			return h(ctx, req, g, stdout, stderr)
		},
		PolicyPath: policyPath,
		AllowUID:   func(uid uint32) bool { return uid == 0 || uid == 4242 },
		PeerUID:    func(net.Conn) (uint32, error) { return peer, nil },
	}
	ctx, cancel := context.WithCancel(context.Background())
	th.cancel = cancel
	go func() { th.done <- srv.Serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		if err := <-th.done; err != nil {
			t.Logf("helper server stopped: %v", err)
		}
	})
	return th
}

func TestHelperRoundTrip(t *testing.T) {
	th := startHelper(t, "", 4242, func(_ context.Context, req *Request, g Grant, stdout, stderr io.Writer) (any, error) {
		_, _ = io.WriteString(stdout, "hello\n")
		_, _ = io.WriteString(stderr, "warn\n")
		return map[string]any{"manager": req.Manager, "security": g.SecurityOnly}, nil
	})
	var out, errOut bytes.Buffer
	res, err := Client{Path: th.path}.Run(context.Background(),
		&Request{Op: OpPkgPatch, Manager: "dnf", Kind: KindAll}, &out, &errOut)
	if err != nil {
		t.Fatal(err)
	}
	if out.String() != "hello\n" || errOut.String() != "warn\n" {
		t.Fatalf("out=%q err=%q", out.String(), errOut.String())
	}
	var r map[string]any
	if err := json.Unmarshal(res, &r); err != nil || r["manager"] != "dnf" || r["security"] != false {
		t.Fatalf("result %s %v", res, err)
	}
}

func TestHelperRejectsUnknownPeer(t *testing.T) {
	th := startHelper(t, "", 1000, func(context.Context, *Request, Grant, io.Writer, io.Writer) (any, error) {
		return nil, nil
	})
	_, err := Client{Path: th.path}.Run(context.Background(), &Request{Op: OpVersion}, nil, nil)
	var re *RemoteError
	if !errors.As(err, &re) || re.Code != ExitPeerRejected {
		t.Fatalf("err = %v", err)
	}
	if th.calls.Load() != 0 {
		t.Fatal("handler ran for a rejected peer")
	}
}

func TestHelperEnforcesPolicy(t *testing.T) {
	th := startHelper(t, "", 4242, func(context.Context, *Request, Grant, io.Writer, io.Writer) (any, error) {
		return nil, nil
	})
	if err := os.WriteFile(filepath.Join(filepath.Dir(th.path), "policy.yaml"), []byte("mode: report-only\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Client{Path: th.path}.Run(context.Background(), &Request{Op: OpPkgPatch, Manager: "apt", Kind: KindAll}, nil, nil)
	var re *RemoteError
	if !errors.As(err, &re) || re.Code != ExitPolicy {
		t.Fatalf("err = %v", err)
	}
	if th.calls.Load() != 0 {
		t.Fatal("handler ran for a refused request")
	}
}

func TestHelperGrantsSecurityOnly(t *testing.T) {
	var got Grant
	th := startHelper(t, "", 4242, func(_ context.Context, _ *Request, g Grant, _, _ io.Writer) (any, error) {
		got = g
		return nil, nil
	})
	if err := os.WriteFile(filepath.Join(filepath.Dir(th.path), "policy.yaml"), []byte("mode: security-only\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() != 0 {
		t.Skip("a policy file not owned by root is treated as report-only")
	}
	if _, err := (Client{Path: th.path}).Run(context.Background(), &Request{Op: OpPkgPatch, Manager: "dnf", Kind: KindAll}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if !got.SecurityOnly {
		t.Fatal("security-only policy not passed to the handler")
	}
}

func TestHelperRejectsMalformedRequests(t *testing.T) {
	th := startHelper(t, "", 4242, func(context.Context, *Request, Grant, io.Writer, io.Writer) (any, error) {
		return nil, nil
	})
	for _, line := range []string{
		`{"op":"pkg.patch","manager":"apt","kind":"named","packages":["-oAPT::Update::Pre-Invoke::=id"]}`,
		`{"op":"exec","argv":["/bin/sh"]}`,
		strings.Repeat("x", MaxRequestBytes+10),
	} {
		conn, err := net.Dial("unix", th.path)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = conn.Write([]byte(line + "\n"))
		ev := readExit(t, conn)
		_ = conn.Close()
		if ev.Code != ExitBadRequest {
			t.Errorf("%.60s: exit %+v", line, ev)
		}
	}
	if th.calls.Load() != 0 {
		t.Fatal("handler ran for a malformed request")
	}
}

func readExit(t *testing.T, conn net.Conn) Event {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	sc := bufio.NewScanner(conn)
	for sc.Scan() {
		var ev Event
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			t.Fatal(err)
		}
		if ev.T == EventExit {
			return ev
		}
	}
	t.Fatalf("no exit event: %v", sc.Err())
	return Event{}
}

func TestHelperCancellationKeepsTrailingOutput(t *testing.T) {
	started := make(chan struct{})
	var once sync.Once
	th := startHelper(t, "", 4242, func(ctx context.Context, _ *Request, _ Grant, stdout, _ io.Writer) (any, error) {
		once.Do(func() { close(started) })
		<-ctx.Done()
		_, _ = io.WriteString(stdout, "rolled back\n")
		return nil, errors.New("interrupted")
	})
	ctx, cancel := context.WithCancel(context.Background())
	var out bytes.Buffer
	errCh := make(chan error, 1)
	go func() {
		_, err := Client{Path: th.path}.Run(ctx, &Request{Op: OpPkgPatch, Manager: "apt", Kind: KindAll}, &out, nil)
		errCh <- err
	}()
	<-started
	cancel()
	select {
	case err := <-errCh:
		var re *RemoteError
		if !errors.As(err, &re) || re.Msg != "interrupted" || !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want the remote error joined with context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("client did not return after cancel")
	}
	if out.String() != "rolled back\n" {
		t.Fatalf("output after cancel lost: %q", out.String())
	}
}

func TestHelperIdleExit(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "pmh")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	ln, err := net.Listen("unix", filepath.Join(dir, "h.sock"))
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{IdleExit: time.Second, AllowUID: func(uint32) bool { return true }}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(context.Background(), ln) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("helper did not exit when idle")
	}
}

func TestClientReportsMissingHelper(t *testing.T) {
	_, err := Client{Path: "/tmp/patchmon-no-such-helper.sock"}.Run(context.Background(), &Request{Op: OpVersion}, nil, nil)
	if !errors.Is(err, ErrHelperUnavailable) {
		t.Fatalf("err = %v", err)
	}
}

func TestHelperMapsUntrustedContentToItsExitCode(t *testing.T) {
	th := startHelper(t, "", 4242, func(context.Context, *Request, Grant, io.Writer, io.Writer) (any, error) {
		return nil, fmt.Errorf("%w: legacy datastream", ErrUntrustedContent)
	})
	_, err := Client{Path: th.path}.Run(context.Background(), &Request{Op: OpOscapScan}, nil, nil)
	var re *RemoteError
	if !errors.As(err, &re) || re.Code != ExitUntrusted {
		t.Fatalf("err = %v, want exit %d", err, ExitUntrusted)
	}
}

func TestHelperPassesTheCleanupVerdict(t *testing.T) {
	var got Grant
	h := func(_ context.Context, _ *Request, g Grant, _, _ io.Writer) (any, error) {
		got = g
		return nil, nil
	}
	req := &Request{Op: OpPkgPatch, Manager: "apt", Kind: KindAll, DryRun: true, CleanCache: true, Autoremove: true, Purge: true}
	th := startHelper(t, "", 4242, h)
	if _, err := (Client{Path: th.path}).Run(context.Background(), req, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got.CleanupRefusal != "" || !strings.Contains(got.PurgeRefusal, "allow_package_purge") {
		t.Errorf("no policy.yaml allows cleanup but not purge, got %q %q", got.CleanupRefusal, got.PurgeRefusal)
	}
	th = startHelper(t, "mode: report-only\n", 4242, h)
	if _, err := (Client{Path: th.path}).Run(context.Background(), req, nil, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.CleanupRefusal, "report-only") {
		t.Errorf("report-only must refuse cleanup, got %q", got.CleanupRefusal)
	}
}

func TestOnlyAPatchIsWaitedForAfterACancel(t *testing.T) {
	for op, req := range map[string]*Request{
		OpPkgPatch:   {Op: OpPkgPatch, Manager: "apt", Kind: KindAll},
		OpPkgRefresh: {Op: OpPkgRefresh, Manager: "apt"},
	} {
		h := startHelper(t, "", 4242, func(ctx context.Context, _ *Request, _ Grant, stdout, _ io.Writer) (any, error) {
			_, _ = io.WriteString(stdout, "started")
			<-ctx.Done()
			time.Sleep(400 * time.Millisecond)
			_, _ = io.WriteString(stdout, " finished")
			return nil, errors.New("stopped")
		})
		client := Client{Path: h.path, CancelGrace: 50 * time.Millisecond}
		ctx, cancel := context.WithCancel(context.Background())
		var out strings.Builder
		_, err := client.Run(ctx, req, writerFunc(func(p []byte) (int, error) {
			cancel()
			return out.Write(p)
		}), io.Discard)
		cancel()
		var remote *RemoteError
		if waited := errors.As(err, &remote) && strings.HasSuffix(out.String(), " finished"); waited != (op == OpPkgPatch) {
			t.Errorf("%s: waited = %v (%v, %q)", op, waited, err, out.String())
		}
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }
