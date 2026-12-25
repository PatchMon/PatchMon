package handler

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/google/uuid"
)

func (f *enrolFixture) setMetadata(tokenID string, metadata any) {
	f.t.Helper()
	if _, err := f.d.Exec(context.Background(), `UPDATE auto_enrollment_tokens SET metadata = $1::jsonb WHERE id = $2`, metadata, tokenID); err != nil {
		f.t.Fatal(err)
	}
}

func (f *enrolFixture) script(scriptType, key, secret string) *httptest.ResponseRecorder {
	q := url.Values{"type": {scriptType}, "token_key": {key}, "token_secret": {secret}}
	rec := httptest.NewRecorder()
	f.h.ServeScript(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auto-enrollment/script?"+q.Encode(), nil))
	return rec
}

func (f *enrolFixture) hostCount() int {
	f.t.Helper()
	var n int
	if err := f.d.RawQueryRow(context.Background(), `SELECT COUNT(*) FROM hosts`).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func TestOnlyEnrolmentTokensEnrol(t *testing.T) {
	f := newEnrolFixture(t)
	for _, tc := range []struct {
		name     string
		metadata any
		enrols   bool
	}{
		{"proxmox-lxc", `{"integration_type":"proxmox-lxc"}`, true},
		{"direct-host", `{"integration_type":"direct-host"}`, true},
		{"custom type set through the API", `{"integration_type":"terraform","environment":"production"}`, true},
		{"no metadata", nil, true},
		{"JSON null metadata", `null`, true},
		{"empty metadata", `{}`, true},
		{"metadata without a type", `{"environment":"production"}`, true},
		{"null type", `{"integration_type":null}`, true},
		{"empty type", `{"integration_type":""}`, true},
		{"api", `{"integration_type":"api"}`, false},
		{"gethomepage", `{"integration_type":"gethomepage"}`, false},
		{"api under a differently cased key", `{"Integration_Type":"api"}`, false},
		{"api after an unreadable duplicate", `{"INTEGRATION_TYPE":5,"integration_type":"api"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, key, secret := f.token(100, 0)
			f.setMetadata(id, tc.metadata)
			before := f.hostCount()

			code, out := f.enrol(key, secret, map[string]interface{}{"friendly_name": "h-" + uuid.NewString()})
			scripts := map[string]*httptest.ResponseRecorder{
				"proxmox-lxc": f.script("proxmox-lxc", key, secret),
				"direct-host": f.script("direct-host", key, secret),
			}
			if tc.enrols {
				if code != http.StatusCreated || f.hostCount() != before+1 {
					t.Errorf("enrol = %d %v, hosts %d -> %d", code, out, before, f.hostCount())
				}
				for typ, rec := range scripts {
					if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), key) {
						t.Errorf("%s script = %d", typ, rec.Code)
					}
				}
				return
			}
			if code != http.StatusUnauthorized || out["error"] != "Invalid or inactive token" || f.hostCount() != before {
				t.Errorf("enrol = %d %v, hosts %d -> %d", code, out, before, f.hostCount())
			}
			if n := f.createdToday(id); n != 0 {
				t.Errorf("hosts_created_today = %d", n)
			}
			for typ, rec := range scripts {
				if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "Invalid or inactive token") || strings.Contains(rec.Body.String(), secret) {
					t.Errorf("%s script = %d %s", typ, rec.Code, rec.Body.String())
				}
			}
		})
	}
}

func TestIntegrationTokenTypeIsCheckedAfterTheSecret(t *testing.T) {
	f := newEnrolFixture(t)
	id, key, _ := f.token(100, 0)
	f.setMetadata(id, `{"integration_type":"api"}`)
	if code, out := f.enrol(key, "wrong", map[string]interface{}{"friendly_name": "h"}); code != http.StatusUnauthorized || out["error"] != "Invalid token secret" {
		t.Errorf("enrol = %d %v", code, out)
	}
	if rec := f.script("direct-host", key, "wrong"); rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "Invalid token secret") {
		t.Errorf("script = %d %s", rec.Code, rec.Body.String())
	}
}

func TestIntegrationTokensCannotReenrol(t *testing.T) {
	f := newEnrolFixture(t)
	id, key, secret := f.token(100, 0)
	_, out := f.enrol(key, secret, map[string]interface{}{"friendly_name": "h", "machine_id": "m-1"})
	hostID := hostField(out, "id")
	if hostID == "" {
		t.Fatalf("enrol: %v", out)
	}
	f.setMetadata(id, `{"integration_type":"api"}`)
	var buf bytes.Buffer
	f.h.log = slog.New(slog.NewTextHandler(&buf, nil))
	code, out := f.enrol(key, secret, map[string]interface{}{"friendly_name": "h", "machine_id": "m-1", "host_id": hostID})
	if code != http.StatusUnauthorized || out["error"] != "Invalid or inactive token" || hostField(out, "api_key") != "" {
		t.Errorf("re-enrol = %d %v", code, out)
	}
	if got := buf.String(); !strings.Contains(got, "integration_type=api") || !strings.Contains(got, "token_id="+id) || strings.Contains(got, key) {
		t.Errorf("log = %q", got)
	}
}

func TestIntegrationTokenRefusalLogsTheContext(t *testing.T) {
	var buf bytes.Buffer
	h := &AutoEnrollmentHandler{log: slog.New(slog.NewTextHandler(&buf, nil))}
	ctx := hostctx.WithEntry(context.Background(), &hostctx.Entry{Host: "ctx1.example.test"})
	if !h.refuseIntegrationToken(ctx, httptest.NewRecorder(), db.AutoEnrollmentToken{ID: "t1", Metadata: []byte(`{"integration_type":"api"}`)}) {
		t.Fatal("an api token was accepted")
	}
	if !strings.Contains(buf.String(), "context=ctx1.example.test") {
		t.Errorf("log = %s", buf.String())
	}
}
