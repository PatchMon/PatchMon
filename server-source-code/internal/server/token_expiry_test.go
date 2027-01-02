package server

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type issuedToken struct {
	id, key, secret string
}

func (b *browser) issueToken(kind string, more map[string]any) (issuedToken, int, string) {
	b.r.t.Helper()
	body := map[string]any{"token_name": kind, "metadata": map[string]any{"integration_type": kind}}
	if kind == "api" {
		body["scopes"] = map[string]any{"host": []string{"get"}}
	}
	for k, v := range more {
		body[k] = v
	}
	if _, chosen := more["allowed_host_group_ids"]; kind == "api" && !chosen {
		body["all_hosts"] = true
	}
	rec := b.do(http.MethodPost, "/api/v1/auto-enrollment/tokens", body)
	var out struct {
		Token struct {
			ID     string `json:"id"`
			Key    string `json:"token_key"`
			Secret string `json:"token_secret"`
		} `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return issuedToken{out.Token.ID, out.Token.Key, out.Token.Secret}, rec.Code, rec.Body.String()
}

func (r *signInRig) useToken(kind string, k issuedToken, host string) (int, string) {
	r.t.Helper()
	b := r.browser("")
	if kind == "api" {
		b.headers = map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte(k.key+":"+k.secret))}
		rec := b.do(http.MethodGet, "/api/v1/api/hosts", nil)
		return rec.Code, rec.Body.String()
	}
	b.headers = map[string]string{"X-Auto-Enrollment-Key": k.key, "X-Auto-Enrollment-Secret": k.secret}
	rec := b.do(http.MethodPost, "/api/v1/auto-enrollment/enroll", map[string]any{"friendly_name": host, "machine_id": host})
	return rec.Code, rec.Body.String()
}

func TestChangingTheExpiryOfAToken(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{link: "off"})
	_, boss := r.signedIn(account{name: "boss", role: "superadmin"})
	const start = "2099-06-15T12:30:45Z"
	past := time.Now().UTC().Add(-time.Hour)
	for kind, accepted := range map[string]int{"api": http.StatusOK, "direct-host": http.StatusCreated} {
		t.Run(kind, func(t *testing.T) {
			r.t = t
			tok, code, body := boss.issueToken(kind, map[string]any{"expires_at": start})
			if code != http.StatusCreated {
				t.Fatalf("create: %d %s", code, body)
			}
			for _, c := range []struct {
				name   string
				change map[string]any
				code   int
				want   string
				works  bool
			}{
				{"unchanged", map[string]any{"token_name": "renamed"}, 200, "2099-06-15 12:30:45", true},
				{"null", map[string]any{"expires_at": nil}, 200, "2099-06-15 12:30:45", true},
				{"shortened", map[string]any{"expires_at": past.Format(time.RFC3339)}, 200, past.Format("2006-01-02 15:04:05"), false},
				{"extended", map[string]any{"expires_at": "2099-07-01T10:00:00.000+02:00"}, 200, "2099-07-01 08:00:00", true},
				{"shortened, without a zone", map[string]any{"expires_at": past.Format("2006-01-02T15:04")}, 200, past.Format("2006-01-02 15:04") + ":00", false},
				{"cleared", map[string]any{"expires_at": ""}, 200, "", true},
				{"set again", map[string]any{"expires_at": start}, 200, "2099-06-15 12:30:45", true},
				{"wrong format", map[string]any{"token_name": "wrong", "expires_at": "15/06/2026"}, 400, "2099-06-15 12:30:45", true},
				{"blank", map[string]any{"expires_at": " "}, 400, "2099-06-15 12:30:45", true},
				{"year 10000 in UTC", map[string]any{"expires_at": "9999-12-31T23:59:59-05:00"}, 400, "2099-06-15 12:30:45", true},
				{"year 0 in UTC", map[string]any{"expires_at": "0001-01-01T00:00:00+01:00"}, 400, "2099-06-15 12:30:45", true},
			} {
				rec := boss.do(http.MethodPatch, "/api/v1/auto-enrollment/tokens/"+tok.id, c.change)
				if rec.Code != c.code || c.code == 400 && !strings.Contains(rec.Body.String(), "expires_at must be") {
					t.Errorf("%s: %d %s", c.name, rec.Code, rec.Body)
				}
				if got := r.value(`SELECT to_char(expires_at, 'YYYY-MM-DD HH24:MI:SS') FROM auto_enrollment_tokens WHERE id = $1`, tok.id); got != c.want {
					t.Errorf("%s: expires %q, want %q", c.name, got, c.want)
				}
				code, body := r.useToken(kind, tok, kind+" "+c.name)
				if c.works && code != accepted || !c.works && (code != http.StatusUnauthorized || !strings.Contains(body, "expired")) {
					t.Errorf("%s: using it: %d %s", c.name, code, body)
				}
			}
			if got := r.value(`SELECT token_name FROM auto_enrollment_tokens WHERE id = $1`, tok.id); got != "renamed" {
				t.Errorf("a refused change was saved: %q", got)
			}
		})
	}
}

func TestTheExpiryOfANewToken(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{link: "off"})
	_, boss := r.signedIn(account{name: "boss", role: "superadmin"})
	for _, c := range []struct {
		value any
		code  int
		want  string
	}{
		{nil, 201, ""},
		{"", 201, ""},
		{"2099-06-15T12:30:45Z", 201, "2099-06-15 12:30:45"},
		{"2099-06-15T12:30:00.000Z", 201, "2099-06-15 12:30:00"},
		{"2099-06-15T12:30:45+02:00", 201, "2099-06-15 10:30:45"},
		{"2099-06-15T12:30", 201, "2099-06-15 12:30:00"},
		{"2099-06-15", 400, ""},
		{"2099-06-15T12:30:45", 400, ""},
		{"soon", 400, ""},
		{"9999-12-31T23:59:59Z", 201, "9999-12-31 23:59:59"},
		{"9999-12-31T23:59:59.9999999Z", 201, "9999-12-31 23:59:59"},
		{"9999-12-31T23:59:59-05:00", 400, ""},
		{"0000-01-01T00:00:00+01:00", 400, ""},
	} {
		tok, code, body := boss.issueToken("api", map[string]any{"expires_at": c.value})
		if code != c.code || code == 400 && !strings.Contains(body, "expires_at must be") {
			t.Errorf("%v: %d %s", c.value, code, body)
			continue
		}
		if code != http.StatusCreated {
			continue
		}
		if got := r.value(`SELECT to_char(expires_at, 'YYYY-MM-DD HH24:MI:SS') FROM auto_enrollment_tokens WHERE id = $1`, tok.id); got != c.want {
			t.Errorf("%v: expires %q, want %q", c.value, got, c.want)
		}
	}
	var listed []map[string]any
	rec := boss.do(http.MethodGet, "/api/v1/auto-enrollment/tokens", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil || len(listed) != 8 {
		t.Errorf("list: %d, %d tokens, %v", rec.Code, len(listed), err)
	}
}

func TestClearingTheDefaultHostGroupOfAToken(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{link: "off"})
	_, boss := r.signedIn(account{name: "boss", role: "superadmin"})
	r.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ('g1', 'Laptops', NOW())`)
	tok, code, body := boss.issueToken("direct-host", map[string]any{"default_host_group_id": "g1"})
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, body)
	}
	for _, c := range []struct {
		value any
		want  string
	}{{"g1", "g1"}, {nil, "g1"}, {"", ""}} {
		rec := boss.do(http.MethodPatch, "/api/v1/auto-enrollment/tokens/"+tok.id, map[string]any{"default_host_group_id": c.value})
		if got := r.value(`SELECT default_host_group_id FROM auto_enrollment_tokens WHERE id = $1`, tok.id); rec.Code != http.StatusOK || got != c.want {
			t.Errorf("%#v: %d, group %q, want %q", c.value, rec.Code, got, c.want)
		}
	}
}

func TestATokenEditKeepsWhatWasSavedMeanwhile(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{link: "off"})
	_, boss := r.signedIn(account{name: "boss", role: "superadmin"})
	tok, code, body := boss.issueToken("api", map[string]any{"expires_at": "2099-06-15T12:30:45Z"})
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, body)
	}
	rec := r.holding(`SELECT 1 FROM auto_enrollment_tokens WHERE id = $1 FOR UPDATE`, tok.id,
		`UPDATE auto_enrollment_tokens SET is_active = false, expires_at = '2020-01-02', allowed_ip_ranges = '{10.0.0.1}' WHERE id = $1`, nil,
		func() *httptest.ResponseRecorder {
			return boss.do(http.MethodPatch, "/api/v1/auto-enrollment/tokens/"+tok.id, map[string]any{"token_name": "renamed"})
		})
	if rec.Code != http.StatusOK {
		t.Errorf("rename: %d %s", rec.Code, rec.Body)
	}
	if got := r.value(`SELECT concat_ws(' ', token_name, is_active, expires_at::date, allowed_ip_ranges::text) FROM auto_enrollment_tokens WHERE id = $1`, tok.id); got != "renamed f 2020-01-02 {10.0.0.1}" {
		t.Errorf("stored %q", got)
	}
	if rec := boss.do(http.MethodPatch, "/api/v1/auto-enrollment/tokens/none", map[string]any{"token_name": "x"}); rec.Code != http.StatusNotFound {
		t.Errorf("unknown token: %d %s", rec.Code, rec.Body)
	}
}

func TestAStoredExpiryOutsideJSONKeepsTheListReadable(t *testing.T) {
	r := newSignInRig(t, signInRigOptions{link: "off"})
	id, boss := r.signedIn(account{name: "boss", role: "superadmin"})
	for stored, shown := range map[string]string{"10000-01-01 00:00:00": "9999-12-31T23:59:59.999Z", "294276-12-31": "9999-12-31T23:59:59.999Z", "0044-03-15 BC": "0001-01-01T00:00:00Z"} {
		tok, code, body := boss.issueToken("api", nil)
		if code != http.StatusCreated {
			t.Fatalf("create: %d %s", code, body)
		}
		r.exec(`UPDATE auto_enrollment_tokens SET expires_at = $2::text::timestamp WHERE id = $1`, tok.id, stored)
		want := `"expires_at":"` + shown + `"`
		answers := map[string]*httptest.ResponseRecorder{
			"list": boss.do(http.MethodGet, "/api/v1/auto-enrollment/tokens", nil),
			"one":  boss.do(http.MethodGet, "/api/v1/auto-enrollment/tokens/"+tok.id, nil),
			"edit": boss.do(http.MethodPatch, "/api/v1/auto-enrollment/tokens/"+tok.id, map[string]any{"token_name": "renamed"}),
		}
		if shown > "2" {
			answers["user"] = boss.do(http.MethodGet, "/api/v1/auth/admin/users/"+id+"/api-tokens", nil)
		}
		for what, rec := range answers {
			if rec.Code != http.StatusOK || !json.Valid(rec.Body.Bytes()) || !strings.Contains(rec.Body.String(), want) {
				t.Errorf("%s, %s: %d %s", stored, what, rec.Code, rec.Body)
			}
		}
	}
}
