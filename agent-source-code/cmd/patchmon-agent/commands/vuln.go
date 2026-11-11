package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"patchmon-agent/internal/client"
	"patchmon-agent/internal/pkgversion"
	"patchmon-agent/internal/privileged"
	"patchmon-agent/internal/vulninv"

	"github.com/spf13/cobra"
)

const (
	vulnScanTimeout      = 15 * time.Minute
	vulnScanInterval     = 24 * time.Hour
	vulnUnavailablePause = 7 * 24 * time.Hour
)

var errVulnPolicyRefused = errors.New("refused by host policy")

var (
	vulnScanRunning  atomic.Bool
	vulnPauseMu      sync.Mutex
	vulnPausedUntil  time.Time
	vulnScanPrintOut bool
)

var vulnScanCmd = &cobra.Command{
	Use:   "vuln-scan",
	Short: "Collect the vulnerability inventory and send it to the server",
	RunE: func(_ *cobra.Command, _ []string) error {
		ctx, cancel := context.WithTimeout(context.Background(), vulnScanTimeout)
		defer cancel()
		inv, err := collectVulnInventory(ctx)
		if err != nil {
			return err
		}
		if vulnScanPrintOut {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(inv)
		}
		return client.New(cfgManager, logger).SendVulnInventory(ctx, inv)
	},
}

func init() {
	vulnScanCmd.Flags().BoolVar(&vulnScanPrintOut, "print", false, "print the inventory as JSON instead of sending it")
	rootCmd.AddCommand(vulnScanCmd)
}

func collectVulnInventory(ctx context.Context) (*vulninv.Inventory, error) {
	if !useHelper() {
		if vulnSupported() {
			if pol, _ := privileged.LoadPolicy(privileged.PolicyPath); pol.CheckVulnInventory() != nil {
				return nil, fmt.Errorf("%w: %w", errVulnPolicyRefused, pol.CheckVulnInventory())
			}
		}
		return vulninv.Collect(ctx, vulninv.Options{AgentVersion: pkgversion.Version}), nil
	}
	res, err := privRunner().Run(ctx, &privileged.Request{Op: privileged.OpVulnCollect}, nil, nil)
	if err != nil {
		var re *privileged.RemoteError
		if errors.As(err, &re) && re.Code == privileged.ExitPolicy {
			return nil, fmt.Errorf("%w: %w", errVulnPolicyRefused, err)
		}
		return nil, fmt.Errorf("vulnerability inventory via the privileged helper: %w", err)
	}
	var inv vulninv.Inventory
	if err := json.Unmarshal(res, &inv); err != nil {
		return nil, fmt.Errorf("decoding vulnerability inventory: %w", err)
	}
	return &inv, nil
}

// runVulnScan collects and uploads one inventory; a scan already running makes this a no-op.
func runVulnScan(reason string, scheduled bool) {
	if scheduled && vulnPaused() {
		logger.Debug("vuln scan skipped: the server recently reported the feature unavailable")
		return
	}
	if !vulnScanRunning.CompareAndSwap(false, true) {
		logger.WithField("reason", reason).Info("vuln scan already running, request dropped")
		return
	}
	defer vulnScanRunning.Store(false)
	ctx, cancel := context.WithTimeout(context.Background(), vulnScanTimeout)
	defer cancel()
	start := time.Now()
	inv, err := collectVulnInventory(ctx)
	if errors.Is(err, errVulnPolicyRefused) {
		pauseVuln()
		logger.WithError(err).Info("vuln scan: host policy refuses collection; scheduled scans paused for a week")
		return
	}
	if err != nil {
		logger.WithError(err).Warn("vuln scan: collection failed")
		return
	}
	err = client.New(cfgManager, logger).SendVulnInventory(ctx, inv)
	var ve *client.VulnInventoryError
	switch {
	case errors.As(err, &ve) && (ve.Status == http.StatusNotFound || ve.Status == http.StatusForbidden || (ve.Status == http.StatusPaymentRequired && strings.Contains(ve.Body, "module_not_available"))):
		pauseVuln()
		logger.WithField("status", ve.Status).Info("vuln scan: server does not accept vulnerability inventories; scheduled scans paused for a week")
	case err != nil:
		logger.WithError(err).Warn("vuln scan: upload failed")
	default:
		resumeVuln()
		logger.WithField("reason", reason).WithField("packages", len(inv.Packages)).
			WithField("collector_errors", len(inv.CollectorErrors)).
			WithField("duration", time.Since(start).Round(time.Second).String()).Info("vuln scan: inventory sent")
	}
}

func vulnPauseFile() string {
	return filepath.Join(filepath.Dir(cfgManager.GetConfigFile()), "vuln-pause")
}

func vulnPaused() bool {
	vulnPauseMu.Lock()
	defer vulnPauseMu.Unlock()
	if vulnPausedUntil.IsZero() {
		if b, err := os.ReadFile(vulnPauseFile()); err == nil {
			if t, err := time.Parse(time.RFC3339, strings.TrimSpace(string(b))); err == nil {
				vulnPausedUntil = t
			}
		}
	}
	return time.Now().Before(vulnPausedUntil)
}

func pauseVuln() {
	vulnPauseMu.Lock()
	defer vulnPauseMu.Unlock()
	vulnPausedUntil = time.Now().Add(vulnUnavailablePause)
	_ = os.WriteFile(vulnPauseFile(), []byte(vulnPausedUntil.UTC().Format(time.RFC3339)), 0o600)
}

func resumeVuln() {
	vulnPauseMu.Lock()
	defer vulnPauseMu.Unlock()
	vulnPausedUntil = time.Time{}
	_ = os.Remove(vulnPauseFile())
}

func vulnFirstDelay(apiID string) time.Duration {
	h := fnv.New32a()
	_, _ = h.Write([]byte(apiID))
	return 10*time.Minute + time.Duration(h.Sum32()%1200)*time.Second
}

func vulnSupported() bool {
	return runtime.GOOS == "linux" || runtime.GOOS == "darwin"
}

// vulnCapable is whether this agent will collect an inventory if asked: a supported OS and a host policy that allows it.
func vulnCapable() bool {
	if !vulnSupported() {
		return false
	}
	pol, _ := privileged.LoadPolicy(privileged.PolicyPath)
	return pol.CheckVulnInventory() == nil
}

// watchVulnCapability closes the connection when two reads in a row disagree with what was announced on it, so the reconnect announces the new state; one read alone may catch policy.yaml mid-save.
func watchVulnCapability(announced bool, every time.Duration, capable func() bool, closeConn func(), done <-chan struct{}) {
	t := time.NewTicker(every)
	defer t.Stop()
	disagreed := false
	for {
		select {
		case <-done:
			return
		case <-t.C:
			if capable() == announced {
				disagreed = false
				continue
			}
			if !disagreed {
				disagreed = true
				continue
			}
			logger.WithField("vuln_inventory", !announced).Info("Host policy for the vulnerability inventory changed; reconnecting to tell the server")
			closeConn()
			return
		}
	}
}

// startVulnScheduler runs a scan once a day on Linux and macOS, starting 10 to 30 minutes after start.
func startVulnScheduler(stopCh <-chan struct{}, apiID string) {
	if !vulnSupported() {
		return
	}
	go func() {
		timer := time.NewTimer(vulnFirstDelay(apiID))
		defer timer.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-timer.C:
				runVulnScan("schedule", true)
				timer.Reset(vulnScanInterval)
			}
		}
	}()
}
