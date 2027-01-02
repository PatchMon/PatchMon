package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/hibiken/asynq"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policysched"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// CreatePolicyRun creates and queues a policy schedule's run through the same path as a manual trigger:
// patch_all, patch_package over run.Packages for a rollout ring, or over the host's security updates for
// scope security. ctx must carry the run's context. It returns policysched.ErrOpenRun when the host is
// busy and a *policysched.RefusedError when the run is refused for a reason a retry will not fix.
func (h *PatchingHandler) CreatePolicyRun(ctx context.Context, run policysched.Run) (string, error) {
	host, err := h.hosts.GetByID(ctx, run.HostID)
	if err != nil {
		return "", err
	}
	if host == nil {
		return "", &policysched.RefusedError{Reason: "host not found"}
	}
	if zypperTransactional(host) {
		return "", &policysched.RefusedError{Reason: transactionalRefusal, Structural: true}
	}
	body := triggerBody{PatchType: "patch_all", RebootPolicy: run.RebootPolicy, PendingApproval: run.PendingApproval}
	snapshot := run.Snapshot()
	var versions []byte
	if len(run.Packages) > 0 {
		if store.RefusesSelectedPatch(host.PackageManager, "patch_package") {
			return "", &policysched.RefusedError{Reason: store.PacmanSelectedPatchUnsupported, Structural: true}
		}
		if zypperRolling(host) {
			return "", &policysched.RefusedError{Reason: rollingSelectedRefusal, Structural: true}
		}
		names, err := h.patchableNames(ctx, host, run.Packages)
		if err != nil {
			return "", err
		}
		if remaining := len(names) - maxPatchTargets; remaining > 0 {
			names = names[:maxPatchTargets]
			snapshot = withSnapshotKeys(snapshot, map[string]any{"packages_capped": true, "packages_remaining": remaining})
			slog.Info("policy run: packages capped", "host_id", host.ID, "rollout_id", run.RolloutID, "ring", run.Ring, "remaining", remaining)
		}
		body.PatchType, body.PackageNames = "patch_package", names
		if versions, err = pinnedVersions(host, names, run.PackageVersions); err != nil {
			return "", err
		}
	} else if run.Security {
		names, remaining, err := h.securityTargets(ctx, host)
		if err != nil {
			return "", err
		}
		body.PatchType, body.PackageNames = "patch_package", names
		if remaining > 0 {
			snapshot = withSnapshotKeys(snapshot, map[string]any{"security_updates_capped": true, "security_updates_remaining": remaining})
		}
	}
	if e := body.validate(); e != nil {
		return "", &policysched.RefusedError{Reason: runRequestErrorMessage(e)}
	}
	runOptions := run.RunOptions
	if runOptions != nil && (store.IsWindowsOSType(host.OSType) || isMacOSHost(host)) {
		runOptions = nil
		snapshot = withSnapshotKeys(snapshot, map[string]any{"run_options_ignored": store.RunOptionsNotOnPlatform})
	}
	var batchID *string
	if run.BatchID != "" {
		batchID = &run.BatchID
	}
	var claim *store.PolicyClaim
	if run.RunID != "" {
		claim = &store.PolicyClaim{PolicyID: run.PolicyID, FireAt: run.FireAt, RolloutHostID: run.RolloutHostID}
	}
	out, e := h.createRun(ctx, host, &body, batchID, run.Stagger, runOrigin{by: run.RequestedBy, contextHost: run.ContextHost,
		fixed: &fixedRunTiming{runID: run.RunID, claim: claim, delay: run.Delay, policyName: run.PolicyName, snapshot: snapshot,
			deadline: dispatchDeadline(run), runOptions: runOptions, packageVersions: versions}})
	if e != nil {
		switch {
		case e.notReady != nil:
			return "", &policysched.NotReadyError{Code: e.notReady.Code, Reason: e.notReady.Message(false), Waits: e.notReady.Waits()}
		case e.Status == http.StatusConflict && e.Body["code"] == policyClaimLostCode:
			return "", policysched.ErrClaimLost
		case e.Status == http.StatusConflict:
			return "", policysched.ErrOpenRun
		case e.Status >= 400 && e.Status < 500:
			return "", &policysched.RefusedError{Reason: runRequestErrorMessage(e)}
		}
		return "", fmt.Errorf("policy run failed (%d): %s", e.Status, runRequestErrorMessage(e))
	}
	return out.PatchRunID, nil
}

const policyClaimLostCode = "policy_claim_lost"

// Refusals for a security-scoped run.
const (
	securityRollingRefusal  = "Rolling openSUSE releases (Tumbleweed, Slowroll) are only updated with zypper dist-upgrade, so PatchMon cannot patch only their security updates. Use a policy with scope all."
	securityMacOSRefusal    = "None of this macOS host's pending updates are flagged as security updates."
	securityNoTargetRefusal = "None of this host's security updates can be patched individually."
	transactionalRefusal    = "This host is updated with transactional-update (MicroOS, Leap Micro, SUSE Linux Micro), which PatchMon does not run yet."
	rollingSelectedRefusal  = "Rolling openSUSE releases (Tumbleweed, Slowroll) are only updated with zypper dist-upgrade, so PatchMon cannot patch selected packages on them."
	pinRefusal              = "This rollout run must install the exact versions an earlier ring verified, and not every package has a version this host's package manager can pin."
)

// securityTargets returns the first maxPatchTargets security updates by name that the host can patch
// individually, and how many more there are.
func (h *PatchingHandler) securityTargets(ctx context.Context, host *models.Host) ([]string, int, error) {
	if store.RefusesSelectedPatch(host.PackageManager, "patch_package") {
		return nil, 0, &policysched.RefusedError{Reason: store.PacmanSelectedPatchUnsupported, Structural: true}
	}
	if zypperRolling(host) {
		return nil, 0, &policysched.RefusedError{Reason: securityRollingRefusal, Structural: true}
	}
	all, err := h.patchRuns.SecurityUpdateNames(ctx, host.ID)
	if err != nil {
		return nil, 0, err
	}
	if len(all) == 0 {
		if isMacOSHost(host) {
			return nil, 0, &policysched.RefusedError{Reason: securityMacOSRefusal}
		}
		return nil, 0, policysched.ErrNothingToPatch
	}
	names, err := h.patchableNames(ctx, host, all)
	if err != nil {
		return nil, 0, err
	}
	remaining := max(len(names)-maxPatchTargets, 0)
	return names[:min(len(names), maxPatchTargets)], remaining, nil
}

// patchableNames keeps the names the host can patch individually, through the same checks as Patch selected.
func (h *PatchingHandler) patchableNames(ctx context.Context, host *models.Host, all []string) ([]string, error) {
	var names []string
	if store.IsWindowsOSType(host.OSType) {
		var valid []string
		for _, n := range all {
			if isValidWindowsPackageName(n) {
				valid = append(valid, n)
			}
		}
		rows, err := h.patchRuns.ResolveWindowsPatchTargets(ctx, host.ID, valid)
		if err != nil {
			return nil, err
		}
		items, _ := classifyWindowsTargets(valid, rows, host.AgentVersion)
		names = itemTitles(items)
	} else {
		valid := packageNameValidator(host)
		for _, n := range all {
			if valid(n) {
				names = append(names, n)
			}
		}
	}
	if len(names) == 0 {
		return nil, &policysched.RefusedError{Reason: securityNoTargetRefusal}
	}
	return names, nil
}

// pinnedVersions is the name to version map for a run on a manager the agent can pin, or nil. When
// versions are given for such a manager, every package of the run must have one it can pin.
func pinnedVersions(host *models.Host, names []string, versions map[string]string) ([]byte, error) {
	if len(versions) == 0 || !store.PinsVersions(host.PackageManager) {
		return nil, nil
	}
	out := make(map[string]string, len(names))
	for _, n := range names {
		v, ok := versions[n]
		if !ok || !store.ValidPinnedVersion(host.PackageManager, v) {
			return nil, &policysched.RefusedError{Reason: pinRefusal}
		}
		out[n] = store.PinSpec(host.PackageManager, v)
	}
	return json.Marshal(out)
}

func zypperTransactional(host *models.Host) bool {
	return store.ZypperTransactional(host.PackageManager, host.OSType)
}

func zypperRolling(host *models.Host) bool {
	return store.ZypperRolling(host.PackageManager, host.OSType)
}

// dispatchDeadline: a recurring run must start before its window closes; an on-available run within
// its dispatch wait of becoming due. A run awaiting approval from an on-available policy gets its
// deadline when it is approved.
func dispatchDeadline(run policysched.Run) *time.Time {
	if run.Deadline != nil {
		d := *run.Deadline
		return &d
	}
	if run.DispatchWait <= 0 || run.PendingApproval {
		return nil
	}
	d := time.Now().Add(run.Delay + run.Stagger + run.DispatchWait)
	return &d
}

func withSnapshotKeys(snapshot []byte, extra map[string]any) []byte {
	m := map[string]any{}
	if err := json.Unmarshal(snapshot, &m); err != nil {
		return snapshot
	}
	for k, v := range extra {
		m[k] = v
	}
	b, err := json.Marshal(m)
	if err != nil {
		return snapshot
	}
	return b
}

// PolicySchedulerOrgTimezone returns the organisation timezone the scheduler falls back to.
func (h *PatchingHandler) PolicySchedulerOrgTimezone(ctx context.Context) string {
	return h.resolveOrgTimezone(ctx)
}

// NewSchedulerPatchingHandler is the patching handler the policy scheduler creates runs through; it applies
// host policies so a run a person led to (rollout resume or override) follows four-eyes like a manual trigger.
func NewSchedulerPatchingHandler(d database.DBProvider, cfg *config.Config, queueClient *asynq.Client, queueInspector *asynq.Inspector, notify *notifications.Emitter, log *slog.Logger) *PatchingHandler {
	return NewPatchingHandler(store.NewPatchRunsStore(d), store.NewPatchPoliciesStore(d), store.NewPatchPolicyAssignmentsStore(d),
		store.NewPatchPolicyExclusionsStore(d), store.NewHostsStore(d), store.NewSettingsStore(d), cfg, queueClient, queueInspector, notify, log).
		WithPolicies(policy.NewResolver(store.NewPoliciesStore(d)))
}
