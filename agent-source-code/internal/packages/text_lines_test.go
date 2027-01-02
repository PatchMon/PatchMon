package packages

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
)

func TestParsersReadLinesOfAnyLength(t *testing.T) {
	long := strings.Repeat("9", 100_000)
	log := logrus.New()
	apt := NewAPTManager(log, CacheRefreshConfig{})
	dnf := NewDNFManager(log)
	bsd := &FreeBSDManager{logger: log}
	dnfInstalled := dnf.parseInstalledPackages("pmlong.noarch " + long + "-1 repo\njq.noarch 1.0-1 repo\n")
	bsdQuery, bsdRepos := bsd.parsePkgQuery("pmlong\t" + long + "\trepo\njq\t1.0\trepo\n")
	for name, got := range map[string][]string{
		"apt upgrade":        updateNames(apt.parseAPTUpgrade("Inst pmlong [1.0] (" + long + " Debian:12/stable [amd64])\nInst jq [1.0] (2.0 Debian:12/stable [amd64])\n")),
		"dpkg-query":         slices.Sorted(maps.Keys(apt.parseInstalledPackages("ii  pmlong 1.0 " + long + "\nii  jq 1.0 d\n"))),
		"dnf check-update":   updateNames(dnf.parseUpgradablePackages("pmlong.noarch "+long+"-1 repo\njq.noarch 2.0-1 repo\n", "dnf", dnfInstalled, nil)),
		"dnf list installed": slices.Sorted(maps.Keys(dnfInstalled)),
		"dnf updateinfo":     slices.Sorted(maps.Keys(dnf.parseSecurityPackages([]byte("RHSA-2026:1 Important/Sec. pmlong-" + long + "-1.noarch\nRHSA-2026:2 Important/Sec. jq-2.0-1.noarch\n")))),
		"pacman updates":     updateNames(NewPacmanManager(log).parseCheckUpdate("pmlong 1.0 -> " + long + "\njq 1.0 -> 2.0\n")),
		"pkg query":          slices.Sorted(maps.Keys(bsdQuery)),
		"pkg query repos":    slices.Sorted(maps.Keys(bsdRepos)),
		"pkg info":           slices.Sorted(maps.Keys(bsd.parseInstalledPackagesLegacy("pmlong-" + long + " d\njq-1.0 d\n"))),
		"pkg upgrade":        updateNames(bsd.parseUpgradeOutput("Installed packages to be UPGRADED:\n\tpmlong: 1.0 -> "+long+"\n\tjq: 1.0 -> 2.0\n", nil)),
		"pkg audit":          slices.Sorted(maps.Keys(bsd.parseAuditOutput("pmlong-" + long + " is vulnerable:\njq-1.0 is vulnerable:\n"))),
	} {
		slices.Sort(got)
		if !slices.Equal(got, []string{"jq", "pmlong"}) {
			t.Errorf("%s: got %q, want jq and pmlong", name, got)
		}
	}
}

func TestConfigReadersReadLinesOfAnyLength(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("# "+strings.Repeat("x", 100_000)+"\n"+body), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	oldConf, oldRelease := ucsBaseConf, zypperOSReleasePath
	t.Cleanup(func() { ucsBaseConf, zypperOSReleasePath = oldConf, oldRelease })
	ucsBaseConf = write("base.conf", "version/version: 5.2\nversion/patchlevel: 7\n")
	zypperOSReleasePath = write("os-release", "ID=\"opensuse-tumbleweed\"\n")
	if got := UCSRelease(); got != "5.2-7" {
		t.Errorf("UCS release = %q", got)
	}
	if !ZypperRolling() {
		t.Error("Tumbleweed was not recognised")
	}
	if !hasExclude(write("dnf.conf", "[main]\nexcludepkgs=kernel*\n"), []string{"excludepkgs"}) {
		t.Error("the exclude setting was not found")
	}
}

func TestTextLines(t *testing.T) {
	got := slices.Collect(textLines("a\r\n b \n\nc\r\r\nd"))
	if want := []string{"a", " b ", "", "c\r", "d"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
