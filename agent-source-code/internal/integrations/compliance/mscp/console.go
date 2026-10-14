package mscp

import (
	"regexp"
	"strings"
)

var validUserName = regexp.MustCompile(`^[A-Za-z0-9._][A-Za-z0-9._-]*$`)

// parseConsoleUser extracts the console user's name and uid from
// `scutil` output for State:/Users/ConsoleUser.
func parseConsoleUser(out string) (string, string) {
	var name, uid string
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), " : ")
		if !ok {
			continue
		}
		switch k {
		case "Name":
			if name == "" {
				name = strings.TrimSpace(v)
			}
		case "UID":
			if uid == "" {
				uid = strings.TrimSpace(v)
			}
		}
	}
	switch name {
	case "", "loginwindow", "root", "_mbsetupuser":
		return "", ""
	}
	if !validUserName.MatchString(name) {
		return "", ""
	}
	return name, uid
}
