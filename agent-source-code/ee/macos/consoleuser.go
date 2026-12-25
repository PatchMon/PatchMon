package macos

import (
	"errors"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// ConsoleUser is the user logged in at the Mac's screen.
type ConsoleUser struct {
	Name string
	UID  uint32
	GID  uint32
	Home string
}

// ErrNoConsoleUser means nobody is logged in at the screen.
var ErrNoConsoleUser = errors.New("no console user")

var (
	scutilTopLevelRe  = regexp.MustCompile(`(?m)^  (Name|UID|GID) : (\S+)\s*$`)
	consoleUserNameRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
)

// ParseScutilConsoleUser reads `show State:/Users/ConsoleUser` from scutil.
// Only top-level keys count; SessionInfo repeats them at a deeper indent.
func ParseScutilConsoleUser(out string) (name string, uid, gid uint32, err error) {
	vals := map[string]string{}
	for _, m := range scutilTopLevelRe.FindAllStringSubmatch(out, -1) {
		if _, seen := vals[m[1]]; !seen {
			vals[m[1]] = m[2]
		}
	}
	name = vals["Name"]
	if !consoleUserNameRe.MatchString(name) || name == "loginwindow" || name == "root" || name == "_mbsetupuser" {
		return "", 0, 0, ErrNoConsoleUser
	}
	u, err := strconv.ParseUint(vals["UID"], 10, 32)
	if err != nil || u == 0 {
		return "", 0, 0, ErrNoConsoleUser
	}
	g, _ := strconv.ParseUint(vals["GID"], 10, 32)
	return name, uint32(u), uint32(g), nil
}

// CurrentConsoleUser resolves the console user and their home directory.
func CurrentConsoleUser() (ConsoleUser, error) {
	cmd, cancel := boundedCommand(quickTimeout, ScutilPath)
	defer cancel()
	cmd.Stdin = strings.NewReader("show State:/Users/ConsoleUser\n")
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		return ConsoleUser{}, err
	}
	name, uid, gid, err := ParseScutilConsoleUser(string(out))
	if err != nil {
		return ConsoleUser{}, err
	}
	u, err := user.LookupId(strconv.FormatUint(uint64(uid), 10))
	if err != nil {
		return ConsoleUser{}, err
	}
	if u.HomeDir == "" || u.Username != name || !filepath.IsAbs(u.HomeDir) {
		return ConsoleUser{}, ErrNoConsoleUser
	}
	return ConsoleUser{Name: name, UID: uid, GID: gid, Home: u.HomeDir}, nil
}

// IsAdmin reports whether the user belongs to the macOS admin group.
func IsAdmin(cu ConsoleUser) bool {
	g, err := user.LookupGroup("admin")
	if err != nil {
		return false
	}
	u, err := user.LookupId(strconv.FormatUint(uint64(cu.UID), 10))
	if err != nil {
		return false
	}
	gids, err := u.GroupIds()
	if err != nil {
		return false
	}
	return slices.Contains(gids, g.Gid)
}
