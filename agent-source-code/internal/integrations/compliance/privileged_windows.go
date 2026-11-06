//go:build windows

package compliance

import (
	"context"
	"errors"

	"patchmon-agent/pkg/models"

	"github.com/sirupsen/logrus"
)

var errLinuxOnly = errors.New("the privileged helper is only available on Linux")

// InstallStagedSSG is not used on Windows.
func InstallStagedSSG(*logrus.Logger, string, string, string, string, int) error {
	return errLinuxOnly
}

// RunOpenSCAPScan is not used on Windows.
func RunOpenSCAPScan(context.Context, *logrus.Logger, *models.ComplianceScanOptions) (*models.ComplianceScan, error) {
	return nil, errLinuxOnly
}
