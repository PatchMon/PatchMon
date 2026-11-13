package handler

import (
	"context"
	"fmt"
	"net/http"

	"github.com/PatchMon/PatchMon/server-source-code/internal/policysched"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// CreatePolicyRun creates and queues a patch_all run for a policy schedule, through the same path as a
// manual trigger. ctx must carry the run's context. It returns policysched.ErrOpenRun when the host is
// busy and a *policysched.RefusedError when the run is refused for a reason a retry will not fix.
func (h *PatchingHandler) CreatePolicyRun(ctx context.Context, run policysched.Run) (string, error) {
	host, err := h.hosts.GetByID(ctx, run.HostID)
	if err != nil {
		return "", err
	}
	if host == nil {
		return "", &policysched.RefusedError{Reason: "host not found"}
	}
	body := triggerBody{PatchType: "patch_all", RebootPolicy: run.RebootPolicy, PendingApproval: run.PendingApproval}
	if e := body.validate(); e != nil {
		return "", &policysched.RefusedError{Reason: runRequestErrorMessage(e)}
	}
	var batchID *string
	if run.BatchID != "" {
		batchID = &run.BatchID
	}
	var claim *store.PolicyClaim
	if run.RunID != "" {
		claim = &store.PolicyClaim{PolicyID: run.PolicyID, FireAt: run.FireAt}
	}
	out, e := h.createRun(ctx, host, &body, batchID, run.Stagger, runOrigin{contextHost: run.ContextHost,
		fixed: &fixedRunTiming{runID: run.RunID, claim: claim, delay: run.Delay, policyName: run.PolicyName, snapshot: run.Snapshot()}})
	if e != nil {
		switch {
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

// PolicySchedulerOrgTimezone returns the organisation timezone the scheduler falls back to.
func (h *PatchingHandler) PolicySchedulerOrgTimezone(ctx context.Context) string {
	return h.resolveOrgTimezone(ctx)
}
