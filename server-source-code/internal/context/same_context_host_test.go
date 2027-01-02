package context

import (
	stdctx "context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
)

func TestSameContextHost(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"", "", true},
		{"ctx1.example.test", "ctx1.example.test", true},
		{"ctx1.example.test", " CTX1.Example.Test ", true},
		{"ctx1.example.test", "ctx2.example.test", false},
		{"ctx1.example.test", "", false},
		{"", "ctx1.example.test", false},
		{"ctx1.example.test", "ctx1.example.test:443", false},
	} {
		if got := SameContextHost(tc.a, tc.b); got != tc.want {
			t.Errorf("SameContextHost(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

type resolved struct {
	status      int
	entry       *Entry
	db          *database.DB
	key         string
	jobHost     string
	requestHost string
}

func serveThrough(mw func(http.Handler) http.Handler, forwardedHost ...string) resolved {
	var got resolved
	h := mw(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got.entry = EntryFromContext(r.Context())
		got.db = DBFromContext(r.Context())
		got.key = TenantKey(r.Context(), "k")
		got.jobHost = JobHost(r)
		got.requestHost = RequestHost(r.Context())
	}))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/x", nil)
	for _, line := range forwardedHost {
		req.Header.Add("X-Forwarded-Host", line)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	got.status = rec.Code
	return got
}

func aliasFixture() (*Registry, *PoolCache, *database.DB, *database.DB, *database.DB) {
	reg, _ := fakeRegistry(twoContexts(), []CustomDomain{{"patch.customer.test", "c1"}, {"ctx2.example.test", "c1"}}, nil)
	_ = reg.refresh(stdctx.Background())
	db1, db2, def := &database.DB{}, &database.DB{}, &database.DB{}
	pc := NewPoolCache(reg, &config.Config{DBConnectTimeout: 1}, 0, nil).WithOpener(func(_ stdctx.Context, e *Entry) (*database.DB, error) {
		return map[string]*database.DB{"ctx1.example.test": db1, "ctx2.example.test": db2}[e.Host], nil
	})
	return reg, pc, db1, db2, def
}

func TestEveryHostnameOfAContextIsOneIdentity(t *testing.T) {
	reg, pc, db1, db2, def := aliasFixture()
	mw := Middleware(reg, pc, nil, def, nil, "")

	canonical := serveThrough(mw, "ctx1.example.test")
	alias := serveThrough(mw, "patch.customer.test")
	for name, got := range map[string]resolved{"sign-up hostname": canonical, "custom domain": alias} {
		if got.status != http.StatusOK || got.entry == nil || got.entry.ID != "c1" {
			t.Fatalf("%s: status %d entry %+v", name, got.status, got.entry)
		}
		if got.db != db1 {
			t.Fatalf("%s: wrong database pool", name)
		}
		if got.key != "t:ctx1.example.test:k" || got.jobHost != "ctx1.example.test" {
			t.Fatalf("%s: key %q job host %q", name, got.key, got.jobHost)
		}
	}
	if alias.entry != canonical.entry {
		t.Fatal("both hostnames must resolve to the same entry")
	}
	if canonical.requestHost != "ctx1.example.test" || alias.requestHost != "patch.customer.test" {
		t.Fatalf("request hosts %q, %q", canonical.requestHost, alias.requestHost)
	}
	if len(pc.entries) != 1 || pc.entries["ctx1.example.test"] == nil {
		t.Fatalf("a custom domain must not open its own pool, have %v", pc.entries)
	}

	other := serveThrough(mw, "ctx2.example.test")
	if other.entry == nil || other.entry.ID != "c2" || other.db != db2 || other.key != "t:ctx2.example.test:k" {
		t.Fatalf("a custom domain equal to another context's hostname must not shadow it: %+v", other)
	}
	if hosts := reg.ListHosts(); len(hosts) != 2 {
		t.Fatalf("ListHosts = %v", hosts)
	}
}

func TestMiddlewareWithoutACustomDomainIsUnchanged(t *testing.T) {
	reg, pc, _, db2, def := aliasFixture()
	mw := Middleware(reg, pc, nil, def, nil, "")

	if got := serveThrough(mw); got.status != http.StatusOK || got.db != def || got.entry != nil || got.key != "k" || got.requestHost != "" {
		t.Fatalf("no X-Forwarded-Host must use the default database with no entry: %+v", got)
	}
	if got := serveThrough(mw, "CTX2.Example.Test"); got.db != db2 || got.entry == nil || got.entry.ID != "c2" || got.jobHost != "ctx2.example.test" {
		t.Fatalf("sign-up hostname in another case: %+v", got)
	}
	for _, unknown := range []string{"unknown.example.test", "patch.customer.test:443", ",", "ctx2.example.test, unknown.example.test"} {
		if got := serveThrough(mw, unknown); got.status != http.StatusServiceUnavailable || got.db != nil {
			t.Fatalf("%q must answer 503, got %d", unknown, got.status)
		}
	}
	if got := serveThrough(mw, "attacker.example.test, ctx2.example.test"); got.entry == nil || got.entry.ID != "c2" || got.requestHost != "ctx2.example.test" {
		t.Fatalf("the rightmost entry names the context: %+v", got)
	}
	if got := serveThrough(mw, "ctx1.example.test", "ctx2.example.test"); got.entry == nil || got.entry.ID != "c2" || got.requestHost != "ctx2.example.test" {
		t.Fatalf("the last header line names the context: %+v", got)
	}
	if got := serveThrough(mw, "ctx2.example.test", "unknown.example.test"); got.status != http.StatusServiceUnavailable {
		t.Fatalf("an unknown last header line must answer 503, got %d", got.status)
	}
	if got := serveThrough(mw, "", "ctx2.example.test"); got.entry == nil || got.entry.ID != "c2" {
		t.Fatalf("an empty first header line must not hide the second: %+v", got)
	}
}

func TestEvictAndReloadCanonicaliseACustomDomain(t *testing.T) {
	_, pc, _, _, _ := aliasFixture()
	seed := func(host string) { pc.entries[host] = &poolEntry{expiresAt: time.Now().Add(time.Hour)} }
	seed("ctx1.example.test")
	seed("ctx2.example.test")

	pc.Evict("patch.customer.test")
	if _, ok := pc.entries["ctx1.example.test"]; ok {
		t.Fatal("evicting by custom domain must drop the context's pool")
	}
	if _, ok := pc.entries["ctx2.example.test"]; !ok {
		t.Fatal("another context's pool must stay")
	}

	seed("ctx1.example.test")
	ev := &recordingEvictor{}
	h := ReloadHandler(pc, nil, "s3cret", ev)
	req := httptest.NewRequest(http.MethodPost, "/internal/reload-tenant?host=patch.customer.test", nil)
	req.Header.Set(reloadSecretHeader, "s3cret")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || len(ev.hosts) != 1 || ev.hosts[0] != "ctx1.example.test" {
		t.Fatalf("status %d, evicted %v", rec.Code, ev.hosts)
	}
	if _, ok := pc.entries["ctx1.example.test"]; ok {
		t.Fatal("reload by custom domain must drop the context's pool")
	}

	ev.hosts = nil
	req = httptest.NewRequest(http.MethodPost, "/internal/reload-tenant?host=ctx2.example.test", nil)
	req.Header.Set(reloadSecretHeader, "s3cret")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if len(ev.hosts) != 1 || ev.hosts[0] != "ctx2.example.test" {
		t.Fatalf("a sign-up hostname must be passed through unchanged, got %v", ev.hosts)
	}
}

type recordingEvictor struct{ hosts []string }

func (e *recordingEvictor) EvictHost(host string) { e.hosts = append(e.hosts, host) }
