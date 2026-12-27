package util

import (
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const agentSignatureHeader = "patchmon-agent-signature-v1"

type fileStamp struct {
	modTime time.Time
	size    int64
}

func (s fileStamp) equal(o fileStamp) bool { return s.modTime.Equal(o.modTime) && s.size == o.size }

// signatureStamp is zero when there is no signature file.
func signatureStamp(binaryPath string) fileStamp {
	info, err := os.Lstat(binaryPath + ".sig")
	if err != nil {
		return fileStamp{}
	}
	return fileStamp{info.ModTime(), info.Size()}
}

var unfitSignatures sync.Map // binary path to the fileStamp already logged

// versionFromSignature reads the version from the signature of the binary with this hash, see AgentSignature.
// The release build leaves the version out of the build info. The agent verifies the signature itself.
func versionFromSignature(binaryPath, hash string, stamp fileStamp) string {
	name := filepath.Base(binaryPath)
	if stamp == (fileStamp{}) {
		version, _ := signedVersion(AgentSignature(binaryPath, hash), name, hash)
		return version
	}
	version, err := signedVersion(ReadSignatureFile(binaryPath), name, hash)
	if err == nil {
		return version
	}
	if last, ok := unfitSignatures.Swap(binaryPath, stamp); !ok || !last.(fileStamp).equal(stamp) {
		slog.Warn("ignoring a signature file that does not fit its agent binary", "name", name, "error", err)
	}
	return ""
}

func signedVersion(text, name, hash string) (string, error) {
	header, rest, _ := strings.Cut(text, "\n")
	if strings.TrimSpace(header) != agentSignatureHeader {
		return "", errors.New("not a readable signature file")
	}
	fields := map[string]string{}
	for line := range strings.Lines(rest) {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		key = strings.TrimSpace(key)
		if _, twice := fields[key]; !ok || twice {
			return "", errors.New("malformed signature file")
		}
		fields[key] = strings.TrimSpace(value)
	}
	if want, ok := AgentBinaryName(fields["os"], fields["arch"]); !ok || want != name {
		return "", errors.New("it is for another platform")
	}
	if len(fields["sha256"]) != hex.EncodedLen(32) || !strings.EqualFold(fields["sha256"], hash) {
		return "", errors.New("it is for another file")
	}
	if !moduleVersionRe.MatchString(fields["version"]) {
		return "", fmt.Errorf("it has no valid version: %.40q", fields["version"])
	}
	return fields["version"], nil
}
