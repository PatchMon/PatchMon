// Package proxmox recognises Proxmox VE, Backup Server and Mail Gateway hosts, which report
// themselves as Debian in os-release.
package proxmox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Names of the products, as reported in the host's OS type.
const (
	VE            = "Proxmox VE"
	BackupServer  = "Proxmox Backup Server"
	MailGateway   = "Proxmox Mail Gateway"
	detectTimeout = 30 * time.Second
)

// proxmox-backup-client is left out on purpose: it is installed on ordinary Debian hosts.
var products = []struct{ pkg, name string }{
	{"pve-manager", VE},
	{"proxmox-backup-server", BackupServer},
	{"pmg-api", MailGateway},
}

// Product is the Proxmox product installed on a host.
type Product struct {
	Name    string
	Version string
}

var dpkgQuery = func(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "dpkg-query", args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.Output()
	var exitErr *exec.ExitError
	// dpkg-query exits 1 when any of the names is not installed and still lists the others.
	if ctx.Err() == nil && errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		err = nil
	}
	return string(out), err
}

// Detect returns the installed Proxmox product, or false when there is none. Proxmox VE comes first
// on a host that also runs Backup Server. An error means the host could not be checked, which is not
// the same as having no Proxmox product.
func Detect() (Product, bool, error) {
	if _, err := exec.LookPath("dpkg-query"); err != nil {
		return Product{}, false, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), detectTimeout)
	defer cancel()
	args := []string{"-W", "-f", "${Package}|${db:Status-Abbrev}|${Version}\n"}
	for _, p := range products {
		args = append(args, p.pkg)
	}
	out, err := dpkgQuery(ctx, args...)
	if err != nil {
		return Product{}, false, fmt.Errorf("checking for Proxmox packages: %w", err)
	}
	p, ok := parse(out)
	return p, ok, nil
}

func parse(output string) (Product, bool) {
	installed := map[string]string{}
	for line := range strings.Lines(output) {
		f := strings.Split(strings.TrimSpace(line), "|")
		if len(f) != 3 || len(f[1]) < 2 || f[1][1] == 'n' || f[1][1] == 'c' {
			continue
		}
		installed[f[0]] = f[2]
	}
	for _, p := range products {
		if v, ok := installed[p.pkg]; ok {
			return Product{Name: p.name, Version: displayVersion(v)}, true
		}
	}
	return Product{}, false
}

// displayVersion drops the package revision from versions such as 4.1.0-1, and keeps it where it is
// part of the product's own version, such as 7.4-17.
func displayVersion(v string) string {
	if v == "" {
		return "Unknown"
	}
	if upstream, _, ok := strings.Cut(v, "-"); ok && strings.Count(upstream, ".") >= 2 {
		return upstream
	}
	return v
}

// UpgradeMethod says how PatchMon upgrades the host and why.
func (p Product) UpgradeMethod() string {
	return "Full upgrade (dist-upgrade), because this is a " + p.Name + " host"
}
