package fleet

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func (n *node) from(addr, path, token string, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/api/v1"+path, strings.NewReader(body))
	req.RemoteAddr = addr
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	n.h.ServeHTTP(rec, req)
	return rec
}

func (n *node) limitKeys() []string {
	return slices.DeleteFunc(n.redis.Keys(), func(k string) bool { return !strings.Contains(k, "ratelimit:fleet-") })
}

func (n *node) limitCount(key string) string {
	v, _ := n.redis.Get("ratelimit:fleet-" + key)
	return v
}

func (n *node) presetLimit(key, value string) {
	n.t.Helper()
	if err := n.redis.Set("ratelimit:fleet-"+key, value); err != nil {
		n.t.Fatal(err)
	}
	n.redis.SetTTL("ratelimit:fleet-"+key, 90*time.Second)
}

func TestStrangersCannotUseUpWhatTheMembersShare(t *testing.T) {
	home, client, id := joined(t)
	client.report()
	home.redis.FlushAll()
	const strangers = 40
	var wg sync.WaitGroup
	for i := range strangers {
		wg.Go(func() {
			addr := fmt.Sprintf("[2001:db8:0:%x::1]:1", i)
			unknown, _ := newJoinCode(home.host)
			for path, body := range map[string]string{lookupPath: `{"secret":"` + rawJoin(unknown).Secret + `"}`, leavePath: `{}`, reportPath: `{"number":1,"id":"` + randomText(reportIDBytes) + `","summary":{"v":1,"version":"2"}}`} {
				if rec := home.from(addr, path, randomText(secretBytes), body); rec.Code != http.StatusForbidden {
					t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
				}
			}
		})
	}
	wg.Wait()
	for _, key := range home.limitKeys() {
		if !strings.HasPrefix(key, "ratelimit:fleet-address-") {
			t.Errorf("a stranger used %s", key)
		}
	}
	if n := len(home.limitKeys()); n != 2*strangers {
		t.Errorf("%d keys for %d strangers, want one per address and limit", n, strangers)
	}
	client.report()
	home.wantStatus(id, statusOK)
	if got := home.limitCount("reports:all"); got != "1" {
		t.Errorf("the shared count after one real report: %q", got)
	}
}

func TestOneOldCodeCannotUseUpWhatTheMembersShare(t *testing.T) {
	home := newNode(t, "home", "core", "msp")
	_, code := home.addClient("Harbour Dental", false)
	if out := home.public(joinPath, "", rawJoin(code)); out.status != 200 {
		t.Fatalf("%d %s", out.status, out.body)
	}
	var id string
	home.scan(`SELECT id FROM msp_fleet_codes`, nil, &id)
	home.presetLimit("code:"+id, "60")
	out := home.public(lookupPath, "", lookupRequest{Secret: rawJoin(code).Secret})
	if out.status != http.StatusTooManyRequests || out.code() != "rate_limited" || out.header.Get("Retry-After") != "91" {
		t.Fatalf("%d %s, retry after %q", out.status, out.body, out.header.Get("Retry-After"))
	}
	if got := home.limitCount("links:all"); got != "1" {
		t.Errorf("a code over its own limit still used the shared one: %q", got)
	}
}

func TestSharedLimitStillHolds(t *testing.T) {
	home, client, _ := joined(t)
	home.presetLimit("reports:all", "30000")
	client.report()
	if row := client.current(); deref(row.LastError) != failBusy {
		t.Fatalf("%+v", row)
	}
}

func TestAddressLimit(t *testing.T) {
	home := newNode(t, "home", "core", "msp")
	get := func(addr string) int { return home.from(addr, lookupPath, "", `{`).Code }
	for _, c := range []struct{ bucket, inside, outside string }{
		{"198.51.100.7", "198.51.100.7:1", "198.51.100.8:1"},
		{"198.51.100.9", "[::ffff:198.51.100.9]:1", "[::ffff:198.51.100.10]:1"},
		{"2001:db8:0:1::/64", "[2001:db8:0:1:aaaa::9]:1", "[2001:db8:0:2::9]:1"},
	} {
		home.presetLimit("address-links:"+c.bucket, "300")
		if got := get(c.inside); got != http.StatusTooManyRequests {
			t.Errorf("%s over the limit of %s: %d", c.inside, c.bucket, got)
		}
		if got := get(c.outside); got != http.StatusForbidden {
			t.Errorf("%s: %d", c.outside, got)
		}
	}
}

func TestLimitedRequestsAddNoKeys(t *testing.T) {
	home := newNode(t, "home", "core", "msp")
	home.presetLimit("address-reports:198.51.100.7", "3000")
	before := len(home.limitKeys())
	for range 50 {
		if rec := home.from("198.51.100.7:1", reportPath, randomText(secretBytes), `{}`); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
	}
	if after := len(home.limitKeys()); after != before {
		t.Errorf("%d keys, then %d", before, after)
	}
}

func TestWithoutRedisNothingIsRefusedForGood(t *testing.T) {
	home, client := newNode(t, "home", "core", "msp"), newNode(t, "client")
	id, code := home.addClient("Harbour Dental", false)
	home.redis.SetError("down")
	if out := client.join(code); out.code() != "home_unreachable" {
		t.Fatalf("%d %s", out.status, out.body)
	}
	home.redis.SetError("")
	client.mustJoin(code)
	home.wantStatus(id, statusConfirm)
}
