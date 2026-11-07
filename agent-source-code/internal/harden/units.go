//go:build !windows

package harden

import "strings"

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
