package keystore

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"patchmon-agent/internal/winsec"
)

func (s Store) readFile(name string, limit int64, replace bool) ([]byte, bool, error) {
	parent, err := winsec.OpenDataDir(filepath.Dir(s.Dir), false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = parent.Close() }()
	base := filepath.Base(s.Dir)
	dir, err := parent.OpenAgentDir(base)
	switch {
	case err == nil:
	case errors.Is(err, fs.ErrNotExist):
		return nil, false, nil
	case winsec.IsUntrusted(err) && replace:
		d, rerr := parent.EnsureAgentDir(base)
		if rerr != nil {
			return nil, false, fmt.Errorf("%w; replacing it failed: %v", err, rerr)
		}
		return nil, false, d.Close()
	default:
		return nil, false, err
	}
	defer func() { _ = dir.Close() }()
	data, err := dir.ReadPrivateFile(name, limit)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

func (s Store) writeFile(name string, data []byte) error {
	parent, err := winsec.OpenDataDir(filepath.Dir(s.Dir), true)
	if err != nil {
		return err
	}
	defer func() { _ = parent.Close() }()
	dir, err := parent.EnsureAgentDir(filepath.Base(s.Dir))
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	return dir.WritePrivateFile(name, data)
}
