package vulninv

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

const (
	dnfCheckUpdate = `
curl.x86_64                 7.76.1-44.el9_9.1          baseos
java-21-openjdk-headless.x86_64
                            1:21.0.9.0.10-1.el9        appstream
openssl-libs.x86_64         1:3.5.10-1.el9_9           baseos
openssl-libs.i686           1:3.5.10-1.el9_9           baseos
tzdata.noarch               2026b-1.el9                baseos
Obsoleting Packages
grub2-tools.x86_64          1:2.06-120.el9             baseos
`
	dnfCVEs = `CVE-2026-8927   Critical/Sec.  curl-7.76.1-40.el9_8.7.x86_64
RLSA-2026:1234  Critical/Sec.  curl-7.76.1-40.el9_8.7.x86_64
CVE-2026-8927   Critical/Sec.  curl-7.76.1-44.el9_9.1.x86_64
CVE-2026-9999   Critical/Sec.  curl-7.76.1-50.el9_9.x86_64
CVE-2026-0001   Low/Sec.       openssl-libs-1:3.5.10-1.el9_9.x86_64
CVE-2026-0002   Low/Sec.       excluded-1.0-1.el9.x86_64
`
	dnf5Info = `Name        : FEDORA-2026-5b05307c5f
Title       : dnf5-5.2.18.0-7.fc43
Type        : security
Description : Unlike CVE-2026-1111, this one matters.
Reference   : 
  Title     : CVE-2026-123177 dnf5: dnf5daemon-server: unauthenticated [fedora-all]
  Id        : 2573156
  Type      : bugzilla
  Url       : https://bugzilla.redhat.com/show_bug.cgi?id=2573156
Collection  : 
  Packages  : dnf5-5.2.18.0-7.fc43.src
            : curl-7.76.1-44.el9_9.1.x86_64
            : not-installed-1-1.fc43.x86_64

Name        : FEDORA-2026-d4dc4970f3
Title       : tzdata-2026b-1.el9
Reference   : 
  Title     : New release
Collection  : 
  Packages  : tzdata-2026b-1.el9.noarch
`
)

func exitError(t *testing.T, code int) error {
	t.Helper()
	err := exec.Command("/bin/sh", "-c", fmt.Sprintf("exit %d", code)).Run()
	return fmt.Errorf("dnf: %w", err)
}

// fakeDNF answers what answers has for a command line; any other fails as dnf 4 does, with its usage on stdout.
func fakeDNF(t *testing.T, answers map[string]string) func(args ...string) (string, error) {
	t.Helper()
	return func(args ...string) (string, error) {
		line := strings.Join(args, " ")
		out, ok := answers[line]
		switch {
		case !ok:
			return "usage: dnf [-c [config file]] [-q] [-v]\n", exitError(t, 1)
		case line == "-q check-update" && out != "":
			return out, exitError(t, checkUpdateFound)
		}
		return out, nil
	}
}

func TestRPMPendingFixes(t *testing.T) {
	dnf4, dnf5 := "4.14.0\n", "dnf5 version 5.2.18.0\n"
	all := []string{"curl 7.76.1-44.el9_9.1 [CVE-2026-8927]", "java-21-openjdk-headless 1:21.0.9.0.10-1.el9 []", "openssl-libs 1:3.5.10-1.el9_9 [CVE-2026-0001]", "tzdata 2026b-1.el9 []"}
	bare := []string{"curl 7.76.1-44.el9_9.1 []", "java-21-openjdk-headless 1:21.0.9.0.10-1.el9 []", "openssl-libs 1:3.5.10-1.el9_9 []", "tzdata 2026b-1.el9 []"}
	cases := []struct {
		name    string
		answers map[string]string
		want    []string
		err     string
	}{
		{"dnf 4", map[string]string{"-q check-update": dnfCheckUpdate, "--version": dnf4, "-q updateinfo list cves": dnfCVEs}, all, ""},
		{"dnf 5", map[string]string{"-q check-update": dnfCheckUpdate, "--version": dnf5, "-q advisory info --updates --security": dnf5Info},
			append([]string{"curl 7.76.1-44.el9_9.1 [CVE-2026-123177]"}, bare[1:]...), ""},
		{"only bug fixes", map[string]string{"-q check-update": dnfCheckUpdate, "--version": dnf4, "-q updateinfo list cves": "", "-q updateinfo list": "RLBA-2026:1 bugfix tzdata-2026b-1.el9.noarch\n"}, bare, ""},
		{"no advisories", map[string]string{"-q check-update": dnfCheckUpdate, "--version": dnf4, "-q updateinfo list cves": "", "-q updateinfo list": ""}, bare, "publish no advisories for the 4 pending updates"},
		{"updateinfo fails", map[string]string{"-q check-update": dnfCheckUpdate, "--version": dnf4}, bare, "exit status 1"},
		{"check-update fails", map[string]string{}, nil, "exit status 1"},
		{"no updates", map[string]string{"-q check-update": ""}, nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fixes, err := rpmPendingFixes(fakeDNF(t, c.answers))
			if (err == nil) != (c.err == "") || err != nil && !strings.Contains(err.Error(), c.err) {
				t.Errorf("error %v, want %q", err, c.err)
			}
			var got []string
			for _, f := range fixes {
				got = append(got, fmt.Sprintf("%s %s %v", f.Package, f.CandidateVersion, f.CVEs))
			}
			if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
				t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(c.want, "\n"))
			}
		})
	}
}

func TestARPMCommandThatFailsIsAnError(t *testing.T) {
	type answers = map[string]string
	managers := map[string]answers{
		"dnf 4": {"-q check-update": dnfCheckUpdate, "--version": "4.14.0\n", "-q updateinfo list cves": "", "-q updateinfo list": "RLBA-2026:1 bugfix tzdata-2026b-1.el9.noarch\n"},
		"dnf 5": {"-q check-update": dnfCheckUpdate, "--version": "dnf5 version 5.2.18.0\n", "-q advisory info --updates --security": "", "-q advisory list": "FEDORA-2026-1 bugfix None tzdata-2026b-1.fc43.noarch\n"},
		"yum":   {"-q check-update": dnfCheckUpdate, "--version": "3.4.3\n", "-q updateinfo list cves": "", "-q updateinfo list": "ALAS-2026-1 bugfix tzdata-2026b-1.amzn2.noarch\n"},
	}
	for name, good := range managers {
		if _, err := rpmPendingFixes(fakeDNF(t, good)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for command := range good {
			broken := func(out string, code int) func(args ...string) (string, error) {
				return func(args ...string) (string, error) {
					if strings.Join(args, " ") != command {
						return fakeDNF(t, good)(args...)
					}
					if code == 0 {
						return out, nil
					}
					return out, exitError(t, code)
				}
			}
			for what, run := range map[string]func(args ...string) (string, error){
				"fails without output": broken("", 1), "fails with its usage": broken("usage: dnf [-c [config file]]\n", 1), "fails with exit code 2": broken("", 2),
				"prints its usage": broken("Usage: yum [options] COMMAND\n", 0), "fails after some output": broken("curl.x86_64 7.76.1-44.el9 baseos\n", 1),
			} {
				if _, err := rpmPendingFixes(run); err == nil {
					t.Errorf("%s, %q %s: no error", name, command, what)
				}
			}
		}
	}
}

func TestHeldPackagesAreInTheInventory(t *testing.T) {
	got := ParseDpkgQuery("curl\t1-1\tamd64\tcurl\t1-1\tii \napt\t2-1\tamd64\tapt\t2-1\thi \nold\t3-1\tamd64\told\t3-1\trc \n")
	if len(got) != 2 || got[0].Held || got[1].Name != "apt" || !got[1].Held {
		t.Fatalf("got %+v", got)
	}
}
