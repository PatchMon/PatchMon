package macpackages

import (
	"errors"
	"io"
	"testing"
	"time"

	"patchmon-agent/internal/procgroup"

	"github.com/sirupsen/logrus"
)

func TestMacOSPackagesAbandonedWhenBrewIsKilledByStop(t *testing.T) {
	tr := procgroup.NewTracker()
	prevStopping, prevStatus, prevRun := agentStopping, brewStatus, brewRun
	t.Cleanup(func() { agentStopping, brewStatus, brewRun = prevStopping, prevStatus, prevRun })
	agentStopping = tr.Stopping
	brewStatus = func() error { return nil }
	brewRun = func(time.Duration, ...string) ([]byte, error) {
		tr.Stop(0)
		return nil, errors.New("signal: killed")
	}

	logger := logrus.New()
	logger.SetOutput(io.Discard)
	pkgs, err := NewMacOSManager(logger).GetPackages()
	if !errors.Is(err, procgroup.ErrStopping) {
		t.Fatalf("got %v, want ErrStopping", err)
	}
	if pkgs != nil {
		t.Fatalf("got %d packages from an abandoned collection", len(pkgs))
	}
}
