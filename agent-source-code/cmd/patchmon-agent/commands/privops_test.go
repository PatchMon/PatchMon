package commands

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"testing"

	"patchmon-agent/internal/privileged"
	"patchmon-agent/pkg/models"
)

func TestDNFUpgradeArgs(t *testing.T) {
	cases := []struct {
		dryRun, security bool
		skip             string
		names            []string
		want             []string
	}{
		{false, false, "", nil, []string{"upgrade", "-y"}},
		{true, false, "", nil, []string{"upgrade", "--assumeno"}},
		{false, true, "--nobest", nil, []string{"upgrade", "-y", "--security", "--nobest"}},
		{true, false, "--skip-broken", nil, []string{"upgrade", "--assumeno", "--skip-broken"}},
		{false, true, "", []string{"bash"}, []string{"upgrade", "-y", "--security", "bash"}},
		{true, true, "", []string{"bash", "openssl"}, []string{"upgrade", "--assumeno", "--security", "bash", "openssl"}},
	}
	for _, c := range cases {
		if got := dnfUpgradeArgs(c.dryRun, c.security, c.skip, c.names); !reflect.DeepEqual(got, c.want) {
			t.Errorf("dnfUpgradeArgs(%v,%v,%q,%v) = %v", c.dryRun, c.security, c.skip, c.names, got)
		}
	}
}

func TestNewPatchRequestForHelperDropsNamesOnPatchAll(t *testing.T) {
	prev := useHelper
	t.Cleanup(func() { useHelper = prev })

	useHelper = func() bool { return true }
	req := newPatchRequest("apt", "patch_all", []string{"ignored"}, false, true)
	if req.Kind != privileged.KindAll || req.Packages != nil || !req.AptDisableRetries {
		t.Fatalf("%+v", req)
	}
	if err := req.Validate(); err != nil {
		t.Fatal(err)
	}

	useHelper = func() bool { return false }
	req = newPatchRequest("pkg", "patch_all", []string{"freebsd-base"}, false, false)
	if !reflect.DeepEqual(req.Packages, []string{"freebsd-base"}) {
		t.Fatal("in-process request must keep package names exactly as before")
	}
	if patchTypeOf(newPatchRequest("apt", "patch_package", []string{"x"}, false, false)) != "patch_package" {
		t.Fatal("patch type lost")
	}
}

type scriptedRunner struct {
	replies []error
	calls   int
}

func (s *scriptedRunner) Run(context.Context, *privileged.Request, io.Writer, io.Writer) (json.RawMessage, error) {
	err := s.replies[s.calls]
	s.calls++
	if err != nil {
		return nil, err
	}
	return json.RawMessage(`{"profile_name":"cis","status":"completed"}`), nil
}

func TestUntrustedContentTriggersRefreshAndRetry(t *testing.T) {
	prev := refreshSSGContent
	t.Cleanup(func() { refreshSSGContent = prev })
	refreshes := 0
	refreshSSGContent = func() error { refreshes++; return nil }

	r := &scriptedRunner{replies: []error{&privileged.RemoteError{Code: privileged.ExitUntrusted, Msg: "untrusted"}, nil}}
	scan, err := helperComplianceOps{runner: r}.OpenSCAPScan(context.Background(), &models.ComplianceScanOptions{ProfileID: "cis"})
	if err != nil || scan.Status != "completed" || refreshes != 1 || r.calls != 2 {
		t.Fatalf("scan=%+v err=%v refreshes=%d calls=%d", scan, err, refreshes, r.calls)
	}

	r = &scriptedRunner{replies: []error{&privileged.RemoteError{Code: privileged.ExitUntrusted, Msg: "untrusted"}}}
	refreshSSGContent = func() error { refreshes++; return errors.New("no signed content") }
	if _, err := (helperComplianceOps{runner: r}).OpenSCAPScan(context.Background(), &models.ComplianceScanOptions{}); err == nil || r.calls != 1 {
		t.Fatalf("err=%v calls=%d", err, r.calls)
	}

	r = &scriptedRunner{replies: []error{&privileged.RemoteError{Code: privileged.ExitPolicy, Msg: "policy"}}}
	before := refreshes
	if _, err := (helperComplianceOps{runner: r}).OpenSCAPScan(context.Background(), &models.ComplianceScanOptions{}); err == nil || refreshes != before {
		t.Fatal("a policy refusal triggered a content refresh")
	}
}
