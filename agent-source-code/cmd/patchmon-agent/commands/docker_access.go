package commands

import (
	"context"
	"sync"
	"time"

	"patchmon-agent/internal/client"
	"patchmon-agent/internal/logutil"
	"patchmon-agent/pkg/models"
)

// Docker access statuses reported as the docker integration status.
const (
	dockerAccessReady       = "ready"
	dockerAccessBlocked     = "blocked_by_policy"
	dockerAccessUnavailable = "unavailable"
	dockerAccessNone        = "none"
)

// dockerAccessResend re-sends an unchanged status before the server's stored copy expires.
const dockerAccessResend = 24 * time.Hour

type dockerAccessReport struct {
	mu      sync.Mutex
	status  string
	message string
	pending bool
	sentAt  time.Time
}

var dockerAccessNow = time.Now

var dockerAccessState dockerAccessReport

var sendDockerAccess = func(ctx context.Context, s *models.IntegrationSetupStatus) error {
	return client.New(cfgManager, logger).SendIntegrationSetupStatus(ctx, s)
}

// noteDockerAccess records the latest Docker access check. An unchanged result is not sent again,
// and "none" is sent only to clear a blocked or unavailable status this agent reported.
func noteDockerAccess(status, message string) {
	if status == "" {
		return
	}
	message = logutil.Sanitize(message)
	dockerAccessState.mu.Lock()
	defer dockerAccessState.mu.Unlock()
	if status == dockerAccessState.status && message == dockerAccessState.message {
		return
	}
	if status == dockerAccessNone {
		switch dockerAccessState.status {
		case "", dockerAccessNone, dockerAccessReady:
			return
		}
	}
	dockerAccessState.status, dockerAccessState.message, dockerAccessState.pending = status, message, true
	if status != dockerAccessReady && status != dockerAccessNone {
		logger.WithField("status", status).Warn("Docker integration cannot reach the Docker socket: " + message)
	}
}

// forceDockerAccessReport sends the current status again on the next flush.
func forceDockerAccessReport() {
	dockerAccessState.mu.Lock()
	defer dockerAccessState.mu.Unlock()
	if dockerAccessState.status != "" {
		dockerAccessState.pending = true
	}
}

func flushDockerAccess(ctx context.Context) {
	dockerAccessState.mu.Lock()
	stale := dockerAccessState.status != "" && dockerAccessState.status != dockerAccessNone &&
		dockerAccessNow().Sub(dockerAccessState.sentAt) >= dockerAccessResend
	if !dockerAccessState.pending && !stale {
		dockerAccessState.mu.Unlock()
		return
	}
	s := &models.IntegrationSetupStatus{
		Integration: "docker",
		Enabled:     cfgManager.IsIntegrationEnabled("docker"),
		Status:      dockerAccessState.status,
		Message:     dockerAccessState.message,
	}
	dockerAccessState.mu.Unlock()
	if err := sendDockerAccess(ctx, s); err != nil {
		logger.WithError(err).Debug("Could not report Docker access status; will retry")
		return
	}
	dockerAccessState.mu.Lock()
	if dockerAccessState.status == s.Status && dockerAccessState.message == s.Message {
		dockerAccessState.pending = false
		dockerAccessState.sentAt = dockerAccessNow()
	}
	dockerAccessState.mu.Unlock()
}

// watchDockerAccess re-runs check whenever fingerprint changes (policy.yaml edited, integration toggled)
// and reports the result, so a fix on the host takes effect without a restart.
func watchDockerAccess(every time.Duration, fingerprint func() string, check func(), done <-chan struct{}) {
	last := fingerprint()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		flushDockerAccess(ctx)
		cancel()
		select {
		case <-done:
			return
		case <-t.C:
			retryDeferredRestart()
			if fp := fingerprint(); fp != last {
				last = fp
				check()
			}
		}
	}
}
