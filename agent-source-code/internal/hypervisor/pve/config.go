package pve

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const maxMACs = 32

var (
	configLinePattern = regexp.MustCompile(`^([a-z][a-z0-9_.-]*):\s*(.*?)\s*$`)
	macPattern        = regexp.MustCompile(`^(?:[0-9a-f]{2}:){5}[0-9a-f]{2}$`)
	uuidPattern       = regexp.MustCompile(`^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	identifierPattern = regexp.MustCompile(`^[A-Za-z0-9:._{}-]{1,128}$`)
	// The other settings can hold secrets, such as cipassword and args, so they are never kept.
	wantedKeyPattern = regexp.MustCompile(`^(?:name|hostname|template|smbios1|meta|lock|ostype|agent|net[0-9]{1,2}|(?:ide|sata|scsi|virtio)[0-9]{1,2}|efidisk[0-9]|tpmstate[0-9]|rootfs|mp[0-9]{1,3})$`)
	netKeyPattern    = regexp.MustCompile(`^net([0-9]{1,2})$`)
)

const nilUUID = "00000000-0000-0000-0000-000000000000"

// guestConfig is the current section of a guest's configuration file.
type guestConfig map[string]string

// parseConfig reads the settings above the first section; the sections hold snapshots and pending changes.
func parseConfig(data []byte) guestConfig {
	c := guestConfig{}
	for line := range strings.Lines(string(data)) {
		line = strings.TrimRight(line, "\r\n")
		if strings.HasPrefix(line, "[") {
			break
		}
		if m := configLinePattern.FindStringSubmatch(line); m != nil && wantedKeyPattern.MatchString(m[1]) {
			c[m[1]] = m[2]
		}
	}
	return c
}

// rawMounts counts the host directories a container mounts through raw lxc.mount.entry settings.
func rawMounts(data []byte) int {
	n := 0
	for line := range strings.Lines(string(data)) {
		if strings.HasPrefix(line, "[") {
			break
		}
		if entry, ok := strings.CutPrefix(line, "lxc.mount.entry"); ok && hostDirectory(strings.TrimLeft(entry, ":= \t")) {
			n++
		}
	}
	return n
}

func property(value, key string) string {
	for part := range strings.SplitSeq(value, ",") {
		if k, v, ok := strings.Cut(part, "="); ok && strings.TrimSpace(k) == key {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func (c guestConfig) template() bool {
	return c["template"] == "1"
}

// agentOff reports whether Proxmox certainly does not talk to a VM's guest agent. Its "freeze-fs" option is not looked at,
// because older versions freeze for a snapshot whatever it says.
func (c guestConfig) agentOff() bool {
	for part := range strings.SplitSeq(c["agent"], ",") {
		k, v, named := strings.Cut(strings.TrimSpace(part), "=")
		if !named {
			k, v = "enabled", k
		}
		if k == "enabled" {
			return slices.Contains([]string{"", "0", "off", "no", "false"}, strings.ToLower(v))
		}
	}
	return true
}

func (c guestConfig) hardwareUUID() *string {
	u := strings.ToLower(property(c["smbios1"], "uuid"))
	if !uuidPattern.MatchString(u) || u == nilUUID {
		return nil
	}
	return &u
}

func (c guestConfig) platformUID() *string {
	u := property(c["meta"], "uid")
	if !identifierPattern.MatchString(u) {
		return nil
	}
	return &u
}

func (c guestConfig) macs(vm bool) []string {
	var cards []int
	for k := range c {
		if m := netKeyPattern.FindStringSubmatch(k); m != nil {
			n, _ := strconv.Atoi(m[1])
			cards = append(cards, n)
		}
	}
	slices.Sort(cards)
	macs := []string{}
	for _, n := range cards {
		mac := cardMAC(c["net"+strconv.Itoa(n)], vm)
		if mac != "" && !slices.Contains(macs, mac) && len(macs) < maxMACs {
			macs = append(macs, mac)
		}
	}
	return macs
}

// cardMAC reads hwaddr= on a container; a VM has it under macaddr= or under the card's model, as in virtio=<mac>.
func cardMAC(value string, vm bool) string {
	for part := range strings.SplitSeq(value, ",") {
		k, v, ok := strings.Cut(part, "=")
		if !ok || !vm && k != "hwaddr" {
			continue
		}
		if mac := strings.ToLower(strings.TrimSpace(v)); macPattern.MatchString(mac) {
			return mac
		}
	}
	return ""
}
