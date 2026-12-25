//go:build !windows

package handler

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func writeStubs(t *testing.T, stubs map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range stubs {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestInstallHeaderSendsTheTokenOnStdin(t *testing.T) {
	header := fmt.Sprintf(unixInstallHeader, "https://pm.example.com", "linux", "tok-123", "-sk", "true", "false", "h1", "")
	for _, sh := range []string{"sh", "dash", "bash"} {
		if _, err := exec.LookPath(sh); err != nil {
			continue
		}
		t.Run(sh, func(t *testing.T) {
			dir := writeStubs(t, map[string]string{
				"curl": `echo "argv $*" >> "$LOG"; sed 's/^/stdin /' >> "$LOG"; echo >> "$LOG"; echo '{"apiId":"id1","apiKey":"key1"}'`,
			})
			log := filepath.Join(dir, "log")
			cmd := exec.Command(sh)
			cmd.Stdin = strings.NewReader(header + "echo \"got $API_ID $API_KEY\"\n")
			cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "LOG="+log)
			out, err := cmd.CombinedOutput()
			if err != nil || string(out) != "got id1 key1\n" {
				t.Fatalf("%v: %s", err, out)
			}
			data, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			want := "argv -sk -X POST https://pm.example.com/api/v1/hosts/bootstrap/exchange -H Content-Type: application/json -d @-\nstdin {\"token\": \"tok-123\"}\n"
			if string(data) != want {
				t.Errorf("curl got\n%swant\n%s", data, want)
			}
		})
	}
}
