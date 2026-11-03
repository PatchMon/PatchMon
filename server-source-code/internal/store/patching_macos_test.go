package store

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestParseMacOSPackagesAffected(t *testing.T) {
	realOutput := `==> Upgrading 3 outdated packages:
wget 1.21.3 -> 1.24.5
==> Upgrading wget
  1.21.3 -> 1.24.5
PATCHMON: installed wget 1.24.5
==> Upgrading python@3.12
PATCHMON: installed python@3.12 3.12.7
PATCHMON: installed homebrew/cask/firefox 131.0
PATCHMON: installed Command Line Tools for Xcode-16.0 16.0
PATCHMON: skipped macOS Sequoia 15.1-24B83: requires restart
Setting up libssl3 (3.0.2) ...`

	tests := []struct {
		name   string
		osType string
		output string
		dryRun bool
		want   []string
	}{
		{
			name:   "marker lines win and names stay verbatim",
			osType: "macOS",
			output: realOutput,
			want:   []string{"wget", "python@3.12", "homebrew/cask/firefox", "Command Line Tools for Xcode-16.0"},
		},
		{
			name:   "brew upgrading lines are the fallback",
			osType: "Darwin",
			output: "==> Upgrading 2 outdated packages:\n==> Upgrading wget\n==> Upgrading node@20\n==> Upgrading wget",
			want:   []string{"wget", "node@20"},
		},
		{
			name:   "marker without version keeps the name",
			osType: "macOS",
			output: "PATCHMON: installed wget",
			want:   []string{"wget"},
		},
		{
			name:   "markers are detected without a macOS os type",
			osType: "unknown",
			output: "PATCHMON: installed jq 1.7.1",
			want:   []string{"jq"},
		},
		{
			name:   "dry run reads would-install only",
			osType: "macOS",
			output: "==> Upgrading wget\nPATCHMON: installed curl 8.0\nPATCHMON: would-install jq 1.7.1",
			dryRun: true,
			want:   []string{"jq"},
		},
		{
			name:   "skipped only yields nothing",
			osType: "macOS",
			output: "PATCHMON: skipped firefox: installed by a pkg installer",
			want:   nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			if tt.dryRun {
				got = parsePackagesAffectedFromDryRunOutput(tt.osType, tt.output)
			} else {
				got = parsePackagesAffectedFromRealOutput(tt.osType, tt.output)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestParseRealOutputIgnoresMacOSOnLinux(t *testing.T) {
	got := parsePackagesAffectedFromRealOutput("ubuntu", "==> Upgrading wget\nSetting up curl (8.0) ...")
	if want := []string{"curl"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestMacOSSkippedSummary(t *testing.T) {
	out := "==> Upgrading wget\nPATCHMON: installed wget 1.24.5\nPATCHMON: skipped firefox: installed by a pkg installer\nPATCHMON: skipped macOS Sequoia 15.1-24B83: requires restart\nPATCHMON: skipped firefox: installed by a pkg installer\n"
	got := macOSSkippedSummary("macOS", out, "")
	want := "Skipped 2 items: firefox (installed by a pkg installer); macOS Sequoia 15.1-24B83 (requires restart)"
	if got == nil || *got != want {
		t.Fatalf("summary = %v, want %q", got, want)
	}
	if one := macOSSkippedSummary("macOS", "PATCHMON: skipped jq: pinned", ""); one == nil || *one != "Skipped 1 item: jq (pinned)" {
		t.Errorf("single = %v", one)
	}
	if s := macOSSkippedSummary("macOS", "PATCHMON: installed jq 1.7", ""); s != nil {
		t.Errorf("no skipped lines should leave the message alone: %q", *s)
	}
	if s := macOSSkippedSummary("Ubuntu", out, ""); s != nil {
		t.Errorf("non-macOS run got a summary: %q", *s)
	}
	if s := macOSSkippedSummary("macOS", out, "agent says"); s == nil || *s != "agent says" {
		t.Errorf("agent message should win: %v", s)
	}
	var many strings.Builder
	for i := 0; i < 25; i++ {
		fmt.Fprintf(&many, "PATCHMON: skipped pkg%d: reason\n", i)
	}
	if s := macOSSkippedSummary("macOS", many.String(), ""); s == nil || !strings.HasPrefix(*s, "Skipped 25 items: ") || !strings.HasSuffix(*s, "; and 5 more") {
		t.Errorf("capped summary = %v", s)
	}
}
