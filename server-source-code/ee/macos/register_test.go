package macos

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestHooksFillsEveryField(t *testing.T) {
	v := reflect.ValueOf(hooks(nil))
	for i := range v.NumField() {
		if v.Field(i).IsZero() {
			t.Errorf("handler.MacOSHooks.%s is not set", v.Type().Field(i).Name)
		}
	}
}

func TestRegisterInstallsTheHooks(t *testing.T) {
	t.Cleanup(func() { handler.SetMacOS(handler.MacOSHooks{}) })
	const upgradeURL = "https://portal.example.com/upgrade"
	Register(license.NewService(store.NewLicenseStore(pgtest.Failing(errors.New("no database"))), licfmt.Keyring{}, nil, license.Config{UpgradeURL: upgradeURL}, nil))

	rec := httptest.NewRecorder()
	handler.NewInstallHandler(nil, nil, nil, nil, nil).EnrollmentCode(rec, httptest.NewRequest(http.MethodPost, "/", nil))
	if rec.Code != http.StatusPaymentRequired || !strings.Contains(rec.Body.String(), upgradeURL) {
		t.Fatalf("got %d %s, want 402 with the registered licence service's refusal", rec.Code, rec.Body.String())
	}
}
