package license_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

func TestInternalRouterDeliversAndReportsTheHeldLicence(t *testing.T) {
	const (
		host      = "acme.example.test"
		secret    = "delivery-secret-0123456789abcdef0123"
		key       = "PMK1-ABCD-EFGH-JKMN-PQRS-TVWX-YZ01-2345-6789"
		otherKey  = "PMK1-ZZZZ-EFGH-JKMN-PQRS-TVWX-YZ01-2345-1111"
		licenceID = "lic_00000000000000000000000001"
	)
	t.Setenv("ENV_FILE", "/nonexistent")
	t.Setenv("DATABASE_URL", pgtest.URL(t))
	t.Setenv("JWT_SECRET", "router-test-secret-0123456789abcdef")
	t.Setenv("AI_ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	t.Setenv("APP_ENV", "development")
	t.Setenv("CORS_ORIGIN", "http://example.com")
	t.Setenv("LICENSE_DELIVERY_SECRET", secret)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	d := pgtest.OpenEmpty(t)
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	license.RegisterEEForTest(t)
	fake, kr := license.NewFakeLicenceServer(t)
	reg := hostctxtest.Registry(t, &hostctx.Entry{ID: "c1", Slug: "acme", Host: host, DatabaseURL: "postgresql://u:p@127.0.0.1:1/acme"})
	enc, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	lic := license.NewService(store.NewLicenseStore(&hostctx.DBResolver{Default: d}), kr, reg, license.LocalTestConfig(fake.URL), nil)
	lic.SetDeps(license.Deps{Enc: enc})
	_, internal := server.NewRouters(context.Background(), cfg, d, rdb, nil, nil, nil, reg, hostctxtest.PoolCache(reg, map[string]*database.DB{host: d}), nil, nil, nil, nil, lic, nil)
	if internal == nil {
		t.Fatal("no internal router")
	}

	type body struct {
		Code      string `json:"code"`
		Reason    string `json:"reason"`
		Source    string `json:"source"`
		LicenceID string `json:"licence_id"`
		State     string `json:"state"`
		Licence   *struct {
			LicenceID string `json:"licence_id"`
		} `json:"licence"`
		Seats struct {
			LicenceMaxHosts *int `json:"licence_max_hosts"`
		} `json:"seats"`
	}
	post := func(path, payload string) (int, body) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(payload))
		req.Header.Set("X-Forwarded-Host", host)
		req.Header.Set("X-Licence-Delivery-Secret", secret)
		rec := httptest.NewRecorder()
		internal.ServeHTTP(rec, req)
		var b body
		if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
			t.Fatalf("%s %s: %d %q", path, payload, rec.Code, rec.Body.String())
		}
		return rec.Code, b
	}
	const keyPath, refreshPath = "/api/v1/internal/license/key", "/api/v1/internal/license/refresh"

	code, b := post(keyPath, `{"key":"`+key+`","expect_licence_id":""}`)
	if code != http.StatusAccepted || b.State != "active" || b.Licence == nil || b.Licence.LicenceID != licenceID || b.Seats.LicenceMaxHosts == nil || *b.Seats.LicenceMaxHosts != 10 {
		t.Fatalf("delivery: %d %+v", code, b)
	}

	code, b = post(keyPath, `{"key":"`+otherKey+`","expect_licence_id":""}`)
	if code != http.StatusConflict || b.Code != "licence_mismatch" || b.Source != license.SourceProvisioned || b.LicenceID != licenceID {
		t.Fatalf("mismatch: %d %+v", code, b)
	}

	for _, payload := range []string{`{"key":"` + otherKey + `"}`, `{`, ``} {
		code, b = post(keyPath, payload)
		if code != http.StatusBadRequest || b.Code != "invalid_request" || b.Source != license.SourceProvisioned || b.LicenceID != licenceID {
			t.Fatalf("bad request %q: %d %+v", payload, code, b)
		}
	}

	fake.SetInactive("suspended")
	code, b = post(refreshPath, ``)
	if code != http.StatusUnprocessableEntity || b.Code != "licence_inactive" || b.Reason != "suspended" || b.Source != license.SourceProvisioned || b.LicenceID != licenceID {
		t.Fatalf("suspended: %d %+v", code, b)
	}

	fake.SetInactive("revoked")
	code, b = post(refreshPath, ``)
	if code != http.StatusUnprocessableEntity || b.Code != "licence_inactive" || b.Reason != "revoked" || b.Source != license.SourceNone || b.LicenceID != "" {
		t.Fatalf("revoked: %d %+v", code, b)
	}
}
