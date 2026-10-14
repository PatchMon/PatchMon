package macos

import (
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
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

var scutilTopLevelRe = regexp.MustCompile(`(?m)^  (Name|UID|GID) : (\S+)\s*$`)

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
	if name == "" || name == "loginwindow" || name == "root" {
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
	if u.HomeDir == "" {
		return ConsoleUser{}, ErrNoConsoleUser
	}
	return ConsoleUser{Name: name, UID: uid, GID: gid, Home: u.HomeDir}, nil
}

// usersDir is where local home directories live. A var so tests can move it.
var usersDir = "/Users"

// CandidateHomes returns the console user's home first, then every other
// non-root-owned home under /Users, for when nobody is logged in.
func CandidateHomes() []string {
	var homes []string
	if cu, err := CurrentConsoleUser(); err == nil {
		homes = append(homes, cu.Home)
	}
	return append(homes, ownedHomes(usersDir, homes)...)
}

func ownedHomes(dir string, exclude []string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	skip := map[string]bool{}
	for _, h := range exclude {
		skip[filepath.Clean(h)] = true
	}
	var homes []string
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || e.Name() == "Shared" || e.Name() == "Guest" {
			continue
		}
		path := filepath.Join(dir, e.Name())
		if skip[path] {
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		if uid, ok := fileUID(info); !ok || uid == 0 {
			continue
		}
		homes = append(homes, path)
	}
	return homes
}
