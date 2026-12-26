package packages

import (
	"os"
	"strings"
)

var ucsBaseConf = "/etc/univention/base.conf"

// IsUCS reports whether the host is Univention Corporate Server.
func IsUCS() bool {
	info, err := os.Stat(ucsBaseConf)
	return err == nil && info.Mode().IsRegular()
}

// UCSRelease returns the installed UCS release as "<version>-<patchlevel>", such as "5.2-7",
// or "" when it cannot be read.
func UCSRelease() string {
	data, err := os.ReadFile(ucsBaseConf)
	if err != nil {
		return ""
	}

	var version, patchlevel string
	for line := range textLines(string(data)) {
		key, value, ok := strings.Cut(line, ": ")
		if !ok {
			continue
		}
		switch key {
		case "version/version":
			version = strings.TrimSpace(value)
		case "version/patchlevel":
			patchlevel = strings.TrimSpace(value)
		}
	}
	if version == "" || patchlevel == "" {
		return ""
	}
	return version + "-" + patchlevel
}
