//go:build darwin

package commands

import (
	"os/exec"
	"strings"
	"testing"
	"time"

	"patchmon-agent/ee/macpackages"
)

func TestMacPatchRunnerUsesTheRunsOutput(t *testing.T) {
	setStreamTiming(t, time.Millisecond, time.Hour, 5*time.Second, 1<<20)
	rec := &recordingSender{}
	var full strings.Builder
	sink := newChunkStreamSink(rec.send, &full)
	defer sink.Close()
	runner := newMacPatchRunner(sink)
	if runner.Logger == nil || runner.FormatCmd == nil || runner.AgentBinary != macAgentBinary {
		t.Fatalf("runner is missing a dependency: %+v", runner)
	}

	plan := macpackages.MacOSPatchPlan{SoftwareUpdates: []macpackages.MacOSPatchAction{
		{Name: "patchmon-test-no-such-update", ReportName: "Example Update", Version: "1.2"},
	}}
	if err := runner.RunPlan(t.Context(), nil, plan, true, nil); err != nil {
		t.Fatal(err)
	}
	out, err := runner.Stream(exec.CommandContext(t.Context(), "/bin/sh", "-c", "echo updating; echo refused >&2"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "updating\n\nrefused\n"; out != want {
		t.Errorf("Stream returned %q, want %q", out, want)
	}

	sink.Close()
	for name, got := range map[string]string{"full output": full.String(), "live stream": rec.joined()} {
		for _, want := range []string{"PATCHMON: would-install Example Update 1.2\n", "updating\n", "refused\n"} {
			if !strings.Contains(got, want) {
				t.Errorf("%s = %q, want it to contain %q", name, got, want)
			}
		}
	}
}
