package commands

import (
	"patchmon-agent/internal/config"
	"path/filepath"

	"patchmon-agent/internal/winsec"
)

func guestProofPath() (string, error) {
	d, err := winsec.OpenDataDir(config.WindowsDataDir(), false)
	if err != nil {
		return "", err
	}
	defer func() { _ = d.Close() }()
	return filepath.Join(d.Path(), "guest-proof"), nil
}

func writeGuestProof(proof string) error {
	d, err := winsec.OpenDataDir(config.WindowsDataDir(), false)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	return d.WritePrivateFile("guest-proof", []byte(proof+"\n"))
}
