package macos

import (
	"context"
	"fmt"
	"math/rand/v2"
	"time"

	"patchmon-agent/internal/logutil"

	"github.com/sirupsen/logrus"
)

const (
	macToolsFailurePath = "/etc/patchmon/mac_tools_failure.json"
	macToolsInterval    = 6 * time.Hour
	macToolsMaxJitter   = 30 * time.Minute
)

// MacToolsSchedule checks for Homebrew on a schedule with what the agent provides.
type MacToolsSchedule struct {
	Logger      *logrus.Logger
	Enabled     func() bool
	ApplyPolicy func()
	Record      func(MacToolsStatus)
}

func (s *MacToolsSchedule) installer() *MacToolsInstaller {
	return &MacToolsInstaller{
		BrewPresent: HomebrewPresent,
		ConsoleUser: CurrentConsoleUser,
		IsAdmin:     IsAdmin,
		InstallHomebrew: func(ctx context.Context) error {
			s.Logger.Info("Installing Homebrew from its signed package...")
			return InstallHomebrewPkg(ctx, func() error {
				cu, err := CurrentConsoleUser()
				if err != nil || !IsAdmin(cu) {
					return fmt.Errorf("%w: the administrator logged out before Homebrew could install", ErrInstallDeferred)
				}
				return nil
			})
		},
		Now:         time.Now,
		FailurePath: macToolsFailurePath,
		OnStatus: func(st MacToolsStatus) {
			if st.LastError != "" {
				s.Logger.WithField("error", logutil.Sanitize(st.LastError)).Warn("Homebrew install did not complete")
			}
			s.Record(st)
		},
	}
}

// Start runs in the background so a slow download never delays reports. The
// jitter spreads a fleet's first GitHub API calls.
func (s *MacToolsSchedule) Start(ctx context.Context) {
	go func() {
		s.Record(s.installer().Snapshot(s.Enabled()))
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Duration(rand.Int64N(int64(macToolsMaxJitter)))):
		}
		for {
			s.cycle(ctx)
			select {
			case <-ctx.Done():
				return
			case <-time.After(macToolsInterval):
			}
		}
	}()
}

func (s *MacToolsSchedule) cycle(ctx context.Context) {
	s.ApplyPolicy()
	inst := s.installer()
	if !s.Enabled() {
		s.Record(inst.Snapshot(false))
		return
	}
	inst.Run(ctx)
}
