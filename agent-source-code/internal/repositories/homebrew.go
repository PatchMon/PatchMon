package repositories

import (
	"strings"
	"time"

	"patchmon-agent/internal/homebrew"
	"patchmon-agent/internal/macos"
	"patchmon-agent/pkg/models"

	"github.com/sirupsen/logrus"
)

// HomebrewManager reports a Mac's package sources: Homebrew taps, plus the Mac
// App Store and Apple Software Update when packages come from them.
type HomebrewManager struct {
	logger *logrus.Logger
}

// NewHomebrewManager creates a macOS repository collector.
func NewHomebrewManager(logger *logrus.Logger) *HomebrewManager {
	return &HomebrewManager{logger: logger}
}

// GetRepositories lists the taps and the Apple sources in use.
func (m *HomebrewManager) GetRepositories() ([]models.Repository, error) {
	var taps []homebrew.Tap
	if err := homebrew.Status(); err != nil {
		m.logger.WithError(err).Debug("Homebrew not available, no taps to report")
	} else if out, err := homebrew.Run(2*time.Minute, "tap-info", "--installed", "--json"); err != nil {
		m.logger.WithError(err).Warn("brew tap-info failed")
	} else if taps, err = homebrew.ParseTapInfo(out); err != nil {
		m.logger.WithError(err).Warn("Failed to parse brew tap-info")
	}

	updates, err := macos.ListSoftwareUpdates()
	if err != nil {
		m.logger.WithError(err).Debug("softwareupdate list failed during repository collection")
	}
	return macRepositories(taps, macos.HasAppStoreApps(), len(updates) > 0), nil
}

// macRepositories sets Distribution to the repository name because the server
// dedupes repositories by URL, distribution and components, and official taps
// served from the JSON API share one URL.
func macRepositories(taps []homebrew.Tap, appStore, softwareUpdate bool) []models.Repository {
	repos := make([]models.Repository, 0, len(taps)+2)
	for _, t := range taps {
		repos = append(repos, models.Repository{
			Name:         t.Name,
			URL:          t.Remote,
			Distribution: t.Name,
			RepoType:     "homebrew-tap",
			IsEnabled:    true,
			IsSecure:     strings.HasPrefix(t.Remote, "https://") || strings.HasPrefix(t.Remote, "git@") || strings.HasPrefix(t.Remote, "ssh://"),
		})
	}
	if appStore {
		repos = append(repos, models.Repository{
			Name:         macos.AppStoreRepoName,
			URL:          "https://apps.apple.com",
			Distribution: macos.AppStoreRepoName,
			RepoType:     "app-store",
			IsEnabled:    true,
			IsSecure:     true,
		})
	}
	if softwareUpdate {
		repos = append(repos, models.Repository{
			Name:         macos.SoftwareUpdateRepoName,
			Distribution: macos.SoftwareUpdateRepoName,
			RepoType:     "softwareupdate",
			IsEnabled:    true,
			IsSecure:     true,
		})
	}
	return repos
}
