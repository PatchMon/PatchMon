package store

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestNormaliseInstallWarning(t *testing.T) {
	if got := normaliseInstallWarning(nil); got != nil {
		t.Fatalf("nil in: got %q, want nil", *got)
	}

	cases := []struct {
		name string
		in   string
		want string
	}{
		{"empty clears", "", ""},
		{"whitespace clears", "  \n", ""},
		{"nul stripped", "owned by uid 501\x00", "owned by uid 501"},
		{"plain kept", "Fix its ownership", "Fix its ownership"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := tc.in
			got := normaliseInstallWarning(&in)
			if got == nil || *got != tc.want {
				t.Fatalf("got %v, want %q", got, tc.want)
			}
		})
	}

	long := strings.Repeat("é", maxInstallWarningRunes+50)
	got := normaliseInstallWarning(&long)
	if n := utf8.RuneCountInString(*got); n != maxInstallWarningRunes {
		t.Fatalf("truncated to %d runes, want %d", n, maxInstallWarningRunes)
	}
	if !utf8.ValidString(*got) {
		t.Fatal("truncation produced invalid UTF-8")
	}
}

func TestReportPayloadInstallWarningPresence(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		wantNil bool
		want    string
	}{
		{"absent leaves stored value", `{}`, true, ""},
		{"empty clears", `{"installWarning":""}`, false, ""},
		{"value stored", `{"installWarning":"owned by uid 501"}`, false, "owned by uid 501"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var p ReportPayload
			if err := json.Unmarshal([]byte(tc.body), &p); err != nil {
				t.Fatal(err)
			}
			sanitizeReportPayload(&p)
			if tc.wantNil {
				if p.InstallWarning != nil {
					t.Fatalf("got %q, want nil", *p.InstallWarning)
				}
				return
			}
			if p.InstallWarning == nil || *p.InstallWarning != tc.want {
				t.Fatalf("got %v, want %q", p.InstallWarning, tc.want)
			}
		})
	}
}
