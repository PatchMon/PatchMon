package util

import (
	"embed"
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

// The release build puts the signature files of its agents here, for installs that have only the agents on disk.
//
//go:embed all:release_signatures
var releaseSignatures embed.FS

var embeddedSignature = func(name string) string {
	data, err := releaseSignatures.ReadFile("release_signatures/" + name + ".sig")
	if err != nil || len(data) > MaxSignatureFileBytes {
		return ""
	}
	return string(data)
}

// AgentSignature returns the signature to offer for the agent binary at path with this hash: the file beside it when
// it fits, else the embedded one when that fits, else the file as it is.
func AgentSignature(path, hash string) string {
	text, _, _ := agentSignature(path, hash)
	return text
}

// agentSignature also returns the signed version, "" when nothing fits, and why the file beside the binary does not fit.
func agentSignature(path, hash string) (text, version string, fileErr error) {
	name := filepath.Base(path)
	text = ReadSignatureFile(path)
	if version, fileErr = signedVersion(text, name, hash); fileErr == nil {
		return text, version, nil
	}
	embedded := embeddedSignature(name)
	if version, err := signedVersion(embedded, name, hash); err == nil {
		return embedded, version, fileErr
	}
	return text, "", fileErr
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
