#!/bin/sh
#
# Removes the PatchMon agent installed by PatchMonAgent.pkg.
#   sudo ./uninstall.sh
# Paths must stay identical to the darwin branch of
# server-source-code/internal/agents/patchmon_remove.sh.

set -u

LABEL=net.patchmon.agent
PKG_ID=net.patchmon.agent.pkg
APP_PKG_ID=net.patchmon.agent.app.pkg
BIN_DIR=/usr/local/libexec/patchmon
BIN="$BIN_DIR/patchmon-agent"
PLIST="/Library/LaunchDaemons/$LABEL.plist"
APP="/Applications/PatchMon Agent.app"

if [ "$(id -u)" -ne 0 ]; then
    echo "uninstall.sh must be run as root (sudo)" >&2
    exit 1
fi

if [ -x "$BIN" ]; then
    "$BIN" service uninstall >/dev/null 2>&1 || true
fi
launchctl bootout "system/$LABEL" 2>/dev/null || true
rm -f "$PLIST"

pkill -f "$APP/Contents/MacOS/" 2>/dev/null || true
rm -rf "$APP"

if [ -L /usr/local/bin/patchmon-agent ] && [ "$(readlink /usr/local/bin/patchmon-agent)" = "$BIN" ]; then
    rm -f /usr/local/bin/patchmon-agent
fi
rm -rf "$BIN_DIR"
rm -rf /etc/patchmon
rm -rf /Library/Logs/PatchMon
rm -rf "/Library/Application Support/PatchMon"

pkgutil --forget "$PKG_ID" >/dev/null 2>&1 || true
pkgutil --forget "$APP_PKG_ID" >/dev/null 2>&1 || true

echo "PatchMon agent removed."
