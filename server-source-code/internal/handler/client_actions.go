package handler

import (
	"context"
	"net/http"
	"slices"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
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

func hostNotAvailable() *runRequestError {
	return &runRequestError{Status: http.StatusPaymentRequired, Body: map[string]interface{}{"error": "This host cannot be changed at the moment. Contact your provider", "code": "host_not_available"}}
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
	run, err := h.patchRuns.GetWithOutput(hostctx.WithDB(ctx, normal), runID)
	if err != nil {
		return err
	}
	if run != nil {
		setPackagesRemoved(m, run.ShellOutput)
	}
	return nil
}

// markOwnRuns tells a client user which runs their own side asked for. It answers the request and returns false on an error.
func (h *PatchingHandler) markOwnRuns(w http.ResponseWriter, r *http.Request, runs []map[string]interface{}) bool {
	s, client := clientscope.From(r.Context())
	normal := clientscope.Normal(r.Context())
	if !client || normal == nil {
		return true
	}
	ids := make([]string, len(runs))
	for i, run := range runs {
		ids[i], _ = run["id"].(string)
	}
	own, err := clientscope.OwnRuns(r.Context(), normal.RawQueryRow, s.ClientID, ids...)
	if err != nil {
		h.log.Error("patching: failed to read who asked for the runs", "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to load patch runs"})
		return false
	}
	for i, run := range runs {
		run["own"] = slices.Contains(own, ids[i])
	}
	return true
}
