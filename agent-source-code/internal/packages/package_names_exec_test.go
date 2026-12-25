//go:build !windows

package packages

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patchmon-agent/pkg/models"

	"github.com/sirupsen/logrus"
)

func recordArgs(t *testing.T, name, body string) func() string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "argv.log")
	script := "#!/bin/sh\necho \"$*\" >> '" + log + "'\n" + body
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	return func() string {
		data, err := os.ReadFile(log)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(data))
	}
}

func TestPolicyLookupsPassOnlyPackageNames(t *testing.T) {
	pkgs := []models.Package{{Name: "g++"}, {Name: "-oPM::Marker=1"}, {Name: "--config-file"}, {Name: "a b"}, {Name: "zlib"}}
	t.Run("apt-cache", func(t *testing.T) {
		args := recordArgs(t, "apt-cache", "")
		NewAPTManager(logrus.New(), CacheRefreshConfig{}).enrichWithRepoAttribution(pkgs)
		if got := args(); got != "policy -- g++ zlib" {
			t.Errorf("apt-cache ran with %q", got)
		}
	})
	t.Run("apk", func(t *testing.T) {
		args := recordArgs(t, "apk", "")
		(&APKManager{logger: logrus.New()}).enrichWithRepoAttribution(pkgs)
		if got := args(); got != "policy -- g++ zlib" {
			t.Errorf("apk ran with %q", got)
		}
	})
}

func TestInstalledVersionLookupPassesOnlyPackageNames(t *testing.T) {
	for tool, want := range map[string]string{"yum": "list installed Pm_Cap+x.y", "dnf": "list --installed Pm_Cap+x.y"} {
		t.Run(tool, func(t *testing.T) {
			args := recordArgs(t, tool, "echo 'Pm_Cap+x.y.noarch 1:1.0-1 @repo'\n")
			out := "--pmmarker=1.noarch 1.0-1 repo\n-c/x.noarch 1.0-1 repo\nPm_Cap+x.y.noarch 1:2.0-1 repo\n"
			got := NewDNFManager(logrus.New()).parseUpgradablePackages(out, tool, nil, nil)
			if args() != want {
				t.Errorf("%s ran with %q, want %q", tool, args(), want)
			}
			if len(got) != 1 || got[0].CurrentVersion != "1:1.0-1" {
				t.Errorf("got %+v", got)
			}
		})
	}
}
