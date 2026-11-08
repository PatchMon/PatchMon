//go:build !windows

// Package winsec hardens Windows directories that hold agent secrets or staged
// executables. On other platforms these are no-ops: the file modes the agent
// and installer set already restrict access.
package winsec

import "errors"

// EnsureDataDir is a no-op on platforms other than Windows.
func EnsureDataDir() error { return nil }

// DataDirLabelled is always true on platforms other than Windows.
func DataDirLabelled() (bool, error) { return true, nil }

// SecureAgentDir is Windows-only; other platforms replace the binary in place
// with os.Rename and stage nothing outside the install directory.
func SecureAgentDir(string) (string, error) {
	return "", errors.New("SecureAgentDir is only used on Windows")
}

// WriteNewFile is Windows-only.
func WriteNewFile(string, []byte) error {
	return errors.New("WriteNewFile is only used on Windows")
}
