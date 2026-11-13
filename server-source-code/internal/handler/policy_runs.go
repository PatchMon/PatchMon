package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/PatchMon/PatchMon/server-source-code/internal/policysched"
)

// CreatePolicyRun creates and queues a patch_all run for a policy schedule, through the same path as a
// manual trigger. ctx must carry the run's context; it returns policysched.ErrOpenRun when the host is busy.
func (h *PatchingHandler) CreatePolicyRun(ctx context.Context, run policysched.Run) (string, error) {
	host, err := h.hosts.GetByID(ctx, run.HostID)
	if err != nil {
		return "", err
	}
	if host == nil {
		return "", errors.New("host not found")
	}
	body := triggerBody{PatchType: "patch_all", RebootPolicy: run.RebootPolicy, PendingApproval: run.PendingApproval}
	if e := body.validate(); e != nil {
		return "", fmt.Errorf("policy run: %v", e.Body["error"])
	}
	out, e := h.createRun(ctx, host, &body, nil, 0, runOrigin{contextHost: run.ContextHost,
		fixed: &fixedRunTiming{delay: run.Delay, policyName: run.PolicyName, snapshot: run.Snapshot()}})
	if e != nil {
		if e.Status == http.StatusConflict {
			return "", policysched.ErrOpenRun
		}
		return "", fmt.Errorf("policy run refused (%d): %v", e.Status, e.Body["error"])
	}
	return out.PatchRunID, nil
}

// PolicySchedulerOrgTimezone returns the organisation timezone the scheduler falls back to.
func (h *PatchingHandler) PolicySchedulerOrgTimezone(ctx context.Context) string {
	return h.resolveOrgTimezone(ctx)
}
