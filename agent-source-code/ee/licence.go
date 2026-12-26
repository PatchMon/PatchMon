// Package ee carries the licence of the Enterprise Code in this directory.
package ee

import "embed"

// LICENSE exists only in the published source. The pattern also matches this file, so the package compiles without it.
//
//go:embed [Ll][Ii][Cc][Ee][Nn]*
var files embed.FS

// Licence returns the text of LICENSE, or nothing where the source has none.
func Licence() string {
	text, err := files.ReadFile("LICENSE")
	if err != nil {
		return ""
	}
	return string(text)
}
