package release

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
)

// nonReleaseKeyHashes holds the SHA-256 of each EdgeKeys and PreviewKeys entry, so every build can refuse a release
// endorsement of one without carrying the keys. Release binaries must not contain those keys.
var nonReleaseKeyHashes = map[string]bool{
	"37d428f23c294104e028a1338c0e11088a6005c91b07ee167c51f5f6700ff34d": true,
	"19f1b9d971a5609ea94ec288a6c95bd9ad0021fcaef2e602f2939cb5c3bc9e97": true,
}

func keyHash(key string) string {
	raw, err := base64.StdEncoding.DecodeString(key)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func nonReleaseKey(key string) bool {
	return nonReleaseKeyHashes[keyHash(key)]
}
