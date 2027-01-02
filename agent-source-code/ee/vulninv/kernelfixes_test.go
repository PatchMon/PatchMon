package vulninv

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The files in testdata/changelogs are the changelogs that the packages of Ubuntu 22.04 and Debian 13 install, cut to their headers and CVEs.
func installed(name string) func() []byte {
	b, err := os.ReadFile("testdata/changelogs/" + strings.ReplaceAll(name, "+", "_") + ".txt")
	if err != nil {
		panic(err)
	}
	return packed(string(b))
}

func packed(text string) func() []byte {
	return func() []byte {
		var b bytes.Buffer
		z := gzip.NewWriter(&b)
		_, _ = z.Write([]byte(text))
		_ = z.Close()
		return b.Bytes()
	}
}

func unpack(t *testing.T, b []byte) string {
	t.Helper()
	z, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	text, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

const signedLog = "linux-signed (5.15.0-217.227) jammy; urgency=medium\n\nlinux-signed (5.15.0-198.208) jammy; urgency=medium\n"

func TestKernelFixes(t *testing.T) {
	const ga, hwe, cloud = "linux-modules-5.15.0-217-generic", "linux-modules-6.8.0-163-generic", "linux-image-6.12.124+deb13-cloud-amd64"
	image := func(release, version string) Package {
		source := "linux-signed"
		switch {
		case strings.Contains(release, "aws"):
			source += "-aws"
		case strings.HasPrefix(release, "6.8.0"):
			source += "-hwe-6.8"
		case strings.Contains(release, "amd64"):
			source += "-amd64"
		}
		return Package{Name: "linux-image-" + release, Version: version, Source: source}
	}
	old, patched, aws := image("5.15.0-198-generic", "5.15.0-198.208"), image("5.15.0-217-generic", "5.15.0-217.227"), image("5.15.0-1099-aws", "5.15.0-1099.106")
	newer := image("6.8.0-163-generic", "6.8.0-163.163~22.04.1")
	kernel := func(running, version string, installed ...string) Kernel {
		return Kernel{Running: running, RunningVersion: version, Installed: installed}
	}
	gaLog := unpack(t, installed(ga)())
	short := gaLog[:strings.Index(gaLog, "linux (5.15.0-204.214)")]
	cases := []struct {
		name    string
		kernel  Kernel
		pkgs    []Package
		files   map[string]func() []byte
		fetched string
		// versions and cves count what comes back, newest and oldest name the ends.
		versions, cves int
		newest, oldest string
		err            bool
		asked          string
	}{
		{"Ubuntu", kernel("5.15.0-198-generic", "", "5.15.0-217-generic", "5.15.0-198-generic"), []Package{old, patched, {Name: ga}},
			map[string]func() []byte{ga: installed(ga), "linux-image-5.15.0-217-generic": packed(signedLog)}, "", 8, 1132, "5.15.0-217.227", "5.15.0-199.209", false, ""},
		{"Ubuntu, patched kernel runs", kernel("5.15.0-217-generic", "", "5.15.0-217-generic", "5.15.0-198-generic"), []Package{old, patched, {Name: ga}},
			map[string]func() []byte{ga: installed(ga)}, "", 0, 0, "", "", false, ""},
		{"Ubuntu, a newer series beside the patched kernel", kernel("5.15.0-217-generic", "", "6.8.0-163-generic", "5.15.0-217-generic"), []Package{patched, newer, {Name: ga}, {Name: hwe}},
			map[string]func() []byte{ga: installed(ga), hwe: installed(hwe)}, "", 0, 0, "", "", false, ""},
		{"Ubuntu, another flavour beside the patched kernel", kernel("5.15.0-217-generic", "", "5.15.0-1099-aws", "5.15.0-217-generic"), []Package{patched, aws, {Name: ga}},
			map[string]func() []byte{ga: installed(ga)}, "", 0, 0, "", "", false, ""},
		{"Ubuntu, restarted into the old kernel", kernel("5.15.0-198-generic", "5.15.0-198.208", "5.15.0-217-generic", "5.15.0-198-generic"), []Package{old, patched, {Name: ga}},
			map[string]func() []byte{ga: installed(ga)}, "", 8, 1132, "5.15.0-217.227", "5.15.0-199.209", false, ""},
		{"Ubuntu, cut short", kernel("5.15.0-198-generic", "", "5.15.0-217-generic", "5.15.0-198-generic"), []Package{old, patched, {Name: ga}},
			map[string]func() []byte{ga: packed(short)}, gaLog, 8, 1132, "5.15.0-217.227", "5.15.0-199.209", false, ga},
		{"Ubuntu, cut short and offline", kernel("5.15.0-198-generic", "", "5.15.0-217-generic", "5.15.0-198-generic"), []Package{old, patched, {Name: ga}},
			map[string]func() []byte{ga: packed(short)}, "", 0, 0, "", "", true, ga},
		{"Ubuntu HWE", kernel("6.8.0-151-generic", "", "6.8.0-163-generic", "6.8.0-151-generic"), []Package{image("6.8.0-151-generic", "6.8.0-151.151~22.04.1"), newer, {Name: hwe}},
			map[string]func() []byte{hwe: installed(hwe)}, "", 3, 0, "6.8.0-163.163~22.04.1", "6.8.0-152.152~22.04.1", false, ""},
		{"Debian", kernel("6.12.111+deb13-cloud-amd64", "", "6.12.124+deb13-cloud-amd64", "6.12.111+deb13-cloud-amd64"),
			[]Package{image("6.12.111+deb13-cloud-amd64", "6.12.111-1"), image("6.12.124+deb13-cloud-amd64", "6.12.124-1")},
			map[string]func() []byte{cloud: installed(cloud)}, "", 0, 1112, "6.12.124-1", "", false, ""},
		{"Debian, from cloud-amd64 to amd64", kernel("6.12.111+deb13-amd64", "", "6.12.124+deb13-cloud-amd64", "6.12.111+deb13-amd64"),
			[]Package{image("6.12.111+deb13-amd64", "6.12.111-1"), image("6.12.124+deb13-cloud-amd64", "6.12.124-1")},
			map[string]func() []byte{cloud: installed(cloud)}, "", 0, 1112, "6.12.124-1", "", false, ""},
		{"Debian, updated in place", kernel("6.1.0-22-amd64", "6.1.98-1", "6.1.0-22-amd64"), []Package{image("6.1.0-22-amd64", "6.1.99-1")},
			map[string]func() []byte{"linux-image-6.1.0-22-amd64": packed("linux-signed-amd64 (6.1.99+1) bookworm; urgency=medium\n  * CVE-2026-0099\nlinux (6.1.98-1) bookworm; urgency=medium\n  * CVE-2026-0098\n")},
			"", 1, 1, "6.1.99-1", "6.1.99-1", false, ""},
		{"Debian backport", kernel("6.12.9+bpo-amd64", "", "6.12.12+bpo-amd64", "6.12.9+bpo-amd64"),
			[]Package{image("6.12.9+bpo-amd64", "6.12.9-1~bpo12+1"), image("6.12.12+bpo-amd64", "6.12.12-1~bpo12+1")},
			map[string]func() []byte{"linux-image-6.12.12+bpo-amd64": packed("linux-signed-amd64 (6.12.12+1~bpo12+1) bookworm-backports; urgency=medium\n  * Rebuild\nlinux (6.12.12-1) unstable; urgency=medium\n  * CVE-2026-0012\nlinux (6.12.9-1) unstable; urgency=medium\n  * CVE-2026-0009\n")},
			"", 2, 1, "6.12.12-1~bpo12+1", "6.12.12-1~bpo12+1", false, ""},
		{"Debian without documentation", kernel("6.12.111+deb13-cloud-amd64", "", "6.12.124+deb13-cloud-amd64"),
			[]Package{image("6.12.111+deb13-cloud-amd64", "6.12.111-1"), image("6.12.124+deb13-cloud-amd64", "6.12.124-1")}, nil, "", 0, 0, "", "", true, cloud},
		{"Proxmox", kernel("6.8.4-2-pve", "", "6.8.12-15-pve", "6.8.4-2-pve"), []Package{{Name: "proxmox-kernel-6.8.4-2-pve-signed", Version: "6.8.4-2"}}, nil, "", 0, 0, "", "", false, ""},
		{"a kernel of one's own", kernel("6.9.3-own", "", "6.9.3-own", "5.15.0-217-generic"), []Package{patched}, nil, "", 0, 0, "", "", false, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			asked := ""
			open := func(path string) (io.ReadCloser, error) {
				if b, ok := c.files[filepath.Base(filepath.Dir(path))]; ok {
					return io.NopCloser(bytes.NewReader(b())), nil
				}
				return nil, os.ErrNotExist
			}
			got, err := kernelFixes(t.Context(), &Inventory{Kernel: c.kernel, Packages: c.pkgs}, open, func(pkg string) (string, error) {
				asked = pkg
				if c.fetched == "" {
					return "", errors.New("offline")
				}
				return c.fetched, nil
			})
			ids := map[string]bool{}
			for _, f := range got {
				for _, id := range f.CVEs {
					ids[id] = true
				}
			}
			if (err != nil) != c.err || asked != c.asked {
				t.Errorf("error %v, asked %q", err, asked)
			}
			if c.versions > 0 && len(got) != c.versions || c.cves > 0 && len(ids) != c.cves || (c.versions+c.cves == 0) != (len(got) == 0) {
				t.Errorf("%d versions with %d CVEs, want %d with %d", len(got), len(ids), c.versions, c.cves)
			}
			if len(got) > 0 && (c.newest != "" && got[0].Version != c.newest || c.oldest != "" && got[len(got)-1].Version != c.oldest) {
				t.Errorf("from %s to %s, want %s to %s", got[0].Version, got[len(got)-1].Version, c.newest, c.oldest)
			}
		})
	}
}

func TestRunningKernelVersion(t *testing.T) {
	for _, c := range [][3]string{
		{"Ubuntu 5.15.0-198.208-generic 5.15.167\n", "Linux version 5.15.0-198-generic (buildd@x) #208-Ubuntu SMP", "5.15.0-198.208"},
		{"Ubuntu 6.8.0-163.163~22.04.1-generic 6.8.12\n", "", "6.8.0-163.163~22.04.1"},
		{"Ubuntu 6.8.0-40.40-generic-64k 6.8.12\n", "", "6.8.0-40.40"},
		{"", "Linux version 6.1.0-22-amd64 (debian-kernel@lists.debian.org) (gcc-12) #1 SMP PREEMPT_DYNAMIC Debian 6.1.94-1 (2024-06-21)\n", "6.1.94-1"},
		{"", "Linux version 6.12.9+bpo-amd64 (x) #1 SMP PREEMPT_DYNAMIC Debian 6.12.9-1~bpo12+1 (2025-01-19)\n", "6.12.9-1~bpo12+1"},
		{"", "Linux version 5.14.0-687.el9.x86_64 (mockbuild@x) #1 SMP PREEMPT_DYNAMIC Tue Dec 1 2026", ""},
	} {
		if got := RunningKernelVersion(c[0], c[1]); got != c[2] {
			t.Errorf("%q, want %q", got, c[2])
		}
	}
}

// The server has the same cases in TestLineOf.
func TestKernelLine(t *testing.T) {
	for _, c := range [][4]string{
		{"linux-signed", "5.15.0-217.227", "linux", ":5.15"},
		{"linux", "5.15.0-217.227", "linux", ":5.15"},
		{"linux-meta", "5.15.0.217.182", "linux", ":5.15"},
		{"linux-signed-hwe-6.8", "6.8.0-163.163~22.04.1", "linux-hwe-6.8", ":6.8"},
		{"linux-meta-aws-6.8", "6.8.0-1040.42~22.04.1", "linux-aws-6.8", ":6.8"},
		{"linux-restricted-signatures-aws", "6.8.0-1040.42", "linux-aws", ":6.8"},
		{"linux-signed-amd64", "6.12.111-1", "linux", ":6.12"},
		{"linux-signed-6.1-arm64", "6.1.140-1~deb11u1", "linux-6.1", ":6.1"},
		{"linux", "1:6.12.47-1+rpt1", "linux", "1:6.12"},
		{"linux", "0:6.12.47-1", "linux", ":6.12"},
	} {
		if got := kernelLine(c[0], c[1]); got != c[2]+" "+c[3] {
			t.Errorf("%s %s: %s", c[0], c[1], got)
		}
	}
}
