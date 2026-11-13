package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestAdminModeShowsRebootsEnabled(t *testing.T) {
	d := testDatabase(t)
	t.Cleanup(func() { _, _ = d.Exec(context.Background(), `UPDATE settings SET reboots_enabled = NULL`) })
	cfg := &config.Config{AdminMode: true}
	h := NewSettingsHandlerWithConfig(store.NewSettingsStore(d), nil, nil, nil, "", cfg, config.ResolveConfig(context.Background(), cfg, nil))
	ctx := hostctx.WithDB(context.Background(), d)

	rec := httptest.NewRecorder()
	h.GetEnvironmentConfig(rec, httptest.NewRequest(http.MethodGet, "/settings/environment", nil).WithContext(ctx))
	var body struct {
		Variables []envVarMeta `json:"variables"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	keys := map[string]bool{}
	for _, v := range body.Variables {
		keys[v.Key] = v.Editable
	}
	if len(keys) != 2 || !keys["TIMEZONE"] || !keys["REBOOTS_ENABLED"] {
		t.Errorf("ADMIN_MODE variables %v, want TIMEZONE and REBOOTS_ENABLED, editable", keys)
	}

	if rec := patchEnvKey(h, "REBOOTS_ENABLED", `{"value":false}`); rec.Code != http.StatusOK {
		t.Fatalf("context admin turning reboots off: %d %s", rec.Code, rec.Body.String())
	}
	if RebootsEnabledFunc(store.NewSettingsStore(d))(ctx) {
		t.Error("the saved value does not block reboots")
	}
	if rec := patchEnvKey(h, "LOG_LEVEL", `{"value":"debug"}`); rec.Code != http.StatusForbidden {
		t.Errorf("other keys stay hidden under ADMIN_MODE: %d", rec.Code)
	}
}
