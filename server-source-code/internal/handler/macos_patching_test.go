package handler

import (
	"net/http"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

func TestResolveMacOSScope(t *testing.T) {
	pm := func(s string) *string { return &s }
	f, tr := false, true
	mac := &models.Host{PackageManager: pm("macos"), OSType: "macOS"}
	linux := &models.Host{PackageManager: pm("apt"), OSType: "Ubuntu"}
	tests := []struct {
		name      string
		host      *models.Host
		patchType string
		scope     *macOSScope
		want      string
		wantErr   string
	}{
		{name: "omitted means all", host: mac, patchType: "patch_all", want: `{"formulae":true,"casks":true,"app_store":true,"system_updates":true}`},
		{name: "partial fields default to included", host: mac, patchType: "patch_all", scope: &macOSScope{Casks: &f, SystemUpdates: &f}, want: `{"formulae":true,"casks":false,"app_store":true,"system_updates":false}`},
		{name: "all false", host: mac, patchType: "patch_all", scope: &macOSScope{Formulae: &f, Casks: &f, AppStore: &f, SystemUpdates: &f}, wantErr: "select at least one category"},
		{name: "patch_package has none", host: mac, patchType: "patch_package"},
		{name: "patch_package refuses a scope", host: mac, patchType: "patch_package", scope: &macOSScope{Formulae: &tr}, wantErr: "macos_scope is only accepted for patch_all runs on macOS hosts"},
		{name: "linux has none", host: linux, patchType: "patch_all"},
		{name: "linux refuses a scope", host: linux, patchType: "patch_all", scope: &macOSScope{Formulae: &tr}, wantErr: "macos_scope is only accepted for patch_all runs on macOS hosts"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, reqErr := resolveMacOSScope(tt.host, tt.patchType, tt.scope)
			if tt.wantErr != "" {
				if reqErr == nil || reqErr.Status != http.StatusBadRequest || reqErr.Body["error"] != tt.wantErr {
					t.Fatalf("err = %+v, want %q", reqErr, tt.wantErr)
				}
				return
			}
			if reqErr != nil {
				t.Fatalf("unexpected error %+v", reqErr.Body)
			}
			if string(got) != tt.want {
				t.Errorf("scope = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestMacOSScopeResponse(t *testing.T) {
	if macOSScopeResponse(nil) != nil {
		t.Error("nil scope should render as null")
	}
	if string(macOSScopeResponse([]byte(`{"formulae":true}`))) != `{"formulae":true}` {
		t.Error("scope not passed through")
	}
}

func TestMacOSScopeAgentVersionError(t *testing.T) {
	v := func(s string) *string { return &s }
	narrow := []byte(`{"formulae":true,"casks":false,"app_store":true,"system_updates":true}`)
	full := []byte(`{"formulae":true,"casks":true,"app_store":true,"system_updates":true}`)
	tests := []struct {
		name    string
		version *string
		scope   []byte
		wantErr bool
	}{
		{name: "no scope", version: v("2.1.0"), scope: nil},
		{name: "full scope on old agent", version: v("2.1.0"), scope: full},
		{name: "narrow scope on old agent", version: v("2.1.6"), scope: narrow, wantErr: true},
		{name: "narrow scope, unknown version", scope: narrow, wantErr: true},
		{name: "narrow scope on release", version: v("2.1.7"), scope: narrow},
		{name: "narrow scope on release candidate", version: v("2.1.7-rc.3"), scope: narrow},
		{name: "narrow scope on newer", version: v("2.2.0"), scope: narrow},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := macOSScopeAgentVersionError(tt.version, tt.scope)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %+v, wantErr %v", err, tt.wantErr)
			}
			if err != nil && err.Body["error"] != "Update the PatchMon agent on this host to v2.1.7 or later to limit a macOS patch run to selected categories" {
				t.Errorf("message = %v", err.Body["error"])
			}
		})
	}
}
