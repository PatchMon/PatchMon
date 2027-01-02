//go:build !windows

package privileged

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"
)

func TestHelperRebootDoesNotHoldASlot(t *testing.T) {
	release, others := make(chan struct{}), make(chan struct{})
	th := startHelper(t, "", 4242, func(ctx context.Context, req *Request, _ Grant, _, _ io.Writer) (any, error) {
		wait := others
		if req.Op == OpSystemReboot {
			wait = release
		}
		if req.Op != OpVersion {
			select {
			case <-wait:
			case <-ctx.Done():
			}
		}
		return nil, nil
	})
	first := make(chan error, 1)
	go func() {
		_, err := Client{Path: th.path}.Run(context.Background(), &Request{Op: OpSystemReboot, DelaySeconds: 60}, nil, nil)
		first <- err
	}()
	deadline := time.Now().Add(5 * time.Second)
	for th.calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	_, err := Client{Path: th.path}.Run(context.Background(), &Request{Op: OpSystemReboot}, nil, nil)
	var remote *RemoteError
	if !errors.As(err, &remote) || remote.Code != ExitBusy {
		t.Fatalf("second pending reboot: %v, want ExitBusy", err)
	}
	results := make(chan error, MaxConcurrent)
	for range MaxConcurrent {
		go func() {
			_, err := Client{Path: th.path}.Run(context.Background(), &Request{Op: OpMachineID}, nil, nil)
			results <- err
		}()
	}
	for th.calls.Load() < int32(1+MaxConcurrent) && time.Now().Before(deadline.Add(5*time.Second)) {
		time.Sleep(10 * time.Millisecond)
	}
	close(others)
	for range MaxConcurrent {
		if err := <-results; err != nil {
			t.Fatalf("a pending reboot must not take one of the %d request slots: %v", MaxConcurrent, err)
		}
	}
	close(release)
	if err := <-first; err != nil {
		t.Fatalf("pending reboot: %v", err)
	}
	if _, err := (Client{Path: th.path}).Run(context.Background(), &Request{Op: OpSystemReboot}, nil, nil); err != nil {
		t.Fatalf("a reboot after the first finished: %v", err)
	}
}

func TestHelperMapsLatePolicyRefusal(t *testing.T) {
	th := startHelper(t, "", 4242, func(context.Context, *Request, Grant, io.Writer, io.Writer) (any, error) {
		return nil, fmt.Errorf("%w: allow_reboot: false", ErrRefusedByPolicy)
	})
	_, err := Client{Path: th.path}.Run(context.Background(), &Request{Op: OpSystemReboot}, nil, nil)
	var remote *RemoteError
	if !errors.As(err, &remote) || remote.Code != ExitPolicy {
		t.Fatalf("got %v, want ExitPolicy", err)
	}
}

func TestHelperReportsCancelledReboot(t *testing.T) {
	var gotPath string
	th := startHelper(t, "", 4242, func(_ context.Context, _ *Request, g Grant, _, _ io.Writer) (any, error) {
		gotPath = g.PolicyPath
		return nil, fmt.Errorf("%w: context canceled", ErrRebootCancelled)
	})
	_, err := Client{Path: th.path}.Run(context.Background(), &Request{Op: OpSystemReboot}, nil, nil)
	var remote *RemoteError
	if !errors.As(err, &remote) || remote.Code != ExitCancelled {
		t.Fatalf("got %v, want ExitCancelled", err)
	}
	if gotPath == "" {
		t.Fatal("the helper must pass the policy path it checked to the handler")
	}
}
