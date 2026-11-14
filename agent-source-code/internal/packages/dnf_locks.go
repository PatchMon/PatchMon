package packages

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

var (
	dnfVersionlockConf = "/etc/dnf/plugins/versionlock.conf"
	dnfVersionlockList = "/etc/dnf/plugins/versionlock.list"
	yumVersionlockConf = "/etc/yum/pluginconf.d/versionlock.conf"
	yumVersionlockList = "/etc/yum/pluginconf.d/versionlock.list"
	dnfMainConf        = "/etc/dnf/dnf.conf"
	yumMainConf        = "/etc/yum.conf"
	rpmRepoDirs        = []string{"/etc/yum.repos.d", "/etc/yum/repos.d", "/etc/distro.repos.d"}
)

// DNFLocalLocks reports whether a versionlock entry or an exclude setting on this host
// can hold packages back from bin, which is "dnf" (dnf4) or "yum".
func DNFLocalLocks(bin string) bool {
	conf, list, main := dnfVersionlockConf, dnfVersionlockList, dnfMainConf
	if bin == "yum" {
		conf, list, main = yumVersionlockConf, yumVersionlockList, yumMainConf
	}
	if versionlockActive(conf, list) {
		return true
	}
	keys := []string{"exclude", "excludepkgs"}
	if bin == "yum" {
		keys = keys[:1]
	}
	files := []string{main}
	for _, d := range rpmRepoDirs {
		repos, _ := filepath.Glob(filepath.Join(d, "*.repo"))
		files = append(files, repos...)
	}
	return slices.ContainsFunc(files, func(f string) bool { return hasExclude(f, keys) })
}

// DNFIsDNF5 reports whether the dnf on PATH is dnf5.
func DNFIsDNF5() bool {
	p, err := exec.LookPath("dnf")
	if err != nil {
		return false
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return strings.HasPrefix(filepath.Base(p), "dnf5")
}

func iniSettings(path string, fn func(key, value string)) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		key, value, ok := strings.Cut(scanner.Text(), "=")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		if strings.HasPrefix(key, "#") || strings.HasPrefix(key, ";") {
			continue
		}
		fn(key, strings.TrimSpace(value))
	}
	return true
}

func versionlockActive(conf, list string) bool {
	enabled := true
	if !iniSettings(conf, func(key, value string) {
		switch key {
		case "enabled":
			enabled = value != "0" && !strings.EqualFold(value, "false") && !strings.EqualFold(value, "no")
		case "locklist":
			if value != "" {
				list = value
			}
		}
	}) || !enabled {
		return false
	}
	data, err := os.ReadFile(list)
	if err != nil {
		return false
	}
	for line := range strings.Lines(string(data)) {
		if l := strings.TrimSpace(line); l != "" && !strings.HasPrefix(l, "#") {
			return true
		}
	}
	return false
}

func hasExclude(path string, keys []string) bool {
	found := false
	iniSettings(path, func(key, value string) {
		if slices.Contains(keys, key) && value != "" {
			found = true
		}
	})
	return found
}
