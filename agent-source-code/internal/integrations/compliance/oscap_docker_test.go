package compliance

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
)

type tarEntry struct {
	name, link, body string
	typ              byte
}

func makeTar(t *testing.T, entries []tarEntry) io.Reader {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, Typeflag: e.typ, Linkname: e.link, Mode: 0o644, Size: int64(len(e.body))}
		if e.typ != tar.TypeReg {
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if e.typ == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}

func TestExtractTarKeepsOnlyScannedPathsInsideRoot(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	err := extractTar(makeTar(t, []tarEntry{
		{name: "usr/lib/os-release", typ: tar.TypeReg, body: "ID=\"rhel\"\nVERSION_ID=\"8.6\"\n"},
		{name: "etc/os-release", typ: tar.TypeSymlink, link: "/usr/lib/os-release"},
		{name: "var/lib/rpm/Packages", typ: tar.TypeReg, body: "rpmdb"},
		{name: "./etc/redhat-release", typ: tar.TypeReg, body: "Red Hat"},
		{name: "usr/bin/bash", typ: tar.TypeReg, body: "not wanted"},
		{name: "../etc/escape", typ: tar.TypeReg, body: "x"},
		{name: "etc/../../escape", typ: tar.TypeReg, body: "x"},
		{name: "etc/evil", typ: tar.TypeSymlink, link: "../../" + outside},
		{name: "etc/dev", typ: tar.TypeChar},
	}), root, 1<<20)
	if err != nil {
		t.Fatal(err)
	}

	for _, p := range []string{"var/lib/rpm/Packages", "etc/redhat-release"} {
		if _, err := os.Stat(filepath.Join(root, p)); err != nil {
			t.Errorf("%s not extracted: %v", p, err)
		}
	}
	for _, p := range []string{"usr/bin/bash", "etc/escape", "escape", "etc/dev", "etc/evil"} {
		if _, err := os.Lstat(filepath.Join(root, p)); err == nil {
			t.Errorf("%s should not have been extracted", p)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(root), "escape")); err == nil {
		t.Error("entry escaped the root")
	}
	link, err := os.Readlink(filepath.Join(root, "etc/os-release"))
	if err != nil || filepath.IsAbs(link) {
		t.Fatalf("absolute symlink not rewritten: %q %v", link, err)
	}
	id, ver := readOSRelease(root)
	if id != "rhel" || ver != "8.6" {
		t.Fatalf("readOSRelease = %q %q", id, ver)
	}
}

func TestExtractTarStaysInsideRootThroughSymlinks(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	// A symlink already in root that points outside must not carry writes out.
	if err := os.Symlink(outside, filepath.Join(root, "etc")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	_ = extractTar(makeTar(t, []tarEntry{
		{name: "etc/passwd", typ: tar.TypeReg, body: "x"},
		{name: "etc/link", typ: tar.TypeSymlink, link: "/usr/lib/os-release"},
	}), root, 1<<20)
	for _, p := range []string{"passwd", "link"} {
		if _, err := os.Lstat(filepath.Join(outside, p)); err == nil {
			t.Errorf("%s was written outside the root", p)
		}
	}
}

func TestExtractTarSizeLimit(t *testing.T) {
	err := extractTar(makeTar(t, []tarEntry{{name: "etc/big", typ: tar.TypeReg, body: strings.Repeat("a", 100)}}), t.TempDir(), 10)
	if err == nil {
		t.Fatal("expected size limit error")
	}
}

func TestRHELMajor(t *testing.T) {
	for _, tc := range []struct {
		id, ver string
		want    int
	}{{"rhel", "8.6", 8}, {"rhel", "9", 9}, {"rhel", "10.1", 10}} {
		got, err := rhelMajor(tc.id, tc.ver)
		if err != nil || got != tc.want {
			t.Errorf("rhelMajor(%q,%q) = %d, %v", tc.id, tc.ver, got, err)
		}
	}
	for _, tc := range [][2]string{{"ubuntu", "24.04"}, {"rocky", "9.4"}, {"", ""}, {"rhel", "x"}, {"rhel", "5"}} {
		if _, err := rhelMajor(tc[0], tc[1]); !errors.Is(err, ErrUnsupportedImage) {
			t.Errorf("rhelMajor(%q,%q) err = %v, want ErrUnsupportedImage", tc[0], tc[1], err)
		}
	}
}

func TestParseOVALEvalOutput(t *testing.T) {
	out := "Definition oval:com.redhat.rhsa:def:202698115: true\n" +
		"Definition oval:com.redhat.rhsa:def:202699865: false\n" +
		"Definition oval:com.redhat.rhba:def:20192715098: not applicable\n" +
		"Evaluation done.\n"
	vuln, n := parseOVALEvalOutput(out)
	if n != 3 || len(vuln) != 1 || !vuln["oval:com.redhat.rhsa:def:202698115"] {
		t.Fatalf("got %v, %d", vuln, n)
	}
}

func TestParseAdvisoriesAndBuildScan(t *testing.T) {
	f, err := os.Open("testdata/mini.oval.xml")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	advs, err := parseAdvisories(f, map[string]bool{
		"oval:com.redhat.rhsa:def:202698115": true,
		"oval:com.redhat.rhsa:def:202600001": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(advs) != 2 {
		t.Fatalf("got %d advisories", len(advs))
	}
	gcc := advs[0]
	if gcc.ID != "RHSA-2026:98115" || gcc.Severity != "Moderate" || len(gcc.CVEs) != 2 || gcc.URL != "https://access.redhat.com/errata/RHSA-2026:98115" {
		t.Fatalf("gcc advisory = %+v", gcc)
	}

	scan := buildImageScan(advs)
	if scan.Failed != 2 || scan.TotalRules != 2 || scan.Score != 93 {
		t.Fatalf("scan = failed %d total %d score %v", scan.Failed, scan.TotalRules, scan.Score)
	}
	if r := scan.Results[1]; r.RuleID != "RHSA-2026:0001" || r.Severity != "high" || r.Finding != "CVE-2026-0001" || r.Status != "fail" {
		t.Fatalf("result = %+v", r)
	}

	clean := buildImageScan(nil)
	if clean.Passed != 1 || clean.Score != 100 || clean.Results[0].Status != "pass" {
		t.Fatalf("clean scan = %+v", clean)
	}
}

func TestFeedPathDownloadsCachesAndFallsBack(t *testing.T) {
	bz, err := os.ReadFile("testdata/mini.oval.xml.bz2")
	if err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int32
	var fail atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if fail.Load() || r.URL.Path != "/RHEL8/rhel-8.oval.xml.bz2" {
			http.Error(w, "nope", http.StatusNotFound)
			return
		}
		_, _ = w.Write(bz)
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	s := &OscapDockerScanner{
		logger:   logrus.New(),
		client:   srv.Client(),
		cacheDir: filepath.Join(t.TempDir(), "rhel-oval"),
		feedURL: func(major int) string {
			return srv.URL + "/RHEL" + string(rune('0'+major)) + "/rhel-" + string(rune('0'+major)) + ".oval.xml.bz2"
		},
		now: func() time.Time { return now },
	}
	ctx := context.Background()

	p, err := s.feedPath(ctx, 8)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := os.ReadFile("testdata/mini.oval.xml")
	got, _ := os.ReadFile(p)
	if !bytes.Equal(got, want) {
		t.Fatal("cached feed does not match the decompressed fixture")
	}
	info, _ := os.Stat(s.cacheDir)
	// Windows has no Unix permission bits; oscap-docker only runs on Linux.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Errorf("cache dir mode = %v", info.Mode().Perm())
	}

	// Fresh cache: no request.
	if _, err := s.feedPath(ctx, 8); err != nil || hits.Load() != 1 {
		t.Fatalf("fresh cache refetched: hits %d err %v", hits.Load(), err)
	}

	// Stale cache and a failing server: the stale copy is used.
	_ = os.Chtimes(p, now.Add(-48*time.Hour), now.Add(-48*time.Hour))
	fail.Store(true)
	if _, err := s.feedPath(ctx, 8); err != nil || hits.Load() != 2 {
		t.Fatalf("stale fallback: hits %d err %v", hits.Load(), err)
	}

	// No cache and a failing server: an error.
	if _, err := s.feedPath(ctx, 9); err == nil {
		t.Fatal("expected an error for a missing feed")
	}
}

// TestScanImageLive scans real images. It needs oscap, a Docker daemon and
// network access, so it only runs when PATCHMON_LIVE_CVE_IMAGES is set to a
// comma-separated list of images.
func TestScanImageLive(t *testing.T) {
	images := os.Getenv("PATCHMON_LIVE_CVE_IMAGES")
	if images == "" {
		t.Skip("set PATCHMON_LIVE_CVE_IMAGES to run")
	}
	logger := logrus.New()
	logger.SetLevel(logrus.DebugLevel)
	s := NewOscapDockerScanner(logger)
	if !s.IsAvailable() {
		t.Fatal("scanner not available")
	}
	if dir := os.Getenv("PATCHMON_LIVE_CVE_CACHE"); dir != "" {
		s.cacheDir = dir
	}
	for _, img := range strings.Split(images, ",") {
		scan, err := s.ScanImage(context.Background(), img)
		if err != nil {
			t.Logf("%s: error: %v (unsupported=%v)", img, err, errors.Is(err, ErrUnsupportedImage))
			continue
		}
		t.Logf("%s: %s score=%.0f failed=%d total=%d", img, scan.ProfileName, scan.Score, scan.Failed, scan.TotalRules)
		for i, r := range scan.Results {
			if i == 3 {
				break
			}
			t.Logf("  %s [%s] %s | %s", r.RuleID, r.Severity, r.Title, r.Finding)
		}
	}
}
