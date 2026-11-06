package util

import (
	"io"
	"os"
)

// MaxSignatureFileBytes bounds a release signature file served beside an agent binary or a datastream.
const MaxSignatureFileBytes = 4 << 10

// ReadSignatureFile returns path + ".sig", or "" when there is none; the agent verifies it.
func ReadSignatureFile(path string) string {
	p := path + ".sig"
	info, err := os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxSignatureFileBytes {
		return ""
	}
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, MaxSignatureFileBytes+1))
	if err != nil || len(data) > MaxSignatureFileBytes {
		return ""
	}
	return string(data)
}
