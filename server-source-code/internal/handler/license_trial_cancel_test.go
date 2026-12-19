package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
)

func TestCancelTrialRefusesAManagedLicence(t *testing.T) {
	h := NewLicenseHandler(license.NewService(nil, nil, nil, license.Config{AdminMode: true}, nil), nil, nil, nil)
	rec := httptest.NewRecorder()
	h.CancelTrial(rec, httptest.NewRequest(http.MethodPost, "/license/trial/cancel", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var body map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body["code"] != "license_managed" {
		t.Fatalf("code %q", body["code"])
	}
}
