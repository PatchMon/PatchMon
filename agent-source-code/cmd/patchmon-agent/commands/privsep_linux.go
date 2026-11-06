//go:build linux

package commands

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"patchmon-agent/internal/harden"
	"patchmon-agent/internal/privileged"
)

const dockerSocket = "/var/run/docker.sock"

func convertedOnStart() bool {
	if os.Geteuid() != 0 {
		return false
	}
	o := hardenOptions(false)
	if harden.Marked(o) {
		return false
	}
	ini := o.DetectInit()
	if ini == harden.InitNone {
		return false
	}
	if ini == harden.InitSystemd && os.Getenv("INVOCATION_ID") == "" {
		return false
	}
	res, err := harden.Run(o)
	if err != nil {
		logger.WithError(err).Error("Privilege separation failed; the agent keeps running as root and retries on its next start")
		return false
	}
	if !res.Converted {
		if res.Skipped != "" {
			logger.WithField("reason", res.Skipped).Info("Privilege separation skipped; the agent keeps running as root")
		}
		return false
	}
	logger.Info("Privilege separation complete; waiting for the service manager to restart the agent as patchmon")
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, os.Interrupt)
	select {
	case <-sig:
	case <-time.After(60 * time.Second):
		logger.Warn("The service manager did not restart the agent within 60 seconds; exiting so it restarts on its own")
	}
	return true
}

func ensureDockerAccess() {
	if !useHelper() || !cfgManager.IsIntegrationEnabled("docker") {
		return
	}
	if _, err := os.Stat(dockerSocket); err != nil {
		return
	}
	conn, err := net.DialTimeout("unix", dockerSocket, 2*time.Second)
	if err == nil {
		_ = conn.Close()
		return
	}
	if !errors.Is(err, syscall.EACCES) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := privRunner().Run(ctx, &privileged.Request{Op: privileged.OpDockerGrant}, nil, nil)
	if err != nil {
		logger.WithError(err).Warn("Docker socket is not accessible and the privileged helper did not grant access")
		return
	}
	var out struct {
		Changed bool `json:"changed"`
	}
	if json.Unmarshal(res, &out) != nil || !out.Changed {
		return
	}
	logger.Info("Added patchmon to the docker group; restarting to pick up the new group")
	restartViaHelper(ctx)
}
