//go:build !darwin

package mscp

import "github.com/sirupsen/logrus"

func agentStopping() bool { return false }

// New returns a scanner that is never available outside macOS.
func New(logger *logrus.Logger) *Scanner {
	return unavailable(logger, "mSCP scanning is only available on macOS")
}
