#!/bin/sh
# PatchMon Direct Host Auto-Enrollment Script
# POSIX-compliant shell script (works with dash, ash, bash, etc.)
# Usage: curl -s "https://patchmon.example.com/api/v1/auto-enrollment/script?type=direct-host&token_key=KEY&token_secret=SECRET" | sh

set -e

SCRIPT_VERSION="1.2.0"

# =============================================================================
# PatchMon Direct Host Auto-Enrollment Script
# =============================================================================
# This script automatically enrolls the current host into PatchMon for patch
# management.
#
# Usage:
#   curl -s "https://patchmon.example.com/api/v1/auto-enrollment/script?type=direct-host&token_key=KEY&token_secret=SECRET" | sh
#
#   With custom friendly name:
#   curl -s "https://patchmon.example.com/api/v1/auto-enrollment/script?type=direct-host&token_key=KEY&token_secret=SECRET" | FRIENDLY_NAME="My Server" sh
#
#   Enrol as a new host, ignoring any existing credentials and host_id (for
#   example on a cloned machine):
#   curl -s "...same URL..." | FORCE_NEW_HOST=true sh
#
# Requirements:
#   - Run as root or with sudo
#   - Auto-enrollment token from PatchMon
#   - Network access to PatchMon server
# =============================================================================

# ===== CONFIGURATION =====
PATCHMON_URL="${PATCHMON_URL:-https://patchmon.example.com}"
enrol_key="${AUTO_ENROLLMENT_KEY:-}"
enrol_secret="${AUTO_ENROLLMENT_SECRET:-}"
# unset also ends an export, so the installer and the agent do not inherit the key.
unset AUTO_ENROLLMENT_KEY AUTO_ENROLLMENT_SECRET
AUTO_ENROLLMENT_KEY="$enrol_key"
AUTO_ENROLLMENT_SECRET="$enrol_secret"
CURL_FLAGS="${CURL_FLAGS:--s}"
FORCE_INSTALL="${FORCE_INSTALL:-false}"
FRIENDLY_NAME="${FRIENDLY_NAME:-}" # Optional: Custom friendly name for the host
FORCE_NEW_HOST="${FORCE_NEW_HOST:-false}"

# ===== COLOR OUTPUT =====
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
NC='\033[0m' # No Color

# ===== LOGGING FUNCTIONS =====
info() { printf "%b\n" "${GREEN}[INFO]${NC} $1"; }
warn() { printf "%b\n" "${YELLOW}[WARN]${NC} $1"; }
error() { printf "%b\n" "${RED}[ERROR]${NC} $1" >&2; exit 1; }
success() { printf "%b\n" "${GREEN}[SUCCESS]${NC} $1"; }
debug() { [ "${DEBUG:-false}" = "true" ] && printf "%b\n" "${BLUE}[DEBUG]${NC} $1" || true; }

json_escape() {
    printf '%s' "$1" | tr -d '\n\r\t' | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g'
}

patchmon_identity() (
    _pi_dir="${1:-/etc/patchmon}"
    _pi_me=$(id -u)
    _pi_os=$(uname -s 2>/dev/null) || _pi_os=""
    _pi_priv=""
    _pi_strict=""
    _pi_ls=$(ls -ldn -- "$_pi_dir" 2>/dev/null) || _pi_ls=""
    case $(printf '%s\n' "$_pi_ls" | awk 'NR == 1 { print $3, $1 }') in
        "$_pi_me "d????-??-?*) _pi_strict=1 ;;
        "$_pi_me "d????????[tT]*) ;;
        *) _pi_dir="" ;;
    esac
    if [ -n "$_pi_dir" ]; then
        for _pi_old in "$_pi_dir"/.identity.* "$_pi_dir"/.stub.*; do
            _pi_o=$(ls -ldn -- "$_pi_old" 2>/dev/null) || continue
            case $(printf '%s\n' "$_pi_o" | awk 'NR == 1 { print $3, $1 }') in
                "$_pi_me "drwx------*) ;;
                *) continue ;;
            esac
            _pu_live=""
            _pu_pid=${_pi_old##*/}
            _pu_pid=${_pu_pid#.*.}
            _pu_pid=${_pu_pid%%.*}
            case $_pu_pid in
                ""|*[!0-9]*) ;;
                *)
                    if [ "$_pu_pid" != "$$" ] && kill -0 "$_pu_pid" 2>/dev/null; then
                        _pu_live=1
                        _pu_now=$(date +%s 2>/dev/null) || _pu_now=""
                        case $_pu_now in
                            ""|*[!0-9]*) ;;
                            *)
                                _pu_since=$((_pu_now - 300))
                                _pu_ticks=$(sed 's/.*) //' "/proc/$_pu_pid/stat" 2>/dev/null | awk '{ print $20 }') || _pu_ticks=""
                                _pu_up=$(awk '{ print int($1) }' /proc/uptime 2>/dev/null) || _pu_up=""
                                _pu_hz=$(getconf CLK_TCK 2>/dev/null) || _pu_hz=100
                                case "$_pu_ticks:$_pu_up:$_pu_hz" in
                                    *[!0-9:]*|:*|*::*|*:) ;;
                                    *)
                                        _pu_start=$((_pu_now - _pu_up + _pu_ticks / _pu_hz - 2))
                                        if [ "$_pu_start" -gt "$_pu_since" ]; then _pu_since=$_pu_start; fi
                                        ;;
                                esac
                                _pu_stamp=$(TZ=UTC0 date -d "@$_pu_since" +%Y%m%d%H%M.%S 2>/dev/null || TZ=UTC0 date -r "$_pu_since" +%Y%m%d%H%M.%S 2>/dev/null) || _pu_stamp=""
                                _pu_mark=$(mktemp 2>/dev/null) || _pu_mark=""
                                if [ -n "$_pu_stamp" ] && [ -n "$_pu_mark" ] && TZ=UTC0 touch -t "$_pu_stamp" "$_pu_mark" 2>/dev/null && [ "$_pi_old" -ot "$_pu_mark" ]; then
                                    _pu_live=""
                                fi
                                if [ -n "$_pu_mark" ]; then rm -f -- "$_pu_mark"; fi
                                ;;
                        esac
                    fi
                    ;;
            esac
            if [ -n "$_pu_live" ]; then
                echo "Skipped $_pi_old: process $_pu_pid, which may have created it, is still running" >&2
                continue
            fi
            rm -f -- "$_pi_old/f" "$_pi_old/config.yml"
            rmdir -- "$_pi_old" 2>/dev/null || echo "Left $_pi_old in place because it is not empty" >&2
        done
        trap 'if [ -n "$_pi_priv" ]; then rm -f -- "$_pi_priv/f"; rmdir -- "$_pi_priv" 2>/dev/null; fi' EXIT
        trap 'exit 130' INT TERM HUP
        _pi_priv=$(mktemp -d "$_pi_dir/.identity.$$.XXXXXX" 2>/dev/null) || _pi_priv=""
    fi
    _pi_id=""
    _pi_key=""
    _pi_host=""
    _pi_server=""
    for _pi_kind in credentials config; do
        [ -n "$_pi_priv" ] || [ -n "$_pi_strict" ] || break
        set --
        for _pi_file in "$_pi_dir/$_pi_kind".yml.backup.*; do
            case ${_pi_file##*.backup.} in ""|*[!0-9_]*) continue ;; esac
            set -- "$_pi_file" "$@"
        done
        for _pi_file in "$_pi_dir/$_pi_kind.yml" "$@"; do
            _pi_text=$(
                _pi_e=$(ls -ldn -- "$_pi_file" 2>/dev/null) || exit 1
                _pi_e=$(printf '%s\n' "$_pi_e" | awk 'NR == 1 { print substr($1, 1, 1), $2, $3 }')
                case $_pi_e in ("- 1 "*) ;; (*) exit 1 ;; esac
                if [ -n "$_pi_priv" ] && rm -f -- "$_pi_priv/f" &&
                    { ln -P -- "$_pi_file" "$_pi_priv/f" 2>/dev/null || { [ "$_pi_os" = Linux ] && ln -- "$_pi_file" "$_pi_priv/f" 2>/dev/null; }; }; then
                    _pi_p=$(ls -ldn -- "$_pi_priv/f" 2>/dev/null) || exit 1
                    _pi_p=$(printf '%s\n' "$_pi_p" | awk 'NR == 1 { print substr($1, 1, 1), $2, $3 }')
                    [ "$_pi_p" = "- 2 ${_pi_e##* }" ] || exit 1
                    exec dd bs=65536 count=1 < "$_pi_priv/f" 2>/dev/null
                fi
                [ -n "$_pi_strict" ] && [ "${_pi_e##* }" = "$_pi_me" ] || exit 1
                exec dd bs=65536 count=1 < "$_pi_file" 2>/dev/null
            ) || continue
            if [ "$_pi_kind" = credentials ]; then
                _pi_id=$(printf '%s\n' "$_pi_text" | sed -n 's/^api_id:[[:space:]]*//p' | head -n 1 | tr -d "\"' \r")
                _pi_key=$(printf '%s\n' "$_pi_text" | sed -n 's/^api_key:[[:space:]]*//p' | head -n 1 | tr -d "\"' \r")
                if [ -n "$_pi_id" ] && [ -n "$_pi_key" ]; then
                    break
                fi
                _pi_id=""
                _pi_key=""
            else
                _pi_server=$(printf '%s\n' "$_pi_text" | sed -n 's/^patchmon_server:[[:space:]]*//p' | head -n 1 | tr -d "\"' \r")
                [ -n "$_pi_server" ] || continue
                _pi_host=$(printf '%s\n' "$_pi_text" | sed -n 's/^host_id:[[:space:]]*//p' | head -n 1 | tr -d "\"' \r")
                break
            fi
        done
    done
    case "$_pi_id" in *[!A-Za-z0-9_]*) _pi_id="" ;; esac
    case "$_pi_key" in *[!A-Za-z0-9]*) _pi_key="" ;; esac
    case "$_pi_host" in *[!A-Za-z0-9-]*) _pi_host="" ;; esac
    case "$_pi_server" in *[!A-Za-z0-9:/._-]*) _pi_server="" ;; esac
    printf 'api_id=%s\napi_key=%s\nhost_id=%s\nserver=%s\n' "$_pi_id" "$_pi_key" "$_pi_host" "$_pi_server"
)

identity_value() {
    _iv=$(printf '%s\n' "$1" | sed -n "s/^$2=//p" | head -n 1)
    case "$_iv" in *[!A-Za-z0-9:/._-]*) _iv="" ;; esac
    printf '%s' "$_iv"
}

same_server() {
    [ -n "$1" ] && [ "${1%/}" = "${2%/}" ]
}

enrol_outcome() {
    case "$1" in
        201) echo "created" ;;
        200) echo "reenrolled" ;;
        409)
            _eo_code=$(printf '%s' "$2" | grep -o '"code":"[^"]*"' | head -n 1 | cut -d'"' -f4 || true)
            case "$_eo_code" in
                host_reporting|host_not_reenrollable) echo "$_eo_code" ;;
                *) echo "already_enrolled" ;;
            esac
            ;;
        429) echo "retry_later" ;;
        *) echo "failed" ;;
    esac
}

# Go sorts map keys, so host.id is the last "id" in the body, after any host_group.id.
enrolled_host_id() {
    printf '%s' "$1" | grep -o '"id":"[^"]*"' | tail -n 1 | cut -d'"' -f4 || true
}

set_aside_identity() {
    _sa_dir="${1:-/etc/patchmon}"
    _sa_to="$_sa_dir/pre-force-new-$(date +%Y%m%d_%H%M%S)"
    _sa_made=""
    for _sa_f in "$_sa_dir"/config.yml "$_sa_dir"/config.yml.backup.* "$_sa_dir"/credentials.yml "$_sa_dir"/credentials.yml.backup.*; do
        [ -f "$_sa_f" ] || continue
        if [ -z "$_sa_made" ]; then
            mkdir -m 700 -- "$_sa_to" || return 1
            _sa_made=1
        fi
        mv "$_sa_f" "$_sa_to/" || return 1
    done
    if [ -n "$_sa_made" ]; then
        printf '%s\n' "$_sa_to"
    fi
    return 0
}

restore_identity() {
    case "$2" in "$1"/pre-force-new-*) ;; *) return 0 ;; esac
    [ -d "$2" ] || return 0
    for _ri_f in "$2"/*; do
        [ -e "$_ri_f" ] || continue
        [ -e "$1/${_ri_f##*/}" ] || mv "$_ri_f" "$1/"
    done
    rmdir "$2" 2>/dev/null || true
    return 0
}

write_stub_config() {
    if [ -e "$1/config.yml" ] || [ -L "$1/config.yml" ]; then
        return 0
    fi
    case "$3" in ""|*[!A-Za-z0-9-]*) return 0 ;; esac
    mkdir -p "$1" || return 0
    _ws_tmp=$(mktemp -d "$1/.stub.$$.XXXXXX" 2>/dev/null) || return 0
    if (umask 077 && printf 'patchmon_server: "%s"\nhost_id: "%s"\n' "$2" "$3" > "$_ws_tmp/config.yml"); then
        mv -f -- "$_ws_tmp/config.yml" "$1/" 2>/dev/null || true
    fi
    rm -f -- "$_ws_tmp/config.yml"
    rmdir -- "$_ws_tmp" 2>/dev/null || true
    return 0
}

# ===== BANNER =====
cat << "EOF"
╔═══════════════════════════════════════════════════════════════╗
║                                                               ║
║   ____       _       _     __  __                             ║
║  |  _ \ __ _| |_ ___| |__ |  \/  | ___  _ __                  ║
║  | |_) / _` | __/ __| '_ \| |\/| |/ _ \| '_ \                 ║
║  |  __/ (_| | || (__| | | | |  | | (_) | | | |                ║
║  |_|   \__,_|\__\___|_| |_|_|  |_|\___/|_| |_|                ║
║                                                               ║
║            Direct Host Auto-Enrollment Script                 ║
║                                                               ║
╚═══════════════════════════════════════════════════════════════╝
EOF
echo ""

# ===== VALIDATION =====
info "Validating configuration..."

if [ -z "$AUTO_ENROLLMENT_KEY" ] || [ -z "$AUTO_ENROLLMENT_SECRET" ]; then
    error "AUTO_ENROLLMENT_KEY and AUTO_ENROLLMENT_SECRET must be set"
fi

if [ -z "$PATCHMON_URL" ]; then
    error "PATCHMON_URL must be set"
fi

# Check if running as root
if [ "$(id -u)" -ne 0 ]; then
   error "This script must be run as root (use sudo)"
fi

# Check for required commands
for cmd in curl; do
    if ! command -v $cmd >/dev/null 2>&1; then
        error "Required command '$cmd' not found. Please install it first."
    fi
done

info "Configuration validated successfully"
info "PatchMon Server: $PATCHMON_URL"
echo ""

# ===== GATHER HOST INFORMATION =====
info "Gathering host information..."

# Get hostname
hostname=""
if command -v hostname >/dev/null 2>&1; then
    hostname=$(hostname 2>/dev/null || echo "")
fi
if [ -z "$hostname" ] && command -v hostnamectl >/dev/null 2>&1; then
    hostname=$(hostnamectl --static 2>/dev/null || echo "")
fi
if [ -z "$hostname" ] && [ -f /etc/hostname ]; then
    hostname=$(head -n 1 /etc/hostname 2>/dev/null || echo "")
fi
if [ -z "$hostname" ]; then
    hostname=$(uname -n 2>/dev/null || echo "")
fi
if [ -z "$hostname" ]; then
    error "Could not determine hostname. Install 'hostname' or set /etc/hostname, then retry."
fi

# Use FRIENDLY_NAME env var if provided, otherwise use hostname
if [ -n "$FRIENDLY_NAME" ]; then
    friendly_name="$FRIENDLY_NAME"
    info "Using custom friendly name: $friendly_name"
else
    friendly_name="$hostname"
fi

# One lstat, so the entry cannot be swapped between the type and owner checks
owned_entry() {
    _oe_ls=$(ls -ldn -- "$2" 2>/dev/null) || return 1
    read -r _oe_mode _oe_links _oe_uid _oe_rest <<EOT
$_oe_ls
EOT
    [ "$_oe_uid" = "$(id -u)" ] || return 1
    case $1:$_oe_mode in
        -:-*) [ "$_oe_links" = 1 ] ;;
        d:d????-??-?*|dt:d????-??-?*|dt:d????????[tT]*|p:drwx------*) ;;
        *) return 1 ;;
    esac
}

# Same sources and order as the install script, so the server sees one ID per machine
get_machine_id() {
    if [ "$(uname -s 2>/dev/null)" = "Darwin" ]; then
        ioreg -rd1 -c IOPlatformExpertDevice 2>/dev/null | awk -F'"' '/"IOPlatformUUID"/ { print $4; exit }'
        return
    fi
    _mid_conv=""
    if [ "$(uname -s 2>/dev/null)" = "FreeBSD" ]; then
        if [ -f /etc/hostid ]; then
            cat /etc/hostid
            return
        fi
        _uuid=$(sysctl -n kern.hostuuid 2>/dev/null) || _uuid=""
        if [ -n "$_uuid" ]; then
            echo "$_uuid"
            return
        fi
    else
        if owned_entry dt /etc/patchmon && owned_entry - /etc/patchmon/machine-id; then
            _mid_conv=$(head -n 1 /etc/patchmon/machine-id 2>/dev/null | tr -d '[:space:]')
        fi
        if [ -n "$_mid_conv" ] && [ -f /etc/patchmon/.privsep ]; then
            echo "$_mid_conv"
            return
        fi
        for _mid_file in /etc/machine-id /var/lib/dbus/machine-id; do
            _mid=$(head -n 1 "$_mid_file" 2>/dev/null | tr -d '[:space:]')
            case "$_mid" in
                ""|uninitialized) ;;
                *) echo "$_mid"; return ;;
            esac
        done
    fi
    # Reruns must send the same ID, or the server cannot match this machine to its host
    _mid_store=/var/lib/patchmon/machine-id
    _mid=""
    if owned_entry d "${_mid_store%/*}"; then
        if owned_entry - "$_mid_store"; then
            _mid=$(head -n 1 "$_mid_store" 2>/dev/null | tr -d '[:space:]')
        fi
    elif [ -n "$_mid_conv" ]; then
        echo "$_mid_conv"
        return
    fi
    if [ -z "$_mid" ]; then
        if [ "$(uname -s 2>/dev/null)" = "FreeBSD" ]; then
            _mid="patchmon-freebsd-$(hostname 2>/dev/null)-$(date +%s 2>/dev/null)"
        else
            _mid=$( (cat /sys/class/dmi/id/product_uuid || cat /proc/sys/kernel/random/uuid) 2>/dev/null | tr -d '[:space:]')
            [ -n "$_mid" ] && _mid="patchmon-$_mid"
        fi
        if [ -n "$_mid" ] && mkdir -p "${_mid_store%/*}" 2>/dev/null && owned_entry d "${_mid_store%/*}"; then
            (umask 077; set -C; printf '%s\n' "$_mid" > "$_mid_store") 2>/dev/null || true
            _mid_saved=""
            if owned_entry - "$_mid_store"; then
                _mid_saved=$(head -n 1 "$_mid_store" 2>/dev/null | tr -d '[:space:]')
            fi
            if [ -n "$_mid_saved" ]; then _mid=$_mid_saved; fi
        fi
    fi
    echo "$_mid"
}
machine_id=$(get_machine_id 2>/dev/null | head -n 1 || echo "")

# Get OS information
os_info="unknown"
if [ -f /etc/os-release ]; then
    os_info=$(grep "^PRETTY_NAME=" /etc/os-release 2>/dev/null | cut -d'"' -f2 || echo "unknown")
elif command -v sw_vers >/dev/null 2>&1; then
    os_info="$(sw_vers -productName 2>/dev/null) $(sw_vers -productVersion 2>/dev/null)"
fi

# Get IP address (first non-loopback)
ip_address=""
if command -v hostname >/dev/null 2>&1; then
    ip_address=$(hostname -I 2>/dev/null | awk '{print $1}' || echo "")
fi
if [ -z "$ip_address" ] && command -v ip >/dev/null 2>&1; then
    ip_address=$(ip route get 1.1.1.1 2>/dev/null | awk '{for (i = 1; i < NF; i++) if ($i == "src") { print $(i + 1); exit }}' || echo "")
    if [ -z "$ip_address" ]; then
        ip_address=$(ip -4 -o addr show scope global 2>/dev/null | awk '{print $4}' | cut -d'/' -f1 | head -n 1 || echo "")
    fi
fi
if [ -z "$ip_address" ] && command -v ifconfig >/dev/null 2>&1; then
    ip_address=$(ifconfig 2>/dev/null | awk '/inet /{addr = $2; sub(/^addr:/, "", addr); if (addr !~ /^127\./) { print addr; exit }}' || echo "")
fi
if [ -z "$ip_address" ]; then
    warn "Could not determine an IP address for this host"
    ip_address="unknown"
fi

# Detect architecture
arch_raw=$(uname -m 2>/dev/null || echo "unknown")
case "$arch_raw" in
    "x86_64"|"amd64")
        architecture="amd64"
        ;;
    "i386"|"i686")
        architecture="386"
        ;;
    "aarch64"|"arm64")
        architecture="arm64"
        ;;
    "armv7l"|"armv6l"|"arm")
        architecture="arm"
        ;;
    *)
        warn "  ⚠ Unknown architecture '$arch_raw', defaulting to amd64"
        architecture="amd64"
        ;;
esac

# Detect OS. The server cannot work this out for itself at this point: the host
# record is created with os_type "unknown" and no expected_platform, so it has
# no signal until the agent's first report, which cannot happen until the
# correct binary is installed.
case "$(uname -s 2>/dev/null)" in
    "FreeBSD")
        os_type="freebsd"
        ;;
    "Darwin")
        os_type="darwin"
        ;;
    *)
        os_type="linux"
        ;;
esac

info "Hostname: $hostname"
info "Friendly Name: $friendly_name"
info "IP Address: $ip_address"
info "OS: $os_info"
info "Architecture: $architecture"
if [ -n "$machine_id" ]; then
    # POSIX-compliant substring (first 16 chars)
    machine_id_short=$(printf "%.16s" "$machine_id")
    info "Machine ID: ${machine_id_short}..."
else
    info "Machine ID: (not available)"
fi
echo ""

install_script=""
force_enrolled=true
on_exit() {
    rm -f "$install_script"
    if [ "$force_enrolled" != "true" ]; then
        restore_identity /etc/patchmon "$set_aside_dir"
        warn "No new host was created, so the previous configuration was put back"
    fi
}
trap on_exit EXIT
trap 'exit 130' INT TERM HUP

if [ "$FORCE_NEW_HOST" = "true" ]; then
    warn "FORCE_NEW_HOST=true: setting aside this machine's PatchMon credentials and host_id, a new host will be created"
    if ! set_aside_dir=$(set_aside_identity /etc/patchmon); then
        error "Could not move the existing configuration out of /etc/patchmon"
    fi
    if [ -n "$set_aside_dir" ]; then
        info "Previous configuration moved to $set_aside_dir"
        force_enrolled=false
    fi
fi

# ===== CHECK IF AGENT ALREADY INSTALLED =====
info "Checking if agent is already configured..."

agent_bin=/usr/local/bin/patchmon-agent
if [ "$os_type" = "darwin" ]; then
    agent_bin=/usr/local/libexec/patchmon/patchmon-agent
fi

config_check=$(sh -c "
    if [ -f /etc/patchmon/config.yml ] && [ -f /etc/patchmon/credentials.yml ]; then
        if [ -f $agent_bin ]; then
            # Try to ping using existing configuration
            if $agent_bin ping >/dev/null 2>&1; then
                echo 'ping_success'
            else
                echo 'ping_failed'
            fi
        else
            echo 'binary_missing'
        fi
    else
        echo 'not_configured'
    fi
" 2>/dev/null || echo "error")

root_conversion_requested() {
    [ "${PATCHMON_RUN_AS_ROOT:-0}" = "1" ] && [ -f "$1/.privsep" ] && [ ! -L "$1/.privsep" ]
}

# OpenRC reports its supervisor as started even while the agent keeps failing, so look for the agent itself.
agent_service_running() {
    if [ "$1" = "systemd" ]; then
        systemctl is-active --quiet patchmon-agent.service 2>/dev/null
    else
        rc-service patchmon-agent status >/dev/null 2>&1 &&
            { ! command -v pgrep >/dev/null 2>&1 || pgrep -f '^/usr/local/bin/patchmon-agent serve' >/dev/null 2>&1; }
    fi
}

# Looks for up to 15 seconds: a service that restarts is down for 10, and a failing one is up for a moment.
installed_service_stopped() {
    if [ -d /run/systemd/system ] && [ -f /etc/systemd/system/patchmon-agent.service ]; then
        _is_init=systemd
    elif [ -f /etc/init.d/patchmon-agent ] && command -v rc-service >/dev/null 2>&1; then
        _is_init=openrc
    else
        return 1
    fi
    _is_ok=0
    _is_left=15
    while [ "$_is_left" -gt 0 ]; do
        if agent_service_running "$_is_init"; then
            _is_ok=$((_is_ok + 1))
            if [ "$_is_ok" -ge 3 ]; then
                return 1
            fi
        else
            _is_ok=0
        fi
        _is_left=$((_is_left - 1))
        sleep 1
    done
    return 0
}

agent_service_disabled() {
    if [ -d /run/systemd/system ]; then
        ! systemctl is-enabled --quiet patchmon-agent.service 2>/dev/null
    else
        ! rc-update show default 2>/dev/null | grep -q patchmon-agent
    fi
}

if [ "$config_check" = "ping_success" ] && root_conversion_requested /etc/patchmon; then
    info "PATCHMON_RUN_AS_ROOT=1 on a host whose agent runs as patchmon: reinstalling to run it as root"
elif [ "$config_check" = "ping_success" ] && installed_service_stopped; then
    installed_server=$(identity_value "$(patchmon_identity /etc/patchmon)" server)
    if [ -n "$installed_server" ] && ! same_server "$installed_server" "$PATCHMON_URL"; then
        success "The agent on this host belongs to another PatchMon server ($installed_server) - nothing to do"
        exit 0
    fi
    if agent_service_disabled; then
        warn "The agent's service is disabled, so nothing was changed"
        if [ -d /run/systemd/system ]; then
            info "To switch it on again: systemctl enable --now patchmon-agent.service"
        else
            info "To switch it on again: rc-update add patchmon-agent default && rc-service patchmon-agent start"
        fi
        info "If an installation was cut off, run the host's install command from PatchMon again to repair it."
        exit 0
    fi
    warn "This host is enrolled, but the agent's service is not running - reinstalling"
elif [ "$config_check" = "ping_success" ]; then
    success "Host already enrolled and agent ping successful - nothing to do"
    exit 0
elif [ "$config_check" = "ping_failed" ]; then
    warn "Agent configuration exists but ping failed - repairing"
elif [ "$config_check" = "binary_missing" ]; then
    warn "Config exists but agent binary missing - repairing"
elif [ "$config_check" = "not_configured" ]; then
    info "Agent not yet configured - proceeding with enrollment"
else
    warn "Could not check agent status - proceeding with enrollment"
fi
echo ""

install_url="$PATCHMON_URL/api/v1/hosts/install?arch=$architecture&os=$os_type"
if [ "$FORCE_INSTALL" = "true" ]; then
    install_url="$install_url&force=true"
    info "Using force mode - will bypass broken packages"
fi

run_install() {
    info "Installing PatchMon agent..."
    info "Using architecture: $architecture ($os_type)"
    install_exit_code=0
    install_output=$(sh "$1" </dev/null 2>&1) || install_exit_code=$?
    rm -f "$1"
    if [ "$install_exit_code" -eq 0 ] || echo "$install_output" | grep -q "PatchMon Agent installation completed successfully"; then
        success "Agent installed successfully"
    elif echo "$install_output" | grep -q "its service does not run"; then
        echo "$install_output" | tail -n 17
        error "The agent is installed on $friendly_name, but its service does not run, so this host is not monitored"
    else
        error "Failed to install agent (exit: $install_exit_code)"
    fi
}

# Headers go to curl as a config file on stdin, so keys never show in ps. Not -H @-: curl before 7.55 (RHEL 7) sends that text as is.
curl_headers() {
    while [ $# -gt 1 ]; do
        printf 'header = "%s: %s"\n' "$1" "$(printf '%s' "$2" | sed 's/[\\"]/\\&/g')"
        shift 2
    done
}

fetch_install_script() {
    install_script=$(mktemp)
    fetch_exit=0
    fetch_code=$(curl_headers X-API-ID "$1" X-API-KEY "$2" | curl $CURL_FLAGS -K - -o "$install_script" -w "%{http_code}" \
        "$install_url") || fetch_exit=$?
    if [ "$fetch_exit" -ne 0 ]; then
        fetch_code="000"
    fi
}

existing_api_id=""
existing_api_key=""
existing_host_id=""
if [ "$FORCE_NEW_HOST" != "true" ]; then
    identity=$(patchmon_identity /etc/patchmon)
    if same_server "$(identity_value "$identity" server)" "$PATCHMON_URL"; then
        existing_api_id=$(identity_value "$identity" api_id)
        existing_api_key=$(identity_value "$identity" api_key)
        existing_host_id=$(identity_value "$identity" host_id)
    elif [ -n "$(identity_value "$identity" api_id)" ]; then
        warn "Existing agent configuration points at a different PatchMon server; not reusing its credentials"
    fi
fi

# ===== REUSE EXISTING CREDENTIALS =====
if [ -n "$existing_api_id" ] && [ -n "$existing_api_key" ]; then
    info "Found existing credentials ($existing_api_id), checking them with PatchMon..."
    fetch_install_script "$existing_api_id" "$existing_api_key"
    case "$fetch_code" in
        200)
            success "Existing credentials are valid - reinstalling the agent with them"
            run_install "$install_script"
            echo ""
            success "Agent repaired with its existing credentials, no new enrolment was needed"
            exit 0
            ;;
        401)
            rm -f "$install_script"
            warn "Existing credentials are no longer valid - enrolling"
            ;;
        *)
            rm -f "$install_script"
            error "Could not check the existing credentials with $PATCHMON_URL (HTTP $fetch_code). Not enrolling, so that a temporary failure cannot create a duplicate host. Retry later."
            ;;
    esac
fi

# ===== ENROLL HOST =====
info "Enrolling $friendly_name in PatchMon..."

host_id_field=""
if [ -n "$existing_host_id" ]; then
    info "Sending existing host_id $existing_host_id"
    host_id_field=$(printf ',"host_id":"%s"' "$existing_host_id")
fi

json_payload=$(printf '{"friendly_name":"%s","machine_id":"%s"%s,"metadata":{"hostname":"%s","ip_address":"%s","os_info":"%s","architecture":"%s"}}' \
    "$(json_escape "$friendly_name")" \
    "$(json_escape "$machine_id")" \
    "$host_id_field" \
    "$(json_escape "$hostname")" \
    "$(json_escape "$ip_address")" \
    "$(json_escape "$os_info")" \
    "$architecture")

curl_exit=0
response=$(curl_headers X-Auto-Enrollment-Key "$AUTO_ENROLLMENT_KEY" X-Auto-Enrollment-Secret "$AUTO_ENROLLMENT_SECRET" | curl $CURL_FLAGS --show-error -X POST -K - \
    -H "Content-Type: application/json" \
    -d "$json_payload" \
    "$PATCHMON_URL/api/v1/auto-enrollment/enroll" \
    -w "\n%{http_code}" 2>&1) || curl_exit=$? #if curl fails, we store the exit code

if [ "$curl_exit" -ne 0 ]; then
    error "Could not reach $PATCHMON_URL - $(echo "$response" | sed '$d')"
fi

http_code=$(echo "$response" | tail -n 1)
body=$(echo "$response" | sed '$d')
existing_name=$(echo "$body" | grep -o '"friendly_name":"[^"]*"' | cut -d'"' -f4 || echo "")

case "$(enrol_outcome "$http_code" "$body")" in
    created|reenrolled)
        # Use grep and cut instead of jq since jq may not be installed
        api_id=$(echo "$body" | grep -o '"api_id":"[^"]*' | cut -d'"' -f4 || echo "")
        api_key=$(echo "$body" | grep -o '"api_key":"[^"]*' | cut -d'"' -f4 || echo "")
        new_host_id=$(enrolled_host_id "$body")

        if [ -z "$api_id" ] || [ -z "$api_key" ]; then
            error "Failed to parse API credentials from response"
        fi

        if [ "$http_code" = "200" ]; then
            success "Credentials re-issued for the existing host: $api_id"
        else
            success "Host enrolled successfully: $api_id"
        fi
        force_enrolled=true
        write_stub_config /etc/patchmon "$PATCHMON_URL" "$new_host_id"
        echo ""

        fetch_install_script "$api_id" "$api_key"
        if [ "$fetch_code" != "200" ]; then
            rm -f "$install_script"
            rerun_hint="Rerun this script to retry"
            [ "$FORCE_NEW_HOST" = "true" ] && rerun_hint="Rerun this script without FORCE_NEW_HOST to retry"
            error "Failed to download the install script (HTTP $fetch_code). $rerun_hint; the host will not be enrolled twice."
        fi
        run_install "$install_script"
        ;;
    host_reporting)
        warn "PatchMon says this host${existing_name:+ ($existing_name)} is already reporting; skipping"
        warn "This is usually a cloned machine, or credentials regenerated in PatchMon but not applied here."
        warn "Reinstall it with the install command on the host's page, or rerun with FORCE_NEW_HOST=true to enrol this machine as a separate host."
        exit 0
        ;;
    host_not_reenrollable)
        warn "This host${existing_name:+ ($existing_name)} was added to PatchMon another way; skipping"
        warn "Use the install command on the host's page in PatchMon."
        exit 0
        ;;
    already_enrolled)
        if [ "$FORCE_NEW_HOST" = "true" ]; then
            printf "%b\n" "${RED}[ERROR]${NC} FORCE_NEW_HOST: PatchMon already has a host with this machine ID and name${existing_name:+ ($existing_name)}: the machine this one was cloned from, or a host an earlier FORCE_NEW_HOST run already created for it. Do not remove it. If it is the original, rerun with a different FRIENDLY_NAME or give this machine its own /etc/machine-id; if it is this machine's new host, rerun without FORCE_NEW_HOST." >&2
            exit 1
        fi
        if [ -n "$existing_name" ]; then
            warn "This host is already enrolled in PatchMon as '$existing_name'; skipping"
        else
            warn "This host is already enrolled in PatchMon; skipping"
        fi
        warn "Remove the host in PatchMon before it can be enrolled again"
        exit 0
        ;;
    retry_later)
        printf "%b\n" "${RED}[ERROR]${NC} PatchMon asked to retry later (HTTP 429): $body" >&2
        exit 1
        ;;
    *)
        printf "%b\n" "${RED}[ERROR]${NC} Failed to enroll $friendly_name - HTTP $http_code" >&2
        printf "%b\n" "Response: $body" >&2
        exit 1
        ;;
esac

echo ""
success "Auto-enrollment complete!"
exit 0
