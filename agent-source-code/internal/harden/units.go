//go:build !windows

package harden

import (
	"fmt"
	"slices"
	"strings"
)

const (
	strictSandbox = "ProtectSystem=strict\nReadWritePaths=-/etc/patchmon -/var/lib/patchmon -/var/cache/patchmon\n"
	// systemd before 232 has neither ProtectSystem=strict nor ReadWritePaths=; full leaves /var writable, so only /etc/patchmon is listed.
	legacySandbox = "ProtectSystem=full\nReadWriteDirectories=/etc/patchmon\n"
)

func agentUnitFor(systemdVersion int) string {
	if systemdVersion > 0 && systemdVersion < 232 {
		return strings.Replace(agentUnit, strictSandbox, legacySandbox, 1)
	}
	return agentUnit
}

const reducedSandboxNote = "# Reduced sandbox: this host does not let a service set up its own mounts. Once it does, run: patchmon-agent harden\n"

var mountOptions = []string{
	"ProtectSystem", "ReadWritePaths", "ReadWriteDirectories", "ProtectHome", "PrivateTmp",
	"ProtectKernelTunables", "ProtectKernelModules", "ProtectKernelLogs", "ProtectControlGroups",
}

// withoutMounts drops the options for which systemd gives the service a mount namespace of its own.
func withoutMounts(unit string) string {
	return reducedSandboxNote + dropOptions(unit, mountOptions)
}

// notInCheck are the settings of a long-running service. ExecStartPre and the like stay: they must work as patchmon too.
var notInCheck = []string{
	"Type", "ExecStart", "ExecReload", "ExecStop", "ExecStopPost", "Restart", "RestartSec", "RestartSteps", "RestartMaxDelaySec",
	"RestartPreventExitStatus", "RestartForceExitStatus", "RemainAfterExit", "PIDFile", "BusName", "NotifyAccess", "WatchdogSec",
	"TimeoutSec", "TimeoutStartSec", "RuntimeMaxSec", "RuntimeDirectory",
}

// checkUnitFor turns the agent unit and its drop-ins into a one-off service with the same account and sandbox.
func checkUnitFor(unit string, dropIns []string) (string, error) {
	start, err := checkCommand(dropIns)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("[Unit]\nDescription=PatchMon agent sandbox check\n\n[Service]\nType=oneshot\nExecStart=" + start + "\nTimeoutStartSec=90\n")
	// The agent's account may not get into its folder yet. A drop-in's own WorkingDirectory still counts.
	unit = strings.Replace(unit, "WorkingDirectory=/etc/patchmon\n", "WorkingDirectory=/\n", 1)
	for _, text := range append([]string{unit}, dropIns...) {
		for _, s := range serviceSettings(text) {
			if !slices.Contains(notInCheck, s.key) {
				b.WriteString(s.key + "=" + s.value + "\n")
			}
		}
	}
	return b.String(), nil
}

// checkCommand returns the agent's start command, which a drop-in may have replaced, with --version instead of serve.
func checkCommand(dropIns []string) (string, error) {
	cmd := "/usr/local/bin/patchmon-agent serve"
	for _, text := range dropIns {
		for _, s := range serviceSettings(text) {
			if s.key == "ExecStart" {
				cmd = s.value
			}
		}
	}
	start, ok := strings.CutSuffix(cmd, "patchmon-agent serve")
	if !ok {
		return "", fmt.Errorf("a drop-in in %s.d/ replaces ExecStart with %q. That cannot be checked as the patchmon user, because it does not end in \"patchmon-agent serve\"", agentUnitPath, cmd)
	}
	// With the "-" prefix systemd would call a failed check a success.
	rest := strings.TrimLeft(start, "@-:+!|")
	return strings.ReplaceAll(start[:len(start)-len(rest)], "-", "") + rest + "patchmon-agent --version", nil
}

type setting struct{ key, value string }

func serviceSettings(text string) []setting {
	var out []setting
	inService := false
	for _, line := range unitLines(text) {
		if strings.HasPrefix(line, "[") {
			inService = line == "[Service]"
			continue
		}
		if key, value, ok := strings.Cut(line, "="); inService && ok {
			out = append(out, setting{strings.TrimSpace(key), strings.TrimSpace(value)})
		}
	}
	return out
}

// unitLines returns the lines of a unit file as systemd reads them: without comments, and with continued lines joined.
func unitLines(text string) []string {
	var lines []string
	cur := ""
	for raw := range strings.SplitSeq(text, "\n") {
		if t := strings.TrimSpace(raw); strings.HasPrefix(t, "#") || strings.HasPrefix(t, ";") {
			continue
		}
		if slashes := len(raw) - len(strings.TrimRight(raw, "\\")); slashes%2 == 1 {
			cur += raw[:len(raw)-1] + " "
			continue
		}
		lines = append(lines, strings.TrimSpace(cur+raw))
		cur = ""
	}
	if cur != "" {
		lines = append(lines, strings.TrimSpace(cur))
	}
	return lines
}

func dropOptions(unit string, keys []string) string {
	var b strings.Builder
	for line := range strings.Lines(unit) {
		if key, _, ok := strings.Cut(line, "="); !ok || !slices.Contains(keys, key) {
			b.WriteString(line)
		}
	}
	return b.String()
}

const agentUnit = `[Unit]
Description=PatchMon Agent Service
After=network-online.target patchmon-helper.socket
Wants=patchmon-helper.socket

[Service]
Type=simple
User=patchmon
Group=patchmon
ExecStart=/usr/local/bin/patchmon-agent serve
Restart=always
RestartSec=10
RestartPreventExitStatus=78
WorkingDirectory=/etc/patchmon
NoNewPrivileges=yes
ProtectSystem=strict
ReadWritePaths=-/etc/patchmon -/var/lib/patchmon -/var/cache/patchmon
ProtectHome=read-only
PrivateTmp=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectClock=yes
RestrictSUIDSGID=yes
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK
SystemCallArchitectures=native
LockPersonality=yes
CapabilityBoundingSet=
AmbientCapabilities=
UMask=0077
StandardOutput=journal
StandardError=journal
SyslogIdentifier=patchmon-agent

[Install]
WantedBy=multi-user.target
`

const helperSocketUnit = `[Unit]
Description=PatchMon privileged helper socket

[Socket]
ListenStream=/run/patchmon/helper.sock
SocketUser=root
SocketGroup=patchmon
SocketMode=0660
DirectoryMode=0755

[Install]
WantedBy=sockets.target
`

// The helper runs package managers and OpenSCAP, so it gets no mount sandboxing:
// PrivateTmp and ProtectHome would change what OpenSCAP rules see on the host.
const helperServiceUnit = `[Unit]
Description=PatchMon privileged helper
Requires=patchmon-helper.socket
After=patchmon-helper.socket

[Service]
Type=simple
User=root
ExecStart=/usr/local/bin/patchmon-agent helper --idle-exit=60s
StandardOutput=journal
StandardError=journal
SyslogIdentifier=patchmon-helper
`

const agentInitScript = `#!/sbin/openrc-run

name="patchmon-agent"
description="PatchMon Agent Service"
command="/usr/local/bin/patchmon-agent"
command_args="serve"
command_user="patchmon:patchmon"
pidfile="/var/run/patchmon-agent.pid"
supervisor=supervise-daemon
supervise_daemon_args="--chdir /etc/patchmon"
respawn_delay=10
respawn_max=5
respawn_period=60

depend() {
    need net patchmon-helper
    after net
}
`

const helperInitScript = `#!/sbin/openrc-run

name="patchmon-helper"
description="PatchMon privileged helper"
command="/usr/local/bin/patchmon-agent"
command_args="helper --listen /run/patchmon/helper.sock --socket-group patchmon"
command_user="root"
pidfile="/var/run/patchmon-helper.pid"
supervisor=supervise-daemon
error_log="/var/log/patchmon-helper.log"
respawn_delay=5
respawn_max=0

depend() {
    need localmount
    before patchmon-agent
}
`
