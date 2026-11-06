//go:build windows

package compliance

import (
	"errors"

	"github.com/sirupsen/logrus"
)

// InstallStagedSSG is not used on Windows.
func InstallStagedSSG(*logrus.Logger, string, string, string, ...int) error {
	return errors.New("staged SSG install is only available on Linux")
}
