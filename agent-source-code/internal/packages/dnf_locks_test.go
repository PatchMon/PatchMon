package packages

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDNFLocalLocks(t *testing.T) {
	write := func(t *testing.T, path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name  string
		bin   string
		files map[string]string
		want  bool
	}{
		{"nothing", "dnf", map[string]string{"dnf.conf": "[main]\ngpgcheck=1\nbest=True\n"}, false},
		{"plugin absent, list present", "dnf", map[string]string{"dnf/versionlock.list": "curl-0:7.76.1-40.el9.*\n"}, false},
		{"empty list", "dnf", map[string]string{"dnf/versionlock.conf": "[main]\nenabled = 1\n", "dnf/versionlock.list": "# comment\n\n"}, false},
		{"locked", "dnf", map[string]string{"dnf/versionlock.conf": "[main]\nenabled = 1\n", "dnf/versionlock.list": "libcurl-0:7.76.1-40.el9.*\n"}, true},
		{"plugin disabled", "dnf", map[string]string{"dnf/versionlock.conf": "[main]\nenabled = 0\n", "dnf/versionlock.list": "libcurl-0:7.76.1-40.el9.*\n"}, false},
		{"custom locklist", "dnf", map[string]string{"dnf/versionlock.conf": "[main]\nenabled=1\nlocklist=LOCKLIST\n", "other.list": "curl\n"}, true},
		{"exclude in main conf", "dnf", map[string]string{"dnf.conf": "[main]\nexcludepkgs=curl,libcurl\n"}, true},
		{"empty exclude", "dnf", map[string]string{"dnf.conf": "[main]\nexclude=\n"}, false},
		{"commented exclude", "dnf", map[string]string{"dnf.conf": "[main]\n#exclude=curl\n"}, false},
		{"exclude in repo file", "dnf", map[string]string{"repos/baseos.repo": "[baseos]\nexclude = kernel*\n"}, true},
		{"exclude in second of several repo files", "dnf", map[string]string{"repos/appstream.repo": "[appstream]\nenabled=1\n", "repos/pgdg.repo": "[pgdg16]\nenabled=1\n", "repos/zz.repo": "[baseos]\nexclude=postgresql*\n"}, true},
		{"several repo files without excludes", "dnf", map[string]string{"repos/appstream.repo": "[appstream]\nenabled=1\n", "repos/baseos.repo": "[baseos]\nenabled=1\n"}, false},
		{"exclude in a second repo directory", "dnf", map[string]string{"distro.repos/pgdg.repo": "[pgdg16]\nexclude=postgresql*\n"}, true},
		{"exclude outside a .repo file", "dnf", map[string]string{"repos/baseos.repo.rpmsave": "[baseos]\nexclude=curl\n"}, false},
		{"yum locked", "yum", map[string]string{"yum/versionlock.conf": "[main]\nenabled = 1\n", "yum/versionlock.list": "0:sudo-1.8.19p2-11.amzn2.*\n"}, true},
		{"yum ignores dnf list", "yum", map[string]string{"dnf/versionlock.conf": "[main]\nenabled = 1\n", "dnf/versionlock.list": "curl\n"}, false},
		{"yum exclude", "yum", map[string]string{"yum.conf": "[main]\nexclude=kernel*\n"}, true},
		{"yum ignores excludepkgs", "yum", map[string]string{"yum.conf": "[main]\nexcludepkgs=kernel*\n"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, v := range []struct {
				p    *string
				name string
			}{
				{&dnfVersionlockConf, "dnf/versionlock.conf"}, {&dnfVersionlockList, "dnf/versionlock.list"},
				{&yumVersionlockConf, "yum/versionlock.conf"}, {&yumVersionlockList, "yum/versionlock.list"},
				{&dnfMainConf, "dnf.conf"}, {&yumMainConf, "yum.conf"},
			} {
				prev := *v.p
				*v.p = filepath.Join(dir, v.name)
				t.Cleanup(func() { *v.p = prev })
			}
			prevDirs := rpmRepoDirs
			rpmRepoDirs = []string{filepath.Join(dir, "repos"), filepath.Join(dir, "distro.repos")}
			t.Cleanup(func() { rpmRepoDirs = prevDirs })
			for name, body := range tc.files {
				write(t, filepath.Join(dir, name), strings.ReplaceAll(body, "LOCKLIST", filepath.Join(dir, "other.list")))
			}
			if got := DNFLocalLocks(tc.bin); got != tc.want {
				t.Errorf("DNFLocalLocks(%q) = %v, want %v", tc.bin, got, tc.want)
			}
		})
	}
}
