package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRecommendedDBPoolSize(t *testing.T) {
	t.Parallel()
	cases := []struct {
		hosts int
		want  int
	}{
		{0, 0},
		{1, 10},
		{50, 80},
		{51, 80},
		{66, 100},
		{67, 110},
		{95, 150},
		{100, 150},
		{101, 160},
		{200, 300},
		{355, 540},
		{1000, 1500},
	}
	for _, tc := range cases {
		if got := recommendedDBPoolSize(tc.hosts); got != tc.want {
			t.Errorf("recommendedDBPoolSize(%d) = %d; want %d", tc.hosts, got, tc.want)
		}
	}
}

func TestWarnIgnoredArgument(t *testing.T) {
	var out strings.Builder
	warnIgnoredArgument(nil, &out)
	if out.Len() != 0 {
		t.Errorf("warned without an argument: %q", out.String())
	}
	warnIgnoredArgument([]string{"acount-link\nmoved", "--all"}, &out)
	if got := out.String(); strings.Count(got, "\n") != 1 || !strings.Contains(got, `"acount-link\nmoved"`) {
		t.Errorf("warning %q", got)
	}
}

func TestEntrypointPassesItsArgumentsOn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sh")
	}
	script, err := os.ReadFile("../../../docker/backend.docker-entrypoint.sh")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, body := range map[string]string{
		"entrypoint.sh":   string(script),
		"patchmon-server": "#!/bin/sh\nprintf '%s:' \"$#\"\nfor a in \"$@\"; do printf '[%s]' \"$a\"; done\nexit 7\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for want, args := range map[string][]string{
		"0:": nil,
		"4:[account-link][moved][--context][a b.example.test]": {"account-link", "moved", "--context", "a b.example.test"},
	} {
		cmd := exec.Command("sh", append([]string{"./entrypoint.sh"}, args...)...)
		cmd.Dir = dir
		out, err := cmd.Output()
		var exit *exec.ExitError
		if string(out) != want || !errors.As(err, &exit) || exit.ExitCode() != 7 {
			t.Errorf("args %q: got %q, %v; want %q and exit code 7", args, out, err, want)
		}
	}
}
