//go:build !darwin

package mscp

import "github.com/sirupsen/logrus"

// New returns a scanner that is never available outside macOS.
func New(logger *logrus.Logger) *Scanner {
	return unavailable(logger, "mSCP scanning is only available on macOS")
}
