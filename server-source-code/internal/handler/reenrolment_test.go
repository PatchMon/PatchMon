package handler

import (
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

func TestServerOrigin(t *testing.T) {
	tests := map[string]string{
		"https://pm.example.com":                         "https://pm.example.com",
		"https://user:pass@pm.example.com:8443/x?k=s3cr": "https://pm.example.com:8443",
		"  http://10.0.0.5:3001/  ":                      "http://10.0.0.5:3001",
		"ftp://pm.example.com":                           "",
		"pm.example.com":                                 "",
		"https://":                                       "",
		"":                                               "",
		"https://pm.exa\x00mple.com":                     "",
	}
	for in, want := range tests {
		if got := serverOrigin(in); got != want {
			t.Errorf("serverOrigin(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCleanNoticeField(t *testing.T) {
	if got := cleanNoticeField(" alice\n\x1b[31mevil\t ", 64); got != "alice[31mevil" {
		t.Errorf("control characters kept: %q", got)
	}
	if got := cleanNoticeField(strings.Repeat("é", 100), 64); len([]rune(got)) != 64 {
		t.Errorf("not capped at 64 runes: %d", len([]rune(got)))
	}
}

func TestBuildReenrolmentEvent(t *testing.T) {
	host := &models.Host{ID: "h1", FriendlyName: "mac-mini"}

	ev := buildReenrolmentEvent(host, reenrolmentNotice{
		NewServerURL: "https://admin:pw@other.example.com/path?token=abc",
		MacOSUser:    "alice\n",
		AgentVersion: "2.2.0",
		Method:       "app",
	})
	if ev.Type != "host_reenrolled" || ev.Severity != "warning" || ev.ReferenceID != "h1" {
		t.Fatalf("event %+v", ev)
	}
	if ev.Message != "Re-enrolled to other.example.com by alice" {
		t.Errorf("message = %q", ev.Message)
	}
	if ev.Metadata["new_server"] != "https://other.example.com" {
		t.Errorf("new_server = %v", ev.Metadata["new_server"])
	}
	for k, v := range ev.Metadata {
		if s, ok := v.(string); ok && (strings.Contains(s, "pw") || strings.Contains(s, "abc") || strings.Contains(s, "\n")) {
			t.Errorf("metadata %s leaks %q", k, s)
		}
	}

	same := buildReenrolmentEvent(host, reenrolmentNotice{NewServerURL: "nonsense", SameServer: true})
	if same.Severity != "informational" {
		t.Errorf("same-server severity = %q", same.Severity)
	}
	if same.Message != "Re-enrolled to an unknown server by an unknown user" {
		t.Errorf("message = %q", same.Message)
	}
}
