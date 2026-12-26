package handler

import (
	"context"
	"net/http"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	staffApprovalRequired = "staff_approval_required"
	staffApprovalMessage  = "This host's policy needs a second person to approve, and that has to be your provider"
	notYourRun            = "not_your_run"
)

func accessChanged() *runRequestError {
	return &runRequestError{Status: http.StatusConflict, Body: map[string]interface{}{"error": "Your access changed while this was being processed; reload and try again", "code": "access_changed"}}
}

func setPackagesRemoved(m map[string]interface{}, output string) {
	removed, truncated := store.PackagesRemoved(output)
	if len(removed) > 0 {
		m["packages_removed"] = removed
	}
	if truncated {
		m["packages_removed_truncated"] = true
	}
}

// addPackagesRemovedForClient gives a client user the removal warning of a run they can see. Its output stays hidden.
func (h *PatchingHandler) addPackagesRemovedForClient(ctx context.Context, runID string, m map[string]interface{}) error {
	normal := clientscope.Normal(ctx)
	if normal == nil {
		return nil
	}
	run, err := h.patchRuns.GetByID(hostctx.WithDB(ctx, normal), runID)
	if err != nil {
		return err
	}
	if run != nil {
		setPackagesRemoved(m, run.ShellOutput)
	}
	return nil
}

// clientApprovalReason is why a client user cannot approve a run that anyone else in their place could, or nil.
func clientApprovalReason(run *db.GetPatchRunByIDRow, outcome string) interface{} {
	switch {
	case runRequester(run) == nil:
		return notYourRun
	case outcome == fourEyesPassed:
		return staffApprovalRequired
	}
	return nil
}
