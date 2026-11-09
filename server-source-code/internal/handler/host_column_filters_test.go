package handler

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestParseHostColumnFilters(t *testing.T) {
	q := url.Values{}
	q["fOs"] = []string{"Ubuntu", "ubuntu", " Debian "}
	q["fAgentVersion"] = []string{"~blank", "2.1.0"}
	q["fGroup"] = []string{"g1", "~none"}
	q["fAutoUpdate"] = []string{"false"}
	q["fIntegrations"] = []string{"docker", "none"}
	q.Set("fHostname", "web_1%")
	q.Set("fNotes", "~blank")
	q.Set("fIp", "  ")

	f, err := parseHostColumnFilters(q)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(f.OS, ",") != "ubuntu,debian" {
		t.Fatalf("os: %q", f.OS)
	}
	if len(f.AgentVersion) != 2 || f.AgentVersion[0] != "" || f.AgentVersion[1] != "2.1.0" {
		t.Fatalf("agent: %q", f.AgentVersion)
	}
	if strings.Join(f.Group, ",") != "g1,~none" {
		t.Fatalf("group: %q", f.Group)
	}
	if len(f.AutoUpdate) != 1 || f.AutoUpdate[0] {
		t.Fatalf("auto update: %v", f.AutoUpdate)
	}
	if f.Hostname == nil || *f.Hostname != `web\_1\%` {
		t.Fatalf("hostname must be LIKE-escaped, got %v", f.Hostname)
	}
	if f.Notes == nil || *f.Notes != "" {
		t.Fatalf("notes blank: %v", f.Notes)
	}
	if f.IP != nil || f.Name != nil || f.OSVersion != nil {
		t.Fatalf("unset filters must stay nil: ip=%v name=%v osVersion=%v", f.IP, f.Name, f.OSVersion)
	}
}

func TestParseHostColumnFiltersRejects(t *testing.T) {
	tooMany := make([]string, hostColumnFilterMaxValues+1)
	for i := range tooMany {
		tooMany[i] = string(rune('a' + i%26))
	}
	cases := map[string]url.Values{
		"bad bool":            {"fAutoUpdate": {"yes"}},
		"blank bool":          {"fNeedsReboot": {"~blank"}},
		"bad integration":     {"fIntegrations": {"kubernetes"}},
		"blank group":         {"fGroup": {"~blank"}},
		"blank name":          {"fName": {"~blank"}},
		"too many values":     {"fOs": tooMany},
		"value too long":      {"fOsVersion": {strings.Repeat("x", hostColumnFilterMaxValueLen+1)}},
		"contains too long":   {"fNotes": {strings.Repeat("x", hostColumnFilterMaxValueLen+1)}},
		"invalid utf-8 value": {"fOsVersion": {"\xff"}},
		"invalid utf-8 text":  {"fName": {"\xff"}},
	}
	for name, q := range cases {
		if _, err := parseHostColumnFilters(q); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestHostFacetsRejectsUnknownColumn(t *testing.T) {
	h := &DashboardHandler{}
	for _, target := range []string{
		"/dashboard/hosts/facets",
		"/dashboard/hosts/facets?column=hostname",
		"/dashboard/hosts/facets?column=os&fAutoUpdate=maybe",
		"/dashboard/hosts/facets?column=os&sort=bogus",
		"/dashboard/hosts/facets?column=os&q=%FF",
		"/dashboard/hosts/facets?column=os&search=%FF",
	} {
		rec := httptest.NewRecorder()
		h.HostFacets(rec, httptest.NewRequest(http.MethodGet, target, nil))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", target, rec.Code)
		}
	}
}

func TestTruncateUTF8KeepsWholeRunes(t *testing.T) {
	s := "a" + strings.Repeat("é", 60)
	got := truncateUTF8(s, 100)
	if len(got) > 100 || !utf8.ValidString(got) || !strings.HasPrefix(s, got) {
		t.Fatalf("got %d bytes, valid=%v", len(got), utf8.ValidString(got))
	}
	if truncateUTF8("short", 100) != "short" {
		t.Fatal("short strings must be unchanged")
	}
}
