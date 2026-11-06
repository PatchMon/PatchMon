package packages

import (
	"context"
	"fmt"
	"os/exec"
	"strings"

	"patchmon-agent/internal/logutil"
)

var (
	aptUpdateArgs  = []string{"update", "-qq"}
	apkRefreshArgs = []string{"update", "-q"}
	dnfRefreshArgs = []string{"makecache", "-q", "-y"}
)

// RefreshCache refreshes manager's metadata cache here; apk is skipped while a patch run holds it.
func RefreshCache(ctx context.Context, manager string) error {
	var name string
	var args []string
	switch manager {
	case "apt":
		name, args = (&APTManager{}).detectPackageManager(), aptUpdateArgs
	case "apk":
		select {
		case apkBusy <- struct{}{}:
			defer func() { <-apkBusy }()
		default:
			return nil
		}
		name, args = "apk", apkRefreshArgs
	case "dnf", "yum":
		name, args = manager, dnfRefreshArgs
	default:
		return fmt.Errorf("no cache refresh for package manager %q", manager)
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = commandKillDelay
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if len(msg) > 500 {
			msg = msg[len(msg)-500:]
		}
		return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, logutil.Sanitize(msg))
	}
	return nil
}
