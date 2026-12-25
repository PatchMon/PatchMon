// Package vulnscan schedules the vulnerability inventory scan and uploads its result.
package vulnscan

import (
	"context"
	"errors"
	"hash/fnv"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"patchmon-agent/ee/vulninv"
	"patchmon-agent/internal/client"
	"patchmon-agent/internal/privileged"

	"github.com/sirupsen/logrus"
)

// Timeout bounds one scan.
const Timeout = 15 * time.Minute

const (
	scanInterval     = 24 * time.Hour
	unavailablePause = 7 * 24 * time.Hour
)

// ErrPolicyRefused means the host policy does not allow the inventory to be collected.
var ErrPolicyRefused = errors.New("refused by host policy")

// Scanner runs one inventory scan at a time with what the agent provides.
type Scanner struct {
	Logger    *logrus.Logger
	Collect   func(ctx context.Context) (*vulninv.Inventory, error)
	Send      func(ctx context.Context, inv *vulninv.Inventory) error
	PauseFile func() string
	// Warn logs a failure, quietly when the agent is stopping.
	Warn func(err error, msg string)

	running     atomic.Bool
	pauseMu     sync.Mutex
	pausedUntil time.Time
}

// Run collects and uploads one inventory; a scan already running makes this a no-op.
func (s *Scanner) Run(reason string, scheduled bool) {
	if scheduled && s.paused() {
		s.Logger.Debug("vuln scan skipped: the server recently reported the feature unavailable")
		return
	}
	if !s.running.CompareAndSwap(false, true) {
		s.Logger.WithField("reason", reason).Info("vuln scan already running, request dropped")
		return
	}
	defer s.running.Store(false)
	ctx, cancel := context.WithTimeout(context.Background(), Timeout)
	defer cancel()
	start := time.Now()
	inv, err := s.Collect(ctx)
	if errors.Is(err, ErrPolicyRefused) {
		s.pause()
		s.Logger.WithError(err).Info("vuln scan: host policy refuses collection; scheduled scans paused for a week")
		return
	}
	if err != nil {
		s.Warn(err, "vuln scan: collection failed")
		return
	}
	err = s.Send(ctx, inv)
	var ve *client.VulnInventoryError
	switch {
	case errors.As(err, &ve) && (ve.Status == http.StatusNotFound || ve.Status == http.StatusForbidden || (ve.Status == http.StatusPaymentRequired && strings.Contains(ve.Body, "module_not_available"))):
		s.pause()
		s.Logger.WithField("status", ve.Status).Info("vuln scan: server does not accept vulnerability inventories; scheduled scans paused for a week")
	case err != nil:
		s.Warn(err, "vuln scan: upload failed")
	default:
		s.resume()
		s.Logger.WithField("reason", reason).WithField("packages", len(inv.Packages)).
			WithField("collector_errors", len(inv.CollectorErrors)).
			WithField("duration", time.Since(start).Round(time.Second).String()).Info("vuln scan: inventory sent")
	}
}

func (s *Scanner) paused() bool {
	s.pauseMu.Lock()
	defer s.pauseMu.Unlock()
	if s.pausedUntil.IsZero() {
		if b, err := os.ReadFile(s.PauseFile()); err == nil {
			if t, err := time.Parse(time.RFC3339, strings.TrimSpace(string(b))); err == nil {
				s.pausedUntil = t
			}
		}
	}
	return time.Now().Before(s.pausedUntil)
}

func (s *Scanner) pause() {
	s.pauseMu.Lock()
	defer s.pauseMu.Unlock()
	s.pausedUntil = time.Now().Add(unavailablePause)
	_ = os.WriteFile(s.PauseFile(), []byte(s.pausedUntil.UTC().Format(time.RFC3339)), 0o600)
}

func (s *Scanner) resume() {
	s.pauseMu.Lock()
	defer s.pauseMu.Unlock()
	s.pausedUntil = time.Time{}
	_ = os.Remove(s.PauseFile())
}

func firstDelay(apiID string) time.Duration {
	h := fnv.New32a()
	_, _ = h.Write([]byte(apiID))
	return 10*time.Minute + time.Duration(h.Sum32()%1200)*time.Second
}

// Supported reports whether this OS has an inventory collector.
func Supported() bool {
	return runtime.GOOS == "linux" || runtime.GOOS == "darwin"
}

// Capable is whether this agent will collect an inventory if asked: a supported OS and a host policy that allows it.
func Capable() bool {
	if !Supported() {
		return false
	}
	pol, _ := privileged.LoadPolicy(privileged.PolicyPath)
	return pol.CheckVulnInventory() == nil
}

// WatchCapability closes the connection when two reads in a row disagree with what was announced on it, so the reconnect announces the new state; one read alone may catch policy.yaml mid-save.
func (s *Scanner) WatchCapability(announced bool, every time.Duration, capable func() bool, closeConn func(), done <-chan struct{}) {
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
			s.Logger.WithField("vuln_inventory", !announced).Info("Host policy for the vulnerability inventory changed; reconnecting to tell the server")
			closeConn()
			return
		}
	}
}

// Start runs a scan once a day on Linux and macOS, starting 10 to 30 minutes after start.
func (s *Scanner) Start(stopCh <-chan struct{}, apiID string) {
	if !Supported() {
		return
	}
	go func() {
		timer := time.NewTimer(firstDelay(apiID))
		defer timer.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-timer.C:
				s.Run("schedule", true)
				timer.Reset(scanInterval)
			}
		}
	}()
}
