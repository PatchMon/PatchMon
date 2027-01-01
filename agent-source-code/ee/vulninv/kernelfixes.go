package vulninv

import (
	"bufio"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
)

// maxChangelogBytes bounds what is read of an unpacked changelog. Debian's for a kernel has 4.6 MB, and reading ends at the running version.
const maxChangelogBytes = 8 << 20

var (
	ubuntuSignatureRe = regexp.MustCompile(`^Ubuntu (\S+)-[a-z]\S* `)
	debianVersionRe   = regexp.MustCompile(` Debian (\S+) \(\d{4}-\d\d-\d\d\)`)
	kernelImageRe     = regexp.MustCompile(`^linux-image-(?:unsigned-)?(\d+\.\d+\.\d+.*)$`)
	kernelWrapperRe   = regexp.MustCompile(`^linux-(?:signed|meta|restricted-signatures)(-|$)`)
	signedArchRe      = regexp.MustCompile(`^(linux-signed.*)-(?:amd64|arm64|i386)$`)
)

// RunningKernelVersion returns the package version of the running kernel from /proc/version_signature (Ubuntu) or /proc/version (Debian), or "".
// The package can already be a newer one under the same name.
func RunningKernelVersion(signature, version string) string {
	if m := ubuntuSignatureRe.FindStringSubmatch(signature); m != nil {
		return m[1]
	}
	if m := debianVersionRe.FindStringSubmatch(version); m != nil {
		return m[1]
	}
	return ""
}

func openChangelog(path string) (io.ReadCloser, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	return os.Open(path)
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// kernelLine names the source, epoch and series of a kernel, as lineOf does on the server: versions say something about each other only within one.
func kernelLine(source, version string) string {
	source = signedArchRe.ReplaceAllString(source, "$1")
	source = kernelWrapperRe.ReplaceAllString(source, "linux$1")
	epoch := ""
	if e, v, ok := strings.Cut(version, ":"); ok {
		epoch, version = strings.TrimLeft(e, "0"), v
	}
	parts := strings.SplitN(version, ".", 3)
	return source + " " + epoch + ":" + strings.Join(parts[:min(len(parts), 2)], ".")
}

// kernelFixes lists what the newest installed Debian or Ubuntu kernel of the line that runs fixes since the running one. It reads
// the changelog that the kernel's packages installed, and asks fetch for it when that is missing or does not go back to the running version.
// A changelog that does not go back that far gives nothing, because it cannot tell which fixes the running kernel has.
func kernelFixes(ctx context.Context, inv *Inventory, open func(string) (io.ReadCloser, error), fetch func(string) (string, error)) ([]KernelFix, error) {
	running, line := "", ""
	for _, p := range inv.Packages {
		if p.Name == "linux-image-"+inv.Kernel.Running || p.Name == "linux-image-unsigned-"+inv.Kernel.Running {
			running = p.Version
			if inv.Kernel.RunningVersion != "" {
				running = inv.Kernel.RunningVersion
			}
			line = kernelLine(p.Source, running)
			break
		}
	}
	if running == "" {
		return nil, nil
	}
	newest, installed := "", running
	for _, p := range inv.Packages {
		if m := kernelImageRe.FindStringSubmatch(p.Name); m != nil && !strings.HasSuffix(p.Name, "-dbg") && kernelLine(p.Source, p.Version) == line && CompareKernel(p.Version, installed) > 0 {
			newest, installed = strings.TrimSuffix(m[1], "-unsigned"), p.Version
		}
	}
	if newest == "" {
		return nil, nil
	}
	modules := slices.ContainsFunc(inv.Packages, func(p Package) bool { return p.Name == "linux-modules-"+newest })
	for _, file := range []string{"linux-modules-" + newest + "/changelog.Debian.gz", "linux-image-" + newest + "/changelog.gz",
		"linux-image-" + newest + "/changelog.Debian.gz", "linux-image-unsigned-" + newest + "/changelog.Debian.gz"} {
		if fixes, ok := installedChangelog(ctx, open, "/usr/share/doc/"+file, running, installed); ok {
			return fixes, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	pkg := "linux-image-" + newest
	if modules {
		pkg = "linux-modules-" + newest
	}
	text, err := fetch(pkg)
	if err != nil {
		return nil, fmt.Errorf("the changelog of the installed kernel %s does not go back to the running one: %w", newest, err)
	}
	fixes, ok := kernelChangelog(strings.NewReader(text), running, installed)
	if !ok {
		return nil, fmt.Errorf("the changelog of the installed kernel %s does not go back to the running one", newest)
	}
	return fixes, nil
}

func installedChangelog(ctx context.Context, open func(string) (io.ReadCloser, error), path, running, installed string) ([]KernelFix, bool) {
	f, err := open(path)
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	z, err := gzip.NewReader(ctxReader{ctx, f})
	if err != nil {
		return nil, false
	}
	return kernelChangelog(io.LimitReader(z, maxChangelogBytes), running, installed)
}

// kernelChangelog returns the versions newer than running with their CVEs. It reports false unless the changelog is of the kernel itself, not of
// its signatures or meta packages, and goes back to running.
func kernelChangelog(r io.Reader, running, installed string) ([]KernelFix, bool) {
	var fixes []KernelFix
	kernel := false
	// A kernel rebuilt for an older release (6.12.12-1~bpo12+1) keeps the entries of the original.
	rebuild := ""
	if i := strings.IndexByte(installed, '~'); i >= 0 {
		rebuild = installed[i:]
	}
	lines := bufio.NewScanner(r)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		line := lines.Text()
		if m := changelogHeaderRe.FindStringSubmatch(line); m != nil {
			version := m[2]
			if !strings.Contains(version, "-") {
				version = strings.Replace(version, "+", "-", 1)
			}
			kernel = kernel || !strings.Contains(m[1], "-signed") && !strings.Contains(m[1], "-meta")
			if CompareKernel(version, running) <= 0 {
				return fixes, kernel && (version == running || strings.HasPrefix(running, version+"~"))
			}
			if !strings.Contains(version, "~") {
				version += rebuild
			}
			fixes = append(fixes, KernelFix{Version: version, CVEs: []string{}})
			continue
		}
		if len(fixes) > 0 {
			last := &fixes[len(fixes)-1]
			for _, id := range cveRe.FindAllString(line, -1) {
				if !slices.Contains(last.CVEs, id) {
					last.CVEs = append(last.CVEs, id)
				}
			}
		}
	}
	return nil, false
}
