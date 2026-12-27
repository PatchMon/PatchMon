package commands

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"runtime"
	"strings"
	"testing"

	"patchmon-agent/internal/packages"
	"patchmon-agent/internal/privileged"
	"patchmon-agent/pkg/models"
)

const testRunID = "11111111-1111-4111-8111-111111111111"

type patchCounter struct{ calls int }

func (r *patchCounter) Run(context.Context, *privileged.Request, io.Writer, io.Writer) (json.RawMessage, error) {
	r.calls++
	return nil, nil
}

func rootAgent(t *testing.T, policy string) {
	t.Helper()
	pol, warnings := privileged.ParsePolicy([]byte(policy))
	prevHelper, prevLoad, prevRead := useHelper, loadHostPolicy, readHostPolicyFile
	readHostPolicyFile = func() error { return nil }
	useHelper = func() bool { return false }
	loadHostPolicy = func() (privileged.Policy, []string) { return pol, warnings }
	t.Cleanup(func() { useHelper, loadHostPolicy, readHostPolicyFile = prevHelper, prevLoad, prevRead })
}

func TestPatchRunOnARootAgentObeysReportOnly(t *testing.T) {
	mu, posts := fakeOutputServer(t)
	rootAgent(t, "mode: report-only\n")
	runner := &patchCounter{}
	prev := patchRunner
	patchRunner = func() privileged.Runner { return runner }
	t.Cleanup(func() { patchRunner = prev })

	err := runPatch(testRunID, "patch_all", nil, false, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "report-only") {
		t.Fatalf("runPatch = %v, want the policy's refusal", err)
	}
	if runner.calls != 0 {
		t.Fatal("the patch ran despite mode: report-only")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(*posts) != 1 || (*posts)[0].Stage != "failed" || !strings.Contains((*posts)[0].ErrorMessage, "patching was refused. Nothing was changed") {
		t.Fatalf("posts = %+v, want one failed report with the policy's text", *posts)
	}
}

func TestWindowsPatchRunObeysHostPolicy(t *testing.T) {
	all := packages.WindowsPatchRequest{PatchAll: true, IncludeUpdates: true}
	dry := all
	dry.DryRun = true
	for name, tc := range map[string]struct {
		policy string
		req    packages.WindowsPatchRequest
		runs   bool
	}{
		"report-only":          {"mode: report-only\n", all, false},
		"report-only, dry run": {"mode: report-only\n", dry, true},
		"security-only":        {"mode: security-only\n", all, false},
		"does not parse":       {"mode: [\n", all, false},
	} {
		t.Run(name, func(t *testing.T) {
			mu, posts := fakeOutputServer(t)
			rootAgent(t, tc.policy)
			ran := false
			runWindowsPatch = func(context.Context, context.Context, packages.WindowsPatchRequest, packages.WindowsPatchHooks, func() []models.Package) packages.WindowsPatchResult {
				ran = true
				return packages.WindowsPatchResult{Stage: "failed", ErrorMessage: "the fake runner ran"}
			}
			_ = runPatchWindows(testRunID, tc.req, "")
			if ran != tc.runs {
				t.Fatalf("ran = %v, want %v", ran, tc.runs)
			}
			if tc.runs {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if len(*posts) != 1 || (*posts)[0].Stage != "failed" || !strings.Contains((*posts)[0].ErrorMessage, "host policy is") {
				t.Fatalf("posts = %+v, want one failed report with the policy's text", *posts)
			}
		})
	}
}

func TestCacheRefreshOnARootAgentObeysReportOnly(t *testing.T) {
	fakeOutputServer(t)
	rootAgent(t, "mode: report-only\n")
	c := cacheRefreshConfig()
	if c.Refresher == nil {
		t.Fatal("the package cache would be refreshed in process despite mode: report-only")
	}
	if err := c.Refresher(t.Context(), "apt"); err == nil || !strings.Contains(err.Error(), "package cache refresh was refused") {
		t.Fatalf("refresh = %v, want the policy's refusal", err)
	}
	for _, policy := range []string{"mode: full\n", "mode: security-only\n"} {
		rootAgent(t, policy)
		if cacheRefreshConfig().Refresher != nil {
			t.Fatalf("%q must leave the refresh to the package manager code", policy)
		}
	}
}

func TestLocalRunnerObeysHostPolicy(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows runs do not use the runner")
	}
	req := &privileged.Request{Op: privileged.OpPkgPatch, Manager: "dnf", Kind: privileged.KindAll}
	run := func() (privileged.Grant, bool, error) {
		var got privileged.Grant
		ran := false
		l := privRunner().(privileged.Local)
		l.Handler = func(_ context.Context, _ *privileged.Request, g privileged.Grant, _, _ io.Writer) (any, error) {
			got, ran = g, true
			return nil, nil
		}
		_, err := l.Run(t.Context(), req, nil, nil)
		return got, ran, err
	}

	rootAgent(t, "mode: report-only\n")
	if _, ran, err := run(); ran || err == nil {
		t.Fatalf("report-only: ran=%v err=%v", ran, err)
	}
	rootAgent(t, "mode: security-only\n")
	if g, ran, err := run(); !ran || err != nil || !g.SecurityOnly {
		t.Fatalf("security-only on dnf: ran=%v err=%v grant=%+v, want a security-only run", ran, err, g)
	}
	req.Manager = "apt"
	if _, ran, err := run(); ran || err == nil {
		t.Fatalf("security-only on apt: ran=%v err=%v", ran, err)
	}
	rootAgent(t, "")
	loadHostPolicy = func() (privileged.Policy, []string) { return privileged.DefaultPolicy(), nil }
	if g, ran, err := run(); !ran || err != nil || g.SecurityOnly {
		t.Fatalf("no policy.yaml: ran=%v err=%v grant=%+v", ran, err, g)
	}
}

func TestRefusalOfAnUntrustedPolicyNamesFileReasonAndFix(t *testing.T) {
	t.Setenv("ProgramData", `C:\ProgramData`)
	refusal := privileged.ReportOnlyPolicy().CheckLocal(&privileged.Request{Op: privileged.OpPkgPatch})
	for goos, tc := range map[string]struct{ warning, file, reason, fix string }{
		"freebsd": {"/etc/patchmon/policy.yaml is not owned by root; treating as report-only", "/etc/patchmon/policy.yaml", "is not owned by root. To fix", "as root replace it with a copy only root can write: sh -c 'cd /etc/patchmon && umask 022 && d=$(mktemp -d .policy.XXXXXX) && cat policy.yaml > \"$d/policy.yaml\" && mv \"$d/policy.yaml\" policy.yaml && rmdir \"$d\"'. Then"},
		"darwin":  {"/etc/patchmon/policy.yaml is a symlink; treating as report-only", "/etc/patchmon/policy.yaml", "is a symlink. To fix", "remove it as root and create it again"},
		"linux":   {"policy does not parse (yaml: line 1); treating as report-only", "/etc/patchmon/policy.yaml", "policy does not parse (yaml: line 1). To fix", "correct its settings"},
		"windows": {"the PatchMon data directory is not locked down by the current installer; treating policy.yaml as report-only until the installer is run again", `C:\ProgramData\PatchMon\policy.yaml`, "not locked down by the current installer. To fix", "save a copy of it, run the PatchMon install command again, and put the file back if it is missing. Then try again"},
	} {
		got := localRefusalText(goos, privileged.ReportOnlyPolicy(), []string{tc.warning}, refusal)
		for _, want := range []string{"patching was refused. Nothing was changed", tc.file, "Reason: ", tc.reason, tc.fix} {
			if !strings.Contains(got, want) {
				t.Errorf("%s: %q lacks %q", goos, got, want)
			}
		}
		if goos == "windows" && strings.Contains(got, "/etc/patchmon") {
			t.Errorf("the Windows text names a Linux path: %q", got)
		}
	}
	written, _ := privileged.ParsePolicy([]byte("mode: report-only\n"))
	if got := localRefusalText("linux", written, nil, refusal); strings.Contains(got, "does not trust") {
		t.Errorf("a trusted file must not be called untrusted: %q", got)
	}
}

func TestDiagnosticsSayWhatThePolicyMeansForPatchRuns(t *testing.T) {
	for name, tc := range map[string]struct{ policy, want string }{
		"full":           {"mode: full\nunknown_key: 1\n", "Mode: full\n  Patch runs: allowed\n  Warning: policy key \"unknown_key\""},
		"report-only":    {"mode: report-only\n", "Mode: report-only\n  Patch runs: refused: host policy is report-only"},
		"does not parse": {"mode: [\n", "Patch runs: refused: host policy is report-only"},
	} {
		t.Run(name, func(t *testing.T) {
			rootAgent(t, tc.policy)
			got := hostPolicyReport()
			if !strings.Contains(got, tc.want) || !strings.Contains(got, hostPolicyFile(runtime.GOOS)) {
				t.Fatalf("report:\n%s\nwant %q", got, tc.want)
			}
			if name == "does not parse" && !strings.Contains(got, "To fix it") {
				t.Fatalf("the report names no fix:\n%s", got)
			}
		})
	}
	rootAgent(t, "")
	loadHostPolicy = func() (privileged.Policy, []string) { return privileged.DefaultPolicy(), nil }
	if got := hostPolicyReport(); !strings.Contains(got, "does not exist") || !strings.Contains(got, "Patch runs: allowed") {
		t.Fatalf("without a file:\n%s", got)
	}
}

func TestDiagnosticsAskForRootWhereTheUserMayNotReadThePolicy(t *testing.T) {
	rootAgent(t, "")
	loadHostPolicy = func() (privileged.Policy, []string) {
		return privileged.ReportOnlyPolicy(), []string{"cannot stat /etc/patchmon/policy.yaml (permission denied); treating as report-only"}
	}
	readHostPolicyFile = func() error { return &fs.PathError{Op: "open", Path: "policy.yaml", Err: fs.ErrPermission} }
	got := hostPolicyReport()
	if !strings.Contains(got, "Run this command as ") || strings.Contains(got, "does not trust") || strings.Contains(got, "To fix it") || strings.Contains(got, "sh -c") {
		t.Fatalf("report:\n%s", got)
	}
}
