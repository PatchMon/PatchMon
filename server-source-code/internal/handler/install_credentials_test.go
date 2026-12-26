package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"
)

func TestWindowsInstallerHoldsATokenOnlyWhenAsked(t *testing.T) {
	d := pgtest.Open(t)
	hosts := store.NewHostsStore(d)
	const key = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	hash, err := bcrypt.GenerateFromPassword([]byte(key), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	host := newPendingHost("win-"+uuid.NewString()[:8], "pending-"+uuid.NewString(), "patchmon_"+uuid.NewString()[:16], string(hash))
	host.ID = uuid.NewString()
	if err := hosts.Create(context.Background(), host); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(context.Background(), `DELETE FROM hosts WHERE id = $1`, host.ID) })
	t.Setenv("AI_ENCRYPTION_KEY", strings.Repeat("0123456789abcdef", 4))
	enc, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	h := NewInstallHandler(hosts, store.NewSettingsStore(d), store.NewBootstrapStore(&hostctx.RedisResolver{Default: rdb}, enc), nil, nil)

	token := regexp.MustCompile(`(?m)^\$env:PATCHMON_BOOTSTRAP_TOKEN = "([^"]*)"$`)
	for credentials, want := range map[string]bool{"": true, "env": false} {
		r := httptest.NewRequest(http.MethodGet, "/api/v1/hosts/install?os=windows", nil)
		r.Header.Set("X-API-ID", host.ApiID)
		r.Header.Set("X-API-KEY", key)
		if credentials != "" {
			r.Header.Set("X-PatchMon-Credentials", credentials)
		}
		w := httptest.NewRecorder()
		h.ServeInstall(w, r)
		m := token.FindStringSubmatch(w.Body.String())
		if w.Code != http.StatusOK || m == nil || (m[1] != "") != want {
			t.Errorf("%q: status %d, token line %v, want a token: %v", credentials, w.Code, m, want)
		}
		if strings.Contains(w.Body.String(), key) {
			t.Errorf("%q: the script holds the host's key", credentials)
		}
		if n, err := rdb.DBSize(context.Background()).Result(); err != nil || (!want && n != 0) {
			t.Errorf("%q: %d tokens stored (%v)", credentials, n, err)
		}
		rdb.FlushAll(context.Background())
	}
}
