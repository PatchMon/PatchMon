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
