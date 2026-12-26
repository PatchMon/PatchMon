//go:build !windows

package compliance

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
)

func fakeDocker(t *testing.T, hasImage bool) (argv func() []string) {
	t.Helper()
	dir := t.TempDir()
	log, socket := filepath.Join(dir, "argv.log"), filepath.Join(dir, "docker.sock")
	inspect := "exit 1"
	if hasImage {
		inspect = "exit 0"
	}
	script := "#!/bin/sh\necho \"$*\" >> " + log + "\n[ \"$1 $2\" = \"image inspect\" ] && " + inspect + "\nexit 0\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(socket, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("DOCKER_HOST", "unix://"+socket)
	return func() []string {
		data, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Split(strings.TrimSpace(string(data)), "\n")
	}
}

func TestDockerBenchRunsOnlyThePinnedImage(t *testing.T) {
	pinned := regexp.MustCompile(`^jauderho/docker-bench-security@sha256:[0-9a-f]{64}$`)
	if !pinned.MatchString(dockerBenchImage) {
		t.Fatalf("image %q is not pinned by digest", dockerBenchImage)
	}
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	for name, hasImage := range map[string]bool{"image missing": false, "image present": true} {
		t.Run(name, func(t *testing.T) {
			argv := fakeDocker(t, hasImage)
			if _, err := NewDockerBenchScanner(logger).RunScan(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := NewDockerBenchScanner(logger).EnsureInstalled(); err != nil {
				t.Fatal(err)
			}
			pulls, runs := 0, 0
			for _, line := range argv() {
				verb, _, _ := strings.Cut(line, " ")
				if verb == "pull" {
					pulls++
				}
				if verb == "run" {
					runs++
				}
				if (verb == "pull" || verb == "run") && !strings.Contains(line, " "+dockerBenchImage) {
					t.Errorf("docker %s", line)
				}
			}
			wantPulls := 2
			if hasImage {
				wantPulls = 0
			}
			if pulls != wantPulls || runs != 1 {
				t.Errorf("pulls=%d runs=%d, want %d and 1", pulls, runs, wantPulls)
			}
		})
	}
}
