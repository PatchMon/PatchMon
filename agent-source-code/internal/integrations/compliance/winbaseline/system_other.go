//go:build !windows

package winbaseline

import "github.com/sirupsen/logrus"

// Stop does nothing outside Windows.
func Stop() {}

// CleanUp does nothing outside Windows.
func CleanUp() {}

// New returns a scanner that is never available outside Windows.
func New(logger *logrus.Logger) *Scanner {
	return unavailable(logger, "the Windows baseline is only available on Windows Server")
}
