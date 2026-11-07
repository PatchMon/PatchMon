package util

import (
	"io"
	"os"
	"path/filepath"
)

// MaxSignatureFileBytes bounds a release signature file served beside an agent binary or a datastream.
const MaxSignatureFileBytes = 4 << 10

// MaxKeyBundleBytes bounds the root-signed key bundle served to agents.
const MaxKeyBundleBytes = 16 << 10

// ReadKeyBundle returns dir/keys.bundle, or "" when there is none; the agent's helper verifies it.
func ReadKeyBundle(dir string) string {
	return readSmallFile(filepath.Join(dir, "keys.bundle"), MaxKeyBundleBytes)
}

// ReadSignatureFile returns path + ".sig", or "" when there is none; the agent verifies it.
func ReadSignatureFile(path string) string {
	return readSmallFile(path+".sig", MaxSignatureFileBytes)
}

func readSmallFile(p string, limit int64) string {
	info, err := os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return ""
	}
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return ""
	}
	return string(data)
}
