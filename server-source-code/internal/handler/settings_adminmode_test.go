package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestAdminModeShowsRebootsEnabled(t *testing.T) {
	d := testDatabase(t)
	t.Cleanup(func() { _, _ = d.Exec(context.Background(), `UPDATE settings SET reboots_enabled = NULL`) })
	cfg := &config.Config{AdminMode: true}
	h := NewSettingsHandlerWithConfig(store.NewSettingsStore(d), nil, nil, nil, "", cfg, config.ResolveConfig(context.Background(), cfg, nil)).
		WithAudit(store.NewAuditLogsStore(d))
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
	var n int
	if err := d.RawQueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE event = 'environment_setting_changed' AND details::jsonb ->> 'key' = 'REBOOTS_ENABLED'`).Scan(&n); err != nil || n < 1 {
		t.Errorf("the change was not audited: %d %v", n, err)
	}
}

func TestRebootsEnabledShowsWhichSideBlocks(t *testing.T) {
	cases := []struct {
		env, db, wantSource string
		blocked             bool
	}{
		{"", "", "default", false},
		{"", "false", "db", true},
		{"false", "true", "env", true},
		{"off", "", "env", true},
		{"true", "false", "db", true},
	}
	for _, c := range cases {
		t.Setenv("REBOOTS_ENABLED", c.env)
		m := rebootsEnabledMeta(c.env, c.db, !c.blocked)
		if m.EffectiveSource != c.wantSource || m.EffectiveValue != boolStr(!c.blocked) || !m.Editable {
			t.Errorf("env %q db %q: %+v", c.env, c.db, m)
		}
	}
}

func TestRebootsEnabledFailsClosed(t *testing.T) {
	d, err := database.NewFromURL(context.Background(), pgtest.URL(t), 1, 1, &config.Config{DBConnectTimeout: 5})
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	if RebootsEnabledFunc(store.NewSettingsStore(d))(context.Background()) {
		t.Error("a settings read error must count as reboots turned off")
	}
}

func TestEnvironmentShowsThePrivateAddressSetting(t *testing.T) {
	d := testDatabase(t)
	for _, c := range []struct{ env, registry, effective, source, fallback string }{
		{"yes", "", "true", "env", "false"},
		{"", "", "false", "default", "false"},
		{"", "postgres://registry", "true", "default", "true"},
		{"false", "postgres://registry", "false", "env", "true"},
	} {
		t.Setenv("OUTBOUND_BLOCK_PRIVATE_ADDRESSES", c.env)
		cfg := &config.Config{BlockPrivateOutbound: c.effective == "true", RegistryDatabaseURL: c.registry}
		h := NewSettingsHandlerWithConfig(store.NewSettingsStore(d), nil, nil, nil, "", cfg, config.ResolveConfig(context.Background(), cfg, nil))
		rec := httptest.NewRecorder()
		h.GetEnvironmentConfig(rec, httptest.NewRequest(http.MethodGet, "/settings/environment", nil).WithContext(hostctx.WithDB(context.Background(), d)))
		var body struct {
			Variables []envVarMeta `json:"variables"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		i := slices.IndexFunc(body.Variables, func(v envVarMeta) bool { return v.Key == "OUTBOUND_BLOCK_PRIVATE_ADDRESSES" })
		if i < 0 {
			t.Fatal("the setting is not listed")
		}
		if v := body.Variables[i]; v.EffectiveValue != c.effective || v.EnvValue != c.env || v.EffectiveSource != c.source || v.DefaultValue != c.fallback || v.Editable {
			t.Errorf("env %q, registry %q: %+v", c.env, c.registry, v)
		}
	}
}
