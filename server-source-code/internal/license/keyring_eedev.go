//go:build eedev

package license

import (
	"encoding/base64"
	"log/slog"
	"os"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
)

func init() {
	extraKeys = devKeys
	devBuild = true
}

func devKeys() []licfmt.Key {
	var out []licfmt.Key
	for _, entry := range strings.Split(os.Getenv("PATCHMON_LICENSE_DEV_KEYS"), ",") {
		kid, b64, ok := strings.Cut(strings.TrimSpace(entry), ":")
		if !ok {
			continue
		}
		pk, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			slog.Warn("ignoring PATCHMON_LICENSE_DEV_KEYS entry", "kid", kid)
			continue
		}
		out = append(out, licfmt.Key{Kid: kid, Class: licfmt.ClassDev, PublicKey: pk})
	}
	return out
}
