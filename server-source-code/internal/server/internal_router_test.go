package server

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
)

const goodDeliverySecret = "delivery-secret-0123456789abcdef0123"

func TestDeliverySecretRefusal(t *testing.T) {
	cases := []struct {
		name, secret, reload string
		refused              bool
	}{
		{"long and distinct", goodDeliverySecret, "reload-secret-0123456789abcdef01234", false},
		{"long, no reload secret", goodDeliverySecret, "", false},
		{"31 characters", strings.Repeat("a", 31), "", true},
		{"equal to the reload secret", goodDeliverySecret, goodDeliverySecret, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := deliverySecretRefusal(&config.Config{LicenseDeliverySecret: c.secret, RegistryReloadSecret: c.reload})
			if (got != "") != c.refused {
				t.Fatalf("refusal %q, want refused=%v", got, c.refused)
			}
		})
	}
}

func TestInternalRouterIsNotBuiltWithAnUnusableSecret(t *testing.T) {
	reg := hostctxtest.Registry(t, &hostctx.Entry{ID: "c1", Slug: "acme", Host: "acme.example.test"})
	pool := hostctxtest.PoolCache(reg, map[string]*database.DB{})
	for _, cfg := range []*config.Config{
		{LicenseDeliverySecret: "tiny-secret-xyz"},
		{LicenseDeliverySecret: goodDeliverySecret, RegistryReloadSecret: goodDeliverySecret},
	} {
		var buf bytes.Buffer
		h := newInternalRouter(internalRouterDeps{cfg: cfg, registry: reg, poolCache: pool, log: slog.New(slog.NewTextHandler(&buf, nil))})
		if h != nil {
			t.Fatal("internal router built with an unusable secret")
		}
		if !strings.Contains(buf.String(), "level=ERROR") || strings.Contains(buf.String(), cfg.LicenseDeliverySecret) {
			t.Fatalf("log %q", buf.String())
		}
	}
	if newInternalRouter(internalRouterDeps{cfg: &config.Config{LicenseDeliverySecret: goodDeliverySecret}, registry: reg, poolCache: pool}) == nil {
		t.Fatal("internal router not built with a usable secret")
	}
}

func TestInternalRequestLog(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	status := http.StatusAccepted
	h := middleware.RequestID()(internalRequestLog(log, &warnLimiter{every: time.Hour})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		noteContextHost(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(w, r.WithContext(hostctx.WithEntry(r.Context(), &hostctx.Entry{Host: "acme.example.test"})))
		w.WriteHeader(status)
	})))
	send := func() {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/internal/license/key", strings.NewReader(`{"key":"PMK1-SECRETKEYVALUE"}`))
		req.Header.Set("X-Licence-Delivery-Secret", "the-secret-value")
		h.ServeHTTP(httptest.NewRecorder(), req)
	}
	send()
	out := buf.String()
	for _, want := range []string{"level=INFO", "request_id=", "remote=", "method=POST", "path=/api/v1/internal/license/key", "context=acme.example.test", "status=202", "duration_ms="} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
	buf.Reset()
	status = http.StatusUnauthorized
	send()
	send()
	send()
	out = buf.String()
	if strings.Count(out, "level=WARN") != 1 || strings.Contains(out, "level=INFO") {
		t.Fatalf("401s not rate-limited at Warn: %q", out)
	}
	for _, never := range []string{"the-secret-value", "SECRETKEYVALUE"} {
		if strings.Contains(out, never) {
			t.Fatalf("log carries %q", never)
		}
	}
}

func TestInternalRouterRecoversWithoutALogger(t *testing.T) {
	const host = "acme.example.test"
	reg := hostctxtest.Registry(t, &hostctx.Entry{ID: "c1", Slug: "acme", Host: host, DatabaseURL: "postgresql://u:p@127.0.0.1:1/acme"})
	pool := hostctxtest.PoolCache(reg, map[string]*database.DB{host: {}})
	h := newInternalRouter(internalRouterDeps{cfg: &config.Config{LicenseDeliverySecret: goodDeliverySecret}, registry: reg, poolCache: pool})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/internal/license/refresh", nil)
	req.Header.Set("X-Forwarded-Host", host)
	req.Header.Set("X-Licence-Delivery-Secret", goodDeliverySecret)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d, want the recovered 500", rec.Code)
	}
}
