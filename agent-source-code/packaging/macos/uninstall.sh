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

MANAGED_PREFS="/Library/Managed Preferences/$LABEL.plist"

managed_prefs_trusted() {
    [ -f "$MANAGED_PREFS" ] && [ ! -L "$MANAGED_PREFS" ] || return 1
    [ "$(stat -f '%u' "$MANAGED_PREFS")" = "0" ] || return 1
    mode=$(stat -f '%Lp' "$MANAGED_PREFS")
    [ $((0$mode & 022)) -eq 0 ]
}

enrolment_locked() {
    if [ -x "$BIN" ]; then
        status=$("$BIN" service status 2>/dev/null) || status=""
        case "$status" in
            *'"enrolment_locked":true'* | *'"enrolment_locked": true'*) return 0 ;;
            *'"enrolment_locked":false'* | *'"enrolment_locked": false'*) return 1 ;;
        esac
    fi
    managed_prefs_trusted || return 1
    xml=$(/usr/bin/plutil -extract EnrolmentLocked xml1 -o - "$MANAGED_PREFS" 2>/dev/null) || return 1
    value=$(/usr/bin/plutil -extract EnrolmentLocked raw "$MANAGED_PREFS" 2>/dev/null)
    case "$xml" in
        *'<true/>'*) return 0 ;;
        *'<integer>'*) [ "$value" -ne 0 ] 2>/dev/null ;;
        *'<string>'*)
            case "$(printf '%s' "$value" | tr '[:upper:]' '[:lower:]')" in
                true | yes | 1) return 0 ;;
                *) return 1 ;;
            esac
            ;;
        *) return 1 ;;
    esac
}

if enrolment_locked; then
    echo "Enrolment is locked by your organisation's device management profile. Remove the PatchMon profile via MDM to change it." >&2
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
