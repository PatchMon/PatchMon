package system

import (
	"patchmon-agent/internal/macos"

	"github.com/sirupsen/logrus"
)

func (d *Detector) getMacOSInfo() (osType, osVersion string, err error) {
	v, err := macos.ReadSwVers()
	if err != nil {
		d.logger.WithError(err).Warn("Failed to read sw_vers")
		return "macOS", "Unknown", nil
	}
	d.logger.WithFields(logrus.Fields{"version": v.ProductVersion, "build": v.BuildVersion}).Debug("Detected macOS system")
	return "macOS", v.ProductVersion, nil
}

func (d *Detector) checkMacOSRebootRequired() (bool, string) {
	staged, err := macos.ReadStagedRestartUpdates()
	if err != nil {
		d.logger.WithError(err).Debug("Failed to read staged updates")
	}
	boot, err := macos.BootTime()
	if err != nil {
		d.logger.WithError(err).Debug("Failed to read kern.boottime")
	}
	history, err := macos.ReadInstallHistory()
	if err != nil {
		d.logger.WithError(err).Debug("Failed to read install history")
	}
	return macos.RebootRequired(staged, history, boot)
}
