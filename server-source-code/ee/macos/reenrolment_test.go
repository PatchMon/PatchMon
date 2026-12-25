package macos

import (
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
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

	ev := buildReenrolmentEvent(host, handler.MacOSReenrolmentNotice{
		NewServerURL: "https://admin:pw@other.example.com/path?token=abc",
		MacOSUser:    "alice\n",
		AgentVersion: "2.2.0",
		Method:       "app",
	}, "acme.patchmon.cloud")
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

	same := buildReenrolmentEvent(host, handler.MacOSReenrolmentNotice{NewServerURL: "nonsense", SameServer: true}, "")
	if same.Severity != "informational" {
		t.Errorf("same-server severity = %q", same.Severity)
	}
	if same.Message != "Re-enrolled to an unknown server by an unknown user" {
		t.Errorf("message = %q", same.Message)
	}
}

func TestReenrolmentUsernameAllowList(t *testing.T) {
	host := &models.Host{ID: "h1"}
	for in, want := range map[string]string{
		"alice":                 "alice",
		"first.last_2-x":        "first.last_2-x",
		"@everyone":             "",
		"<@&123456>":            "",
		"alice bob":             "",
		"unknown":               "unknown",
		strings.Repeat("a", 65): strings.Repeat("a", 64),
	} {
		ev := buildReenrolmentEvent(host, handler.MacOSReenrolmentNotice{MacOSUser: in}, "")
		if got := ev.Metadata["macos_user"]; got != want {
			t.Errorf("macos_user(%q) = %q, want %q", in, got, want)
		}
		if strings.ContainsAny(ev.Message, "@<>") {
			t.Errorf("message carries mention syntax: %q", ev.Message)
		}
	}
}

func TestReenrolmentRedactsSiblingContext(t *testing.T) {
	host := &models.Host{ID: "h1"}
	tests := []struct {
		name, url, requestHost, wantMsg, wantServer string
	}{
		{"sibling context", "https://beta.patchmon.cloud", "acme.patchmon.cloud", "Re-enrolled to another PatchMon server by alice", ""},
		{"sibling with ports", "https://beta.patchmon.cloud:8443", "acme.patchmon.cloud:443", "Re-enrolled to another PatchMon server by alice", ""},
		{"parent domain itself", "https://patchmon.cloud", "acme.patchmon.cloud", "Re-enrolled to another PatchMon server by alice", ""},
		{"unrelated server", "https://pm.example.org", "acme.patchmon.cloud", "Re-enrolled to pm.example.org by alice", "https://pm.example.org"},
		{"lookalike suffix", "https://evilpatchmon.cloud", "acme.patchmon.cloud", "Re-enrolled to evilpatchmon.cloud by alice", "https://evilpatchmon.cloud"},
		{"ip request host", "https://10.0.0.6", "10.0.0.5:3001", "Re-enrolled to 10.0.0.6 by alice", "https://10.0.0.6"},
		{"two-label request host", "https://other.com", "example.com", "Re-enrolled to other.com by alice", "https://other.com"},
		{"no request host", "https://beta.patchmon.cloud", "", "Re-enrolled to beta.patchmon.cloud by alice", "https://beta.patchmon.cloud"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ev := buildReenrolmentEvent(host, handler.MacOSReenrolmentNotice{NewServerURL: tt.url, MacOSUser: "alice"}, tt.requestHost)
			if ev.Message != tt.wantMsg {
				t.Errorf("message = %q, want %q", ev.Message, tt.wantMsg)
			}
			if ev.Metadata["new_server"] != tt.wantServer {
				t.Errorf("new_server = %q, want %q", ev.Metadata["new_server"], tt.wantServer)
			}
		})
	}
}
