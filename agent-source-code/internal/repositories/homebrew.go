package repositories

import (
	"strings"
	"time"

	"patchmon-agent/internal/homebrew"
	"patchmon-agent/pkg/models"

	"github.com/sirupsen/logrus"
)

// HomebrewManager reports Homebrew taps as repositories.
type HomebrewManager struct {
	logger *logrus.Logger
}

// NewHomebrewManager creates a Homebrew tap collector.
func NewHomebrewManager(logger *logrus.Logger) *HomebrewManager {
	return &HomebrewManager{logger: logger}
}

// GetRepositories lists the Homebrew taps. A Mac without Homebrew has none.
func (m *HomebrewManager) GetRepositories() ([]models.Repository, error) {
	if err := homebrew.Status(); err != nil {
		m.logger.WithError(err).Debug("Homebrew not available, no taps to report")
		return []models.Repository{}, nil
	}
	out, err := homebrew.Run(2*time.Minute, "tap-info", "--installed", "--json")
	if err != nil {
		return nil, err
	}
	taps, err := homebrew.ParseTapInfo(out)
	if err != nil {
		return nil, err
	}
	return tapsToRepositories(taps), nil
}

func tapsToRepositories(taps []homebrew.Tap) []models.Repository {
	repos := make([]models.Repository, 0, len(taps))
	for _, t := range taps {
		repos = append(repos, models.Repository{
			Name:      t.Name,
			URL:       t.Remote,
			RepoType:  "homebrew-tap",
			IsEnabled: true,
			IsSecure:  strings.HasPrefix(t.Remote, "https://") || strings.HasPrefix(t.Remote, "git@") || strings.HasPrefix(t.Remote, "ssh://"),
		})
	}
	return repos
}
