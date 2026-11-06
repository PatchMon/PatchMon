package util

import (
	"io"
	"os"
)

// MaxAgentSignatureBytes bounds the release signature file served beside an agent binary.
const MaxAgentSignatureBytes = 4 << 10

// ReadAgentSignature returns binaryPath + ".sig", or "" when there is none; the agent verifies it.
func ReadAgentSignature(binaryPath string) string {
	p := binaryPath + ".sig"
	info, err := os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxAgentSignatureBytes {
		return ""
	}
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, MaxAgentSignatureBytes+1))
	if err != nil || len(data) > MaxAgentSignatureBytes {
		return ""
	}
	return string(data)
}
