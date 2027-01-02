//go:build windows

package commands

import (
	"patchmon-agent/internal/config"
	"patchmon-agent/internal/winsec"
)

func readWindowsPolicy() ([]byte, error) {
	d, err := winsec.OpenDataDir(config.WindowsDataDir(), false)
	if err != nil {
		return nil, err
	}
	defer func() { _ = d.Close() }()
	return d.ReadPrivateFile("policy.yaml", 64<<10)
}
