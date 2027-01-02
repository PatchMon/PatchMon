package handler

import (
	"context"
	"errors"
	"net/http"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/hypervisor"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// PatchExplainer says how a host is patched, with the rules a selected-package run follows.
type PatchExplainer struct {
	next     *NextActivityHandler
	patching *PatchingHandler
}

// NewPatchExplainer creates a PatchExplainer.
func NewPatchExplainer(d database.DBProvider, p *PatchingHandler) *PatchExplainer {
	return &PatchExplainer{next: NewNextActivityHandler(d, p), patching: p}
}

// ExplainHostPatching reads the host's policy, its next activity and everything that would refuse a run now. It writes nothing.
func (x *PatchExplainer) ExplainHostPatching(ctx context.Context, hostID string) (*models.HostPatching, error) {
	h, now := x.patching, time.Now()
	host, err := h.hosts.GetByID(ctx, hostID)
	if err != nil {
		return nil, err
	}
	if host == nil {
		return nil, policy.ErrHostNotFound
	}
	eff := &policy.Effective{}
	if h.policies != nil {
		if eff, err = h.policies.ForHost(ctx, hostID); err != nil {
			return nil, err
		}
	}
	window, err := h.maintenanceWindow(ctx, hostID, now)
	if err != nil {
		return nil, err
	}
	next, err := x.next.next(ctx, hostID, now.UTC())
	if err != nil {
		return nil, err
	}
	out := &models.HostPatching{
		HostID: hostID, PolicyID: eff.WinningPolicy.ID, PolicyName: eff.WinningPolicy.Name, PolicyVia: eff.WinningPolicy.Via,
		PolicyGroupID: eff.WinningPolicy.GroupID, PolicyGroupName: eff.WinningPolicy.GroupName,
		Trigger: eff.Schedule.Trigger, Scope: eff.Schedule.Scope, SecondPerson: eff.Approval.ApproverMustDiffer, RebootPolicy: eff.Reboot.RebootPolicy,
		Next: models.HostPatchNext{Kind: next.Kind, RunID: next.RunID, Start: parseISO(next.StartsAt), End: parseISO(next.EndsAt),
			NotBefore: next.NotBefore, NeedsApproval: next.NeedsApproval, SecurityOnly: next.SecurityOnly},
	}
	if window.known {
		w := &models.HostPatchWindow{Start: window.start, End: window.end, Timezone: window.loc.String()}
		if !window.open {
			out.NextWindow = w
		} else {
			out.Window = w
			if at, ok := policy.NextWindow(eff.Schedule, window.end, window.loc); ok {
				out.NextWindow = &models.HostPatchWindow{Start: at, End: at.Add(policy.WindowLength(eff.Schedule)), Timezone: window.loc.String()}
			}
		}
	}
	return out, x.addBlockers(ctx, out, host, eff, window)
}

func parseISO(s *string) *time.Time {
	if s == nil {
		return nil
	}
	t, err := time.Parse(time.RFC3339, *s)
	if err != nil {
		return nil
	}
	return &t
}

func (x *PatchExplainer) addBlockers(ctx context.Context, out *models.HostPatching, host *models.Host, eff *policy.Effective, window *selectedWindow) error {
	h := x.patching
	block := func(code, detail string) {
		out.Blockers = append(out.Blockers, models.HostPatchBlocker{Code: code, Detail: detail})
	}
	switch patchLicenceCheck(ctx, host) {
	case patchLicenceHostReadOnly:
		block("read_only_host", "")
	case patchLicenceHostRefused:
		block("licence_refused", "")
	case patchLicenceMacOS:
		block("macos_not_licensed", "")
	}
	if selectedPatchRefusal(host, "patch_package") != nil {
		block("unsupported_package_manager", "")
	}
	if store.IsWindowsOSType(host.OSType) && windowsAgentVersionError(host.AgentVersion) != nil {
		block("agent_too_old", "")
	}
	run, err := h.patchRuns.ActiveRunForHost(ctx, host.ID)
	if err != nil {
		return err
	}
	timing := h.manualRunTimingFrom(ctx, host.ID, eff)
	queuedAtOnce := !out.SecondPerson && time.Until(timing.runAt) < time.Millisecond
	switch {
	case run != nil && queuedAtOnce:
		out.Blockers = append(out.Blockers, models.HostPatchBlocker{Code: "active_run", RunID: run.ID})
	case run != nil:
		out.Warnings = append(out.Warnings, models.HostPatchBlocker{Code: "other_run_active", RunID: run.ID})
	}
	if timing.err != nil {
		block("start_time_not_set", timing.missing())
	} else if !out.SecondPerson {
		start := timing.runAt
		out.AssistantRunStarts = &start
	}
	switch {
	case window.restricted && !window.open:
		block("outside_maintenance_window", "")
	case window.restricted && timing.err == nil && timing.runAt.After(window.end):
		block("starts_after_window", "")
	}
	plan, e := h.snapshotPlan(ctx, hostctx.TenantHostKey(ctx), host.ID, false)
	switch {
	case e != nil && e.notReady != nil:
		block(hypervisor.SnapshotNotReady, e.notReady.Message(false))
	case e != nil && e.Status >= http.StatusInternalServerError:
		return errors.New("could not check whether the host is ready for a snapshot")
	case e != nil:
		return selectedError(e)
	case plan.reason != nil:
		out.Warnings = append(out.Warnings, models.HostPatchBlocker{Code: "snapshot_may_be_missing", Detail: plan.reason.Message(false)})
	}
	return nil
}
