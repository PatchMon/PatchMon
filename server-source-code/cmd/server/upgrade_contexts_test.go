package main

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestUpgradeContextsPrintsOneLineForEachContext(t *testing.T) {
	ready := pgtest.URL(t)
	missing, err := url.Parse(ready)
	if err != nil {
		t.Fatal(err)
	}
	missing.Path = "/patchmon_test_not_there"
	good := &hostctx.Entry{ID: "a", Host: "a.example.test", DatabaseURL: ready}
	pools := func(entries ...*hostctx.Entry) *hostctx.PoolCache {
		return hostctx.NewPoolCache(hostctxtest.Registry(t, entries...), &config.Config{DBConnectTimeout: 5}, 0, nil)
	}

	var out strings.Builder
	if code := upgradeContexts(context.Background(), pools(good), &out); code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}
	if got := out.String(); !strings.HasPrefix(got, "[1/1] a.example.test: already up to date\n1 contexts: 0 upgraded, 1 already up to date, 0 failed, in ") {
		t.Errorf("output:\n%s", got)
	}

	out.Reset()
	if code := upgradeContexts(context.Background(), pools(good, &hostctx.Entry{ID: "b", Host: "b.example.test", DatabaseURL: missing.String()}), &out); code != 1 {
		t.Errorf("exit code with a failed context %d, want 1", code)
	}
	got := out.String()
	password, _ := missing.User.Password()
	if strings.Count(got, "\n") != 3 || !strings.Contains(got, "b.example.test: failed: ") || !strings.Contains(got, "1 already up to date, 1 failed") ||
		strings.Contains(got, "postgres://") || (password != "" && strings.Contains(got, password)) {
		t.Errorf("output:\n%s", got)
	}
}

func TestUpgradeContextsCommandRefusesAServerWithoutARegistry(t *testing.T) {
	t.Setenv("ENV_FILE", "/nonexistent")
	t.Setenv("DATABASE_URL", "postgresql://u:p@127.0.0.1:1/none")
	t.Setenv("JWT_SECRET", "command-test-secret-0123456789abcdef")
	t.Setenv("AI_ENCRYPTION_KEY", "command-test-encryption-key-012345")
	t.Setenv("REGISTRY_DATABASE_URL", "")
	t.Setenv("CORS_ORIGIN", "http://example.com")
	t.Setenv("APP_ENV", "development")
	var out, errs strings.Builder
	if code := upgradeContextsCommand(nil, &out, &errs); code != 1 || !strings.Contains(errs.String(), "context registry only") || out.Len() != 0 {
		t.Errorf("code %d, out %q, err %q", code, out.String(), errs.String())
	}
	if code := upgradeContextsCommand([]string{"--all"}, &out, &errs); code != 2 || !strings.Contains(errs.String(), upgradeContextsUsage) {
		t.Errorf("wrong usage: code %d, err %q", code, errs.String())
	}
}
