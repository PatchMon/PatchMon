// Package homebrew runs Homebrew safely from a root daemon and parses its tap list.
package homebrew

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ErrNotInstalled means no Homebrew was found at a trusted path.
var ErrNotInstalled = errors.New("homebrew is not installed")

type tapInfo struct {
	Name      string `json:"name"`
	Remote    string `json:"remote"`
	Installed bool   `json:"installed"`
	Official  bool   `json:"official"`
}

// Tap is a Homebrew tap.
type Tap struct {
	Name     string
	Remote   string
	Official bool
}

// ParseTapInfo parses `brew tap-info --installed --json`. Official taps are kept
// when not cloned because Homebrew then serves them from its JSON API.
func ParseTapInfo(data []byte) ([]Tap, error) {
	var raw []tapInfo
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse brew tap-info: %w", err)
	}
	var taps []Tap
	for _, t := range raw {
		if t.Name == "" || (!t.Installed && !t.Official) {
			continue
		}
		remote := strings.TrimSpace(t.Remote)
		if remote == "" && t.Official && !t.Installed {
			remote = "https://formulae.brew.sh/api/"
		}
		taps = append(taps, Tap{Name: t.Name, Remote: remote, Official: t.Official})
	}
	return taps, nil
}
