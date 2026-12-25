//go:build darwin

// Package mscp embeds the converted NIST mSCP content; see data/LICENSE-mSCP.md.
package mscp

import "embed"

// Content holds data/macos-<major>.json for each supported macOS version.
//
//go:embed data/*.json
var Content embed.FS
