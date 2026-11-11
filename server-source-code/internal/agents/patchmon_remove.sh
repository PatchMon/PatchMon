#!/bin/sh

# PatchMon Agent Removal Script
# POSIX-compliant shell script (works with dash, ash, bash, etc.)
# Usage: curl -s {PATCHMON_URL}/api/v1/hosts/remove | sudo sh
#        curl -s {PATCHMON_URL}/api/v1/hosts/remove | sudo REMOVE_BACKUPS=1 sh
#        curl -s {PATCHMON_URL}/api/v1/hosts/remove | sudo SILENT=1 sh
# This script completely removes PatchMon from the system

set -e

# This placeholder will be dynamically replaced by the server when serving this
# script based on the "ignore SSL self-signed" setting for any curl calls in
# future (left for consistency with install script).
CURL_FLAGS=""

# Detect if running in silent mode (only with explicit SILENT env var)
SILENT_MODE=0
if [ -n "$SILENT" ]; then
    SILENT_MODE=1
fi

# Check if backup files should be removed (default: preserve for safety)
# Usage: REMOVE_BACKUPS=1 when piping the script
REMOVE_BACKUPS="${REMOVE_BACKUPS:-0}"

# Colors for output (disabled in silent mode)
if [ "$SILENT_MODE" -eq 0 ]; then
    RED='\033[0;31m'
    GREEN='\033[0;32m'
    YELLOW='\033[1;33m'
    BLUE='\033[0;34m'
    NC='\033[0m' # No Color
else
    RED=''
    GREEN=''
    YELLOW=''
    BLUE=''
    NC=''
fi

# Functions
error() {
    printf "%b\n" "${RED}❌ ERROR: $1${NC}" >&2
    exit 1
}

info() {
    if [ "$SILENT_MODE" -eq 0 ]; then
        printf "%b\n" "${BLUE}ℹ️  $1${NC}"
    fi
}

success() {
    if [ "$SILENT_MODE" -eq 0 ]; then
        printf "%b\n" "${GREEN}✅ $1${NC}"
    fi
}

warning() {
    if [ "$SILENT_MODE" -eq 0 ]; then
        printf "%b\n" "${YELLOW}⚠️  $1${NC}"
    fi
}

# Check if running as root
if [ "$(id -u)" -ne 0 ]; then
   error "This script must be run as root (use sudo)"
fi

DARWIN_MANAGED_PREFS="/Library/Managed Preferences/net.patchmon.agent.plist"

darwin_managed_prefs_trusted() {
    [ -f "$DARWIN_MANAGED_PREFS" ] && [ ! -L "$DARWIN_MANAGED_PREFS" ] || return 1
    [ "$(stat -f %u "$DARWIN_MANAGED_PREFS")" = "0" ] || return 1
    _mode=$(stat -f %Lp "$DARWIN_MANAGED_PREFS") || return 1
    [ $((0$_mode & 022)) -eq 0 ]
}

darwin_managed_pref() {
    /usr/bin/plutil -extract "$1" xml1 -o - "$DARWIN_MANAGED_PREFS" 2>/dev/null | sed -n '/<plist/{n;p;q;}'
}

# Must accept exactly what the agent's plistBool accepts.
darwin_plist_lock_set() {
    darwin_managed_prefs_trusted || return 1
    _v=$(darwin_managed_pref EnrolmentLocked | sed 's/^[[:space:]]*//;s/[[:space:]]*$//')
    case "$_v" in
        "<true/>") return 0 ;;
        "<integer>"*[1-9]*"</integer>") return 0 ;;
        "<string>"*"</string>")
            _v=${_v#<string>}
            _v=${_v%</string>}
            case "$(printf '%s' "$_v" | tr '[:upper:]' '[:lower:]')" in
                true|yes|1) return 0 ;;
            esac
            ;;
    esac
    return 1
}

darwin_enrolment_locked() {
    if [ -x "$1" ]; then
        _status=$("$1" service status 2>/dev/null || true)
        case "$_status" in
            *'"enrolment_locked":true'*|*'"enrolment_locked": true'*) return 0 ;;
            *'"enrolment_locked"'*) return 1 ;;
        esac
    fi
    darwin_plist_lock_set
}

remove_darwin() {
    _label="net.patchmon.agent"
    _bin_dir="/usr/local/libexec/patchmon"
    _bin="$_bin_dir/patchmon-agent"
    _plist="/Library/LaunchDaemons/$_label.plist"
    _link="/usr/local/bin/patchmon-agent"
    _app="/Applications/PatchMon Agent.app"
    _remaining=0

    if darwin_enrolment_locked "$_bin"; then
        printf '%s\n' "Enrolment is locked by your organisation's device management profile. Remove the PatchMon profile via MDM to change it." >&2
        exit 1
    fi

    info "🛑 Stopping PatchMon service..."
    if [ -x "$_bin" ] && "$_bin" service uninstall; then
        success "✓ LaunchDaemon removed"
    fi
    if launchctl print "system/$_label" >/dev/null 2>&1; then
        launchctl bootout "system/$_label" >/dev/null 2>&1 || true
    fi
    rm -f "$_plist"

    _proc_re='^([^ ]*/)?patchmon-agent( |$)'
    if pgrep -f "$_proc_re" >/dev/null 2>&1; then
        warning "Stopping remaining patchmon-agent processes..."
        pkill -f "$_proc_re" 2>/dev/null || true
        sleep 2
        pkill -9 -f "$_proc_re" 2>/dev/null || true
    fi

    if [ -d "$_app" ]; then
        info "📄 Removing $_app..."
        pkill -f "^$_app/" 2>/dev/null || true
        rm -rf "$_app"
    fi
    for _receipt in net.patchmon.agent.pkg net.patchmon.agent.app.pkg; do
        if pkgutil --pkg-info "$_receipt" >/dev/null 2>&1; then
            pkgutil --forget "$_receipt" >/dev/null 2>&1 || true
        fi
    done

    info "📄 Removing agent binary..."
    if [ -L "$_link" ] && [ "$(readlink "$_link")" = "$_bin" ]; then
        rm -f "$_link"
    fi
    rm -rf "$_bin_dir"

    info "📁 Removing configuration, logs and status files..."
    if [ -d /etc/patchmon ] && [ "$SILENT_MODE" -eq 0 ]; then
        ls -la /etc/patchmon/ 2>/dev/null | grep -v "^total" | while read -r line; do
            echo "   $line"
        done
    fi
    rm -rf /etc/patchmon "/Library/Logs/PatchMon" "/Library/Application Support/PatchMon"

    info "🔍 Verifying removal..."
    for _p in "$_bin_dir" "$_plist" "$_app" /etc/patchmon "/Library/Logs/PatchMon" "/Library/Application Support/PatchMon"; do
        if [ -e "$_p" ]; then
            _remaining=$((_remaining + 1))
        fi
    done
    if launchctl print "system/$_label" >/dev/null 2>&1; then
        _remaining=$((_remaining + 1))
    fi

    if [ "$_remaining" -eq 0 ]; then
        success "✅ PatchMon has been completely removed from the system!"
    else
        warning "⚠️  Some PatchMon files may still remain ($_remaining items)"
    fi
    success "🎉 PatchMon removal completed!"
}

if [ "$(uname -s 2>/dev/null)" = "Darwin" ]; then
    info "🗑️  Starting PatchMon Agent Removal (macOS)..."
    remove_darwin
    exit 0
fi

info "🗑️  Starting PatchMon Agent Removal..."
[ "$SILENT_MODE" -eq 0 ] && echo ""

# Step 1: Stop systemd/OpenRC service if it exists
info "🛑 Stopping PatchMon service..."
SERVICE_STOPPED=0

# Check for systemd service. /run/systemd/system exists only when systemd is the
# running init; the systemctl binary alone is also present when systemd is
# merely installed, and every systemctl call then fails.
if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
    info "📋 Checking systemd service status..."
    
    # Check if service is active
    if systemctl is-active --quiet patchmon-agent.service 2>/dev/null; then
        SERVICE_STATUS=$(systemctl is-active patchmon-agent.service 2>/dev/null || echo "unknown")
        warning "Service is active (status: $SERVICE_STATUS). Stopping it now..."
        if systemctl stop patchmon-agent.service 2>/dev/null; then
            success "✓ Service stopped successfully"
            SERVICE_STOPPED=1
        else
            warning "✗ Failed to stop service (continuing anyway...)"
        fi
        # Verify it stopped
        sleep 1
        if systemctl is-active --quiet patchmon-agent.service 2>/dev/null; then
            warning "⚠️  Service is STILL ACTIVE after stop command!"
        else
            info "✓ Verified: Service is no longer active"
        fi
    else
        info "Service is not active"
    fi
    
    # Check if service is enabled
    if systemctl is-enabled --quiet patchmon-agent.service 2>/dev/null; then
        ENABLED_STATUS=$(systemctl is-enabled patchmon-agent.service 2>/dev/null || echo "unknown")
        warning "Service is enabled (status: $ENABLED_STATUS). Disabling it now..."
        if systemctl disable patchmon-agent.service 2>/dev/null; then
            success "✓ Service disabled successfully"
        else
            warning "✗ Failed to disable service (may already be disabled)"
        fi
    else
        info "Service is not enabled"
    fi
    
    # Check for service file
    if [ -f "/etc/systemd/system/patchmon-agent.service" ]; then
        warning "Found service file: /etc/systemd/system/patchmon-agent.service"
        info "Removing service file..."
        if rm -f /etc/systemd/system/patchmon-agent.service 2>/dev/null; then
            success "✓ Service file removed"
        else
            warning "✗ Failed to remove service file (check permissions)"
        fi
        
        info "Reloading systemd daemon..."
        if systemctl daemon-reload 2>/dev/null; then
            success "✓ Systemd daemon reloaded"
        else
            warning "✗ Failed to reload systemd daemon"
        fi
        
        SERVICE_STOPPED=1
        
        # Verify the file is gone
        if [ -f "/etc/systemd/system/patchmon-agent.service" ]; then
            warning "⚠️  Service file STILL EXISTS after removal!"
        else
            info "✓ Verified: Service file removed"
        fi
    else
        info "Service file not found at /etc/systemd/system/patchmon-agent.service"
    fi
    
    # Final status check
    info "📊 Final systemd status check..."
    FINAL_STATUS=$(systemctl is-active patchmon-agent.service 2>&1 || echo "not-found")
    info "Service status: $FINAL_STATUS"
fi

# Check for OpenRC service (Alpine Linux)
if command -v rc-service >/dev/null 2>&1; then
    if rc-service patchmon-agent status >/dev/null 2>&1; then
        warning "Stopping OpenRC service..."
        rc-service patchmon-agent stop || true
        SERVICE_STOPPED=1
    fi
    
    if rc-update show default 2>/dev/null | grep -q "patchmon-agent"; then
        warning "Removing from runlevel..."
        rc-update del patchmon-agent default || true
    fi
    
    if [ -f "/etc/init.d/patchmon-agent" ]; then
        warning "Removing OpenRC service file..."
        rm -f /etc/init.d/patchmon-agent
        success "OpenRC service removed"
        SERVICE_STOPPED=1
    fi
fi

# Stop and remove the privileged helper
if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
    if [ -f /etc/systemd/system/patchmon-helper.socket ] || [ -f /etc/systemd/system/patchmon-helper.service ]; then
        warning "Removing the PatchMon privileged helper..."
        systemctl disable --now patchmon-helper.socket >/dev/null 2>&1 || true
        systemctl stop patchmon-helper.service >/dev/null 2>&1 || true
        rm -f /etc/systemd/system/patchmon-helper.socket /etc/systemd/system/patchmon-helper.service
        systemctl daemon-reload >/dev/null 2>&1 || true
        success "Privileged helper removed"
        SERVICE_STOPPED=1
    fi
fi
if command -v rc-service >/dev/null 2>&1 && [ -f /etc/init.d/patchmon-helper ]; then
    warning "Removing the PatchMon privileged helper..."
    rc-service patchmon-helper stop >/dev/null 2>&1 || true
    rc-update del patchmon-helper default >/dev/null 2>&1 || true
    rm -f /etc/init.d/patchmon-helper
    success "Privileged helper removed"
    SERVICE_STOPPED=1
fi
rm -rf /run/patchmon
rm -f /var/log/patchmon-helper.log

# Check for FreeBSD rc.d service
IS_FREEBSD=0
if [ "$(uname -s 2>/dev/null)" = "FreeBSD" ]; then
    IS_FREEBSD=1
    RCD_SCRIPT="/usr/local/etc/rc.d/patchmon_agent"
    if [ -f "$RCD_SCRIPT" ]; then
        warning "Stopping FreeBSD rc.d service..."
        if command -v service >/dev/null 2>&1; then
            service patchmon_agent onestop >/dev/null 2>&1 || true
        else
            "$RCD_SCRIPT" onestop >/dev/null 2>&1 || true
        fi
        rm -f "$RCD_SCRIPT"
        success "rc.d service removed"
        SERVICE_STOPPED=1
    fi
    # An orphaned daemon(8) supervisor would respawn the agent after it is killed
    pkill -f '^(daemon: |/usr/sbin/daemon ).*patchmon-agent' 2>/dev/null || true
    rm -f /var/run/patchmon_agent.pid
    if command -v sysrc >/dev/null 2>&1; then
        sysrc -x patchmon_agent_enable >/dev/null 2>&1 || true
    fi
    for _rc_conf in /etc/rc.conf /etc/rc.conf.local; do
        if [ -f "$_rc_conf" ] && grep -q '^[[:space:]]*patchmon_agent_enable=' "$_rc_conf"; then
            _rc_tmp=$(mktemp)
            grep -v '^[[:space:]]*patchmon_agent_enable=' "$_rc_conf" > "$_rc_tmp" || true
            cat "$_rc_tmp" > "$_rc_conf"
            rm -f "$_rc_tmp"
            info "Removed patchmon_agent_enable from $_rc_conf"
        fi
    done
fi

# Stop any remaining running processes (legacy or manual starts)
info "🔍 Checking for running PatchMon processes..."
# Anchored on the executable so journalctl/tail/ssh commands that mention the agent are left alone;
# busybox pgrep -x compares argv[0] rather than the process name, so -x alone is not portable
AGENT_PROC_RE='^([^ ]*/)?patchmon-agent( |$)'
if pgrep -f "$AGENT_PROC_RE" >/dev/null; then
    PROCESS_COUNT=$(pgrep -f "$AGENT_PROC_RE" | wc -l | tr -d ' ')
    warning "Found $PROCESS_COUNT running PatchMon process(es)"
    
    # Show process details
    if [ "$SILENT_MODE" -eq 0 ]; then
        info "Process details:"
        pgrep -lf "$AGENT_PROC_RE" | while IFS= read -r line; do
            echo "   $line"
        done
    fi
    
    warning "Sending SIGTERM to all patchmon-agent processes..."
    if pkill -f "$AGENT_PROC_RE" 2>/dev/null; then
        success "✓ Sent SIGTERM signal"
    else
        warning "Failed to send SIGTERM (processes may have already stopped)"
    fi
    
    sleep 2
    
    # Check if processes still exist
    if pgrep -f "$AGENT_PROC_RE" >/dev/null; then
        REMAINING=$(pgrep -f "$AGENT_PROC_RE" | wc -l | tr -d ' ')
        warning "⚠️  $REMAINING process(es) still running! Sending SIGKILL..."
        pkill -9 -f "$AGENT_PROC_RE" 2>/dev/null || true
        sleep 1
        
        if pgrep -f "$AGENT_PROC_RE" >/dev/null; then
            warning "⚠️  CRITICAL: Processes still running after SIGKILL!"
        else
            success "✓ All processes terminated"
        fi
    else
        success "✓ All processes stopped successfully"
    fi
    
    SERVICE_STOPPED=1
else
    info "No running PatchMon processes found"
fi

if [ "$SERVICE_STOPPED" -eq 1 ]; then
    success "PatchMon service/processes stopped"
else
    info "No running PatchMon service or processes found"
fi

# Remove the patchmon user and group only when harden created them
if [ "$(grep '^patchmon:' /etc/passwd 2>/dev/null | cut -d: -f5)" = "PatchMon agent" ]; then
    warning "Removing the patchmon user..."
    if command -v userdel >/dev/null 2>&1; then
        userdel patchmon >/dev/null 2>&1 || warning "Failed to remove the patchmon user"
    elif command -v deluser >/dev/null 2>&1; then
        deluser patchmon >/dev/null 2>&1 || warning "Failed to remove the patchmon user"
    fi
    if grep -q '^patchmon:' /etc/group 2>/dev/null; then
        if command -v groupdel >/dev/null 2>&1; then
            groupdel patchmon >/dev/null 2>&1 || warning "Failed to remove the patchmon group"
        elif command -v delgroup >/dev/null 2>&1; then
            delgroup patchmon >/dev/null 2>&1 || warning "Failed to remove the patchmon group"
        fi
    fi
elif id patchmon >/dev/null 2>&1; then
    info "Leaving the existing patchmon account in place: it was not created by PatchMon"
fi
rm -rf /var/lib/patchmon/update
for _state_dir in /var/lib/patchmon /var/cache/patchmon; do
    if [ -d "$_state_dir" ] && [ ! -L "$_state_dir" ]; then
        chown -hR 0:0 "$_state_dir" 2>/dev/null || true
    fi
done

# Step 2: Remove crontab entries
info "📅 Removing PatchMon crontab entries..."
if crontab -l 2>/dev/null | grep -q "patchmon-agent"; then
    warning "Found PatchMon crontab entries, removing them..."
    crontab -l 2>/dev/null | grep -v "patchmon-agent" | crontab -
    success "Crontab entries removed"
else
    info "No PatchMon crontab entries found"
fi

# Step 3: Remove agent binaries and scripts
info "📄 Removing agent binaries and scripts..."
AGENTS_REMOVED=0

# Remove Go agent binary
if [ -f "/usr/local/bin/patchmon-agent" ]; then
    warning "Removing Go agent binary: /usr/local/bin/patchmon-agent"
    rm -f /usr/local/bin/patchmon-agent
    AGENTS_REMOVED=1
fi

# Remove legacy shell script agent
if [ -f "/usr/local/bin/patchmon-agent.sh" ]; then
    warning "Removing legacy agent script: /usr/local/bin/patchmon-agent.sh"
    rm -f /usr/local/bin/patchmon-agent.sh
    AGENTS_REMOVED=1
fi

# Remove backup files for Go agent
if ls /usr/local/bin/patchmon-agent.backup.* >/dev/null 2>&1; then
    warning "Removing Go agent backup files..."
    rm -f /usr/local/bin/patchmon-agent.backup.*
    AGENTS_REMOVED=1
fi

# Remove backup files for legacy shell script
if ls /usr/local/bin/patchmon-agent.sh.backup.* >/dev/null 2>&1; then
    warning "Removing legacy agent backup files..."
    rm -f /usr/local/bin/patchmon-agent.sh.backup.*
    AGENTS_REMOVED=1
fi

if [ "$AGENTS_REMOVED" -eq 1 ]; then
    success "Agent binaries and scripts removed"
else
    info "No agent binaries or scripts found"
fi

# Step 4: Remove configuration directory and files
info "📁 Removing configuration files..."
if [ -d "/etc/patchmon" ]; then
    warning "Removing configuration directory: /etc/patchmon"
    
    # Show what's being removed (only in verbose mode)
    if [ "$SILENT_MODE" -eq 0 ]; then
        info "📋 Files in /etc/patchmon:"
        ls -la /etc/patchmon/ 2>/dev/null | grep -v "^total" | while read -r line; do
            echo "   $line"
        done
    fi
    
    # Remove the directory
    rm -rf /etc/patchmon
    success "Configuration directory removed"
else
    info "Configuration directory not found"
fi

# Step 5: Remove log files
info "📝 Removing log files..."
if [ -f "/var/log/patchmon-agent.log" ]; then
    warning "Removing log file: /var/log/patchmon-agent.log"
    rm -f /var/log/patchmon-agent.log
    success "Log file removed"
else
    info "Log file not found"
fi

# Step 6: Clean up backup files
info "🧹 Checking backup files..."
BACKUP_COUNT=0
BACKUP_REMOVED=0

if [ "$REMOVE_BACKUPS" -eq 1 ]; then
    info "Removing backup files (REMOVE_BACKUPS=1)..."
    
    # Remove credential backups (already removed with /etc/patchmon directory, but check anyway)
    if ls /etc/patchmon/credentials.backup.* >/dev/null 2>&1; then
        CRED_BACKUPS=$(ls /etc/patchmon/credentials.backup.* 2>/dev/null | wc -l | tr -d ' ')
        warning "Removing $CRED_BACKUPS credential backup file(s)..."
        rm -f /etc/patchmon/credentials.backup.*
        BACKUP_COUNT=$((BACKUP_COUNT + CRED_BACKUPS))
        BACKUP_REMOVED=1
    fi
    
    # Remove config backups (already removed with /etc/patchmon directory, but check anyway)
    if ls /etc/patchmon/*.backup.* >/dev/null 2>&1; then
        CONFIG_BACKUPS=$(ls /etc/patchmon/*.backup.* 2>/dev/null | wc -l | tr -d ' ')
        warning "Removing $CONFIG_BACKUPS config backup file(s)..."
        rm -f /etc/patchmon/*.backup.*
        BACKUP_COUNT=$((BACKUP_COUNT + CONFIG_BACKUPS))
        BACKUP_REMOVED=1
    fi
    
    # Remove Go agent backups
    if ls /usr/local/bin/patchmon-agent.backup.* >/dev/null 2>&1; then
        GO_AGENT_BACKUPS=$(ls /usr/local/bin/patchmon-agent.backup.* 2>/dev/null | wc -l | tr -d ' ')
        warning "Removing $GO_AGENT_BACKUPS Go agent backup file(s)..."
        rm -f /usr/local/bin/patchmon-agent.backup.*
        BACKUP_COUNT=$((BACKUP_COUNT + GO_AGENT_BACKUPS))
        BACKUP_REMOVED=1
    fi
    
    # Remove legacy shell agent backups
    if ls /usr/local/bin/patchmon-agent.sh.backup.* >/dev/null 2>&1; then
        SHELL_AGENT_BACKUPS=$(ls /usr/local/bin/patchmon-agent.sh.backup.* 2>/dev/null | wc -l | tr -d ' ')
        warning "Removing $SHELL_AGENT_BACKUPS legacy agent backup file(s)..."
        rm -f /usr/local/bin/patchmon-agent.sh.backup.*
        BACKUP_COUNT=$((BACKUP_COUNT + SHELL_AGENT_BACKUPS))
        BACKUP_REMOVED=1
    fi
    
    # Remove log backups
    if ls /var/log/patchmon-agent.log.old.* >/dev/null 2>&1; then
        LOG_BACKUPS=$(ls /var/log/patchmon-agent.log.old.* 2>/dev/null | wc -l | tr -d ' ')
        warning "Removing $LOG_BACKUPS log backup file(s)..."
        rm -f /var/log/patchmon-agent.log.old.*
        BACKUP_COUNT=$((BACKUP_COUNT + LOG_BACKUPS))
        BACKUP_REMOVED=1
    fi
    
    if [ "$BACKUP_REMOVED" -eq 1 ]; then
        success "Removed $BACKUP_COUNT backup file(s)"
    else
        info "No backup files found to remove"
    fi
else
    # Just count backup files without removing
    CRED_BACKUPS=0
    CONFIG_BACKUPS=0
    GO_AGENT_BACKUPS=0
    SHELL_AGENT_BACKUPS=0
    LOG_BACKUPS=0
    
    if ls /etc/patchmon/credentials.backup.* >/dev/null 2>&1; then
        CRED_BACKUPS=$(ls /etc/patchmon/credentials.backup.* 2>/dev/null | wc -l | tr -d ' ')
    fi
    
    if ls /etc/patchmon/*.backup.* >/dev/null 2>&1; then
        CONFIG_BACKUPS=$(ls /etc/patchmon/*.backup.* 2>/dev/null | wc -l | tr -d ' ')
    fi
    
    if ls /usr/local/bin/patchmon-agent.backup.* >/dev/null 2>&1; then
        GO_AGENT_BACKUPS=$(ls /usr/local/bin/patchmon-agent.backup.* 2>/dev/null | wc -l | tr -d ' ')
    fi
    
    if ls /usr/local/bin/patchmon-agent.sh.backup.* >/dev/null 2>&1; then
        SHELL_AGENT_BACKUPS=$(ls /usr/local/bin/patchmon-agent.sh.backup.* 2>/dev/null | wc -l | tr -d ' ')
    fi
    
    if ls /var/log/patchmon-agent.log.old.* >/dev/null 2>&1; then
        LOG_BACKUPS=$(ls /var/log/patchmon-agent.log.old.* 2>/dev/null | wc -l | tr -d ' ')
    fi
    
    BACKUP_COUNT=$((CRED_BACKUPS + CONFIG_BACKUPS + GO_AGENT_BACKUPS + SHELL_AGENT_BACKUPS + LOG_BACKUPS))
    
    if [ "$BACKUP_COUNT" -gt 0 ]; then
        info "Found $BACKUP_COUNT backup file(s) - preserved for safety"
        if [ "$SILENT_MODE" -eq 0 ]; then
            printf "%b\n" "${BLUE}💡 To remove backups, run with: REMOVE_BACKUPS=1${NC}"
        fi
    else
        info "No backup files found"
    fi
fi

# Step 7: Final verification
info "🔍 Verifying removal..."
REMAINING_FILES=0

if [ -f "/usr/local/bin/patchmon-agent" ]; then
    REMAINING_FILES=$((REMAINING_FILES + 1))
fi

if [ -f "/usr/local/bin/patchmon-agent.sh" ]; then
    REMAINING_FILES=$((REMAINING_FILES + 1))
fi

if [ -f "/etc/systemd/system/patchmon-agent.service" ]; then
    REMAINING_FILES=$((REMAINING_FILES + 1))
fi

if [ -f "/etc/init.d/patchmon-agent" ]; then
    REMAINING_FILES=$((REMAINING_FILES + 1))
fi

if [ -f "/etc/systemd/system/patchmon-helper.socket" ] || [ -f "/etc/systemd/system/patchmon-helper.service" ] || [ -f "/etc/init.d/patchmon-helper" ]; then
    REMAINING_FILES=$((REMAINING_FILES + 1))
fi

if [ "$(grep '^patchmon:' /etc/passwd 2>/dev/null | cut -d: -f5)" = "PatchMon agent" ]; then
    REMAINING_FILES=$((REMAINING_FILES + 1))
fi

if [ "$IS_FREEBSD" -eq 1 ]; then
    if [ -f "/usr/local/etc/rc.d/patchmon_agent" ]; then
        REMAINING_FILES=$((REMAINING_FILES + 1))
    fi
    if grep -q '^[[:space:]]*patchmon_agent_enable=' /etc/rc.conf /etc/rc.conf.local 2>/dev/null; then
        REMAINING_FILES=$((REMAINING_FILES + 1))
    fi
fi

if [ -d "/etc/patchmon" ]; then
    REMAINING_FILES=$((REMAINING_FILES + 1))
fi

if [ -f "/var/log/patchmon-agent.log" ]; then
    REMAINING_FILES=$((REMAINING_FILES + 1))
fi

if crontab -l 2>/dev/null | grep -q "patchmon-agent"; then
    REMAINING_FILES=$((REMAINING_FILES + 1))
fi

if [ "$REMAINING_FILES" -eq 0 ]; then
    success "✅ PatchMon has been completely removed from the system!"
else
    warning "⚠️  Some PatchMon files may still remain ($REMAINING_FILES items)"
    if [ "$SILENT_MODE" -eq 0 ]; then
        printf "%b\n" "${BLUE}💡 You may need to remove them manually${NC}"
    fi
fi

if [ "$SILENT_MODE" -eq 0 ]; then
    echo ""
    printf "%b\n" "${GREEN}📋 Removal Summary:${NC}"
    echo "   • Agent binaries: Removed"
    echo "   • System services: Removed (systemd/OpenRC/FreeBSD rc.d)"
    echo "   • Configuration files: Removed"
    echo "   • Log files: Removed"
    echo "   • Crontab entries: Removed"
    echo "   • Running processes: Stopped"
    if [ "$REMOVE_BACKUPS" -eq 1 ]; then
        echo "   • Backup files: Removed"
    else
        echo "   • Backup files: Preserved (${BACKUP_COUNT} files)"
    fi
    echo ""
    if [ "$REMOVE_BACKUPS" -eq 0 ] && [ "$BACKUP_COUNT" -gt 0 ]; then
        printf "%b\n" "${BLUE}🔧 Manual cleanup (if needed):${NC}"
        echo "   • Remove backup files: curl -s \${PATCHMON_URL}/api/v1/hosts/remove | sudo REMOVE_BACKUPS=1 sh"
        echo ""
    fi
fi
success "🎉 PatchMon removal completed!"
