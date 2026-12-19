package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestRedeemClaimHandlerRefusals(t *testing.T) {
	h := NewLicenseHandler(license.NewService(nil, nil, nil, license.Config{AdminMode: true}, nil), nil, nil, nil)
	cases := []struct {
		name   string
		body   string
		status int
	}{
		{"bad body", "{", http.StatusBadRequest},
		{"managed licence", `{"code":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}`, http.StatusForbidden},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		h.RedeemClaim(rec, httptest.NewRequest(http.MethodPost, "/license/claim", strings.NewReader(c.body)))
		if rec.Code != c.status {
			t.Errorf("%s: status %d, want %d: %s", c.name, rec.Code, c.status, rec.Body.String())
		}
	}
}

func TestInspectClaimHandlerRefusals(t *testing.T) {
	h := NewLicenseHandler(license.NewService(nil, nil, nil, license.Config{AdminMode: true}, nil), nil, nil, nil)
	for _, c := range []struct {
		name   string
		body   string
		status int
	}{
		{"bad body", "{", http.StatusBadRequest},
		{"managed licence", `{"code":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}`, http.StatusForbidden},
	} {
		rec := httptest.NewRecorder()
		h.InspectClaim(rec, httptest.NewRequest(http.MethodPost, "/license/claim/inspect", strings.NewReader(c.body)))
		if rec.Code != c.status {
			t.Errorf("%s: status %d, want %d: %s", c.name, rec.Code, c.status, rec.Body.String())
		}
	}
}
