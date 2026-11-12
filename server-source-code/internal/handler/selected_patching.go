package handler

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"net/http"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

// PreviewSelectedPatch uses the same target, agent, licence and policy validation
// as the UI trigger. It writes no run and sends no command to an agent.
func (h *PatchingHandler) PreviewSelectedPatch(ctx context.Context, hostID string, names []string) (map[string]interface{}, error) {
	result, err := h.submitRun(ctx, triggerRequest{HostID: hostID, PatchType: "patch_package", PackageNames: names}, "", "", true, nil)
	return selectedResult(result, err)
}

// SubmitSelectedPatch takes a previously reviewed snapshot and a stable run ID.
// Callers must authorize the user and persist a single-use claim before calling.
// No schedule override, patch-all, reboot or arbitrary command is exposed.
func (h *PatchingHandler) SubmitSelectedPatch(ctx context.Context, hostID string, names []string, runID string, snapshot json.RawMessage) (map[string]interface{}, error) {
	if !isValidPatchUUID(runID) || len(snapshot) == 0 {
		return nil, errors.New("invalid patch submission")
	}
	result, err := h.submitRun(ctx, triggerRequest{HostID: hostID, PatchType: "patch_package", PackageNames: names}, runID, hostctx.TenantHostKey(ctx), false, snapshot)
	return selectedResult(result, err)
}

func selectedResult(result map[string]interface{}, err *runRequestError) (map[string]interface{}, error) {
	if err == nil {
		return result, nil
	}
	message, _ := err.Body["error"].(string)
	if message == "" {
		message = "Patch request refused"
	}
	return nil, errors.New(message)
}

func patchLicenceRequestError(ctx context.Context, host *models.Host) *runRequestError {
	switch patchLicenceCheck(ctx, host) {
	case patchLicenceHostRefused:
		return &runRequestError{Status: http.StatusPaymentRequired, Body: map[string]interface{}{"error": "The licence refused this host's last check-in, so it cannot be patched", "code": "host_license_refused", "platform": *host.LicenseRefusedPlatform}}
	case patchLicenceMacOS:
		if macOS.Refusal != nil {
			if body := macOS.Refusal(ctx); body != nil {
				return &runRequestError{Status: http.StatusPaymentRequired, Body: body}
			}
		}
		return &runRequestError{Status: http.StatusPaymentRequired, Body: map[string]interface{}{"error": "macOS agents need a licence with the macOS module", "code": "module_not_available", "module": "macos", "state": "unlicensed"}}
	}
	return nil
}
