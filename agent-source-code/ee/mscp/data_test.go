package mscp

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func readSHA256SUMS(t *testing.T) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "internal", "integrations", "compliance", "mscp", "data", "SHA256SUMS"))
	require.NoError(t, err)
	sums := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		sum, name, ok := strings.Cut(line, "  ")
		require.True(t, ok, "malformed SHA256SUMS line %q", line)
		sums[name] = sum
	}
	return sums
}

func hashHex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestDataMatchesSHA256SUMS(t *testing.T) {
	sums := readSHA256SUMS(t)
	files, err := filepath.Glob(filepath.Join("..", "..", "internal", "integrations", "compliance", "mscp", "data", "*.json"))
	require.NoError(t, err)
	require.NotEmpty(t, files)
	assert.Len(t, sums, len(files), "every bundle must be listed in SHA256SUMS and vice versa")
	for _, f := range files {
		data, err := os.ReadFile(f)
		require.NoError(t, err)
		name := filepath.Base(f)
		assert.Equal(t, sums[name], hashHex(data), name)

		b, err := DecodeBundle(strings.NewReader(string(data)))
		require.NoError(t, err, name)
		assert.NotEmpty(t, b.Rules, name)
		assert.NotEmpty(t, b.Baselines, name)
	}
}
