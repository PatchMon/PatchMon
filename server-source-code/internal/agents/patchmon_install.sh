#!/bin/sh
# PatchMon Agent Installation Script
# POSIX-compliant shell script (works with dash, ash, bash, etc.)
# Usage: curl -s {PATCHMON_URL}/api/v1/hosts/install -H "X-API-ID: {API_ID}" -H "X-API-KEY: {API_KEY}" | sh

set -e

# This placeholder will be dynamically replaced by the server when serving this
# script based on the "ignore SSL self-signed" setting. If set to -k, curl will
# ignore certificate validation. Otherwise, it will be empty for secure default.
# CURL_FLAGS is now set via environment variables by the backend

# Colors for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
NC='\033[0m' # No Color

# Functions
error() {
    printf "%b\n" "${RED}ERROR: $1${NC}" >&2
    exit 1
}

info() {
    printf "%b\n" "${BLUE}INFO: $1${NC}"
}

success() {
    printf "%b\n" "${GREEN}SUCCESS: $1${NC}"
}

warning() {
    printf "%b\n" "${YELLOW}WARNING: $1${NC}"
}

# Check if running as root
if [ "$(id -u)" -ne 0 ]; then
   error "This script must be run as root (use sudo)"
fi

darwin_dir_is_secure() {
    [ -d "$1" ] && [ ! -L "$1" ] || return 1
    [ "$(stat -f %u "$1")" = "0" ] || return 1
    _mode=$(stat -f %Lp "$1") || return 1
    [ $((0$_mode & 022)) -eq 0 ]
}

darwin_prepare_bin_dir() {
    darwin_dir_is_secure / || return 1
    _path=""
    for _seg in usr local libexec patchmon; do
        _path="$_path/$_seg"
        if [ ! -e "$_path" ] && [ ! -L "$_path" ]; then
            mkdir -m 0755 "$_path" || return 1
            chown root:wheel "$_path" || return 1
        fi
        if ! darwin_dir_is_secure "$_path"; then
            warning "$_path must be a directory (not a symlink) owned by root and not writable by group or others"
            return 1
        fi
    done
}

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

darwin_strip_url() {
    _u=$(printf '%s' "$1" | sed 's/^[[:space:]]*//;s/[[:space:]]*$//')
    case "$_u" in
        *://*) _u="$(printf '%s' "${_u%%://*}" | tr '[:upper:]' '[:lower:]')://${_u#*://}" ;;
    esac
    while :; do
        case "$_u" in
            */) _u=${_u%/} ;;
            *) break ;;
        esac
    done
    printf '%s' "$_u"
}

# Mirrors the agent's enrolmentLockError: a locked Mac may only (re-)enrol with the pinned ServerURL.
darwin_install_refused() {
    darwin_enrolment_locked "$1" || return 1
    _pinned=""
    if darwin_managed_prefs_trusted; then
        _pinned=$(darwin_managed_pref ServerURL | sed -n 's/^[[:space:]]*<string>\(.*\)<\/string>[[:space:]]*$/\1/p' | sed 's/&amp;/\&/g')
        _pinned=$(darwin_strip_url "$_pinned")
    fi
    _target=$(darwin_strip_url "$2")
    if [ -z "$_pinned" ]; then
        [ -f /etc/patchmon/credentials.yml ]
        return
    fi
    [ "$_pinned" != "$_target" ]
}

# Installs PatchMonAgent.pkg (the menu bar app) when the server has one signed and notarised
# by the agent's own Developer ID team. On failure DARWIN_APP_NOTE says why; the agent stays installed.
darwin_install_app() {
    _agent="$1"
    DARWIN_APP_NOTE=""
    _team=$(codesign -dv --verbose=2 "$_agent" 2>&1 | sed -n 's/^TeamIdentifier=\([A-Z0-9]\{10\}\)$/\1/p')
    if [ -z "$_team" ] || ! codesign --verify --strict "$_agent" >/dev/null 2>&1; then
        DARWIN_APP_NOTE="the agent binary is not signed with a Developer ID, so the installer package cannot be matched to it"
        return 1
    fi
    # Never TMPDIR: installer runs the pkg as root, so no other user may be able to swap it after the checks.
    _pkgdir=$(mktemp -d "${_agent%/*}/.patchmon-pkg.XXXXXX") || { DARWIN_APP_NOTE="could not create a temporary directory"; return 1; }
    if [ -L "$_pkgdir" ] || [ ! -d "$_pkgdir" ] || [ -z "$(find "$_pkgdir" -maxdepth 0 -user "$(id -u)" -perm 700 2>/dev/null)" ]; then
        DARWIN_APP_NOTE="the temporary directory $_pkgdir is not a private directory owned by $(id -un)"
        return 1
    fi
    _pkg="$_pkgdir/PatchMonAgent.pkg"
    _code=$(printf 'X-API-ID: %s\nX-API-KEY: %s\n' "$API_ID" "$API_KEY" | curl $CURL_FLAGS -sS -H @- -o "$_pkg" -w '%{http_code}' \
        "$PATCHMON_URL/api/v1/hosts/agent/download?os=darwin&format=pkg" 2>/dev/null) || _code=""
    case "$_code" in
        200) ;;
        404) DARWIN_APP_NOTE="the server has no macOS installer package" ;;
        *) DARWIN_APP_NOTE="the installer package could not be downloaded (HTTP ${_code:-error})" ;;
    esac
    if [ -z "$DARWIN_APP_NOTE" ]; then
        _sig=$(pkgutil --check-signature "$_pkg" 2>&1 | sed 's/^[[:space:]]*//') || _sig=""
        if ! printf '%s\n' "$_sig" | grep -qx 'Status: signed by a developer certificate issued by Apple for distribution' \
            || ! printf '%s\n' "$_sig" | grep -qx 'Notarization: trusted by the Apple notary service' \
            || ! printf '%s\n' "$_sig" | grep -qx "1\. Developer ID Installer: .* ($_team)" \
            || ! printf '%s\n' "$_sig" | grep -qx '2\. Developer ID Certification Authority' \
            || ! printf '%s\n' "$_sig" | grep -qx '3\. Apple Root CA'; then
            DARWIN_APP_NOTE="the installer package is not a notarised Developer ID Installer package from team $_team, the agent's team"
        fi
    fi
    if [ -z "$DARWIN_APP_NOTE" ]; then
        _gk=$(spctl -a -vv -t install "$_pkg" 2>&1) || _gk=""
        if ! printf '%s\n' "$_gk" | grep -qx 'source=Notarized Developer ID' \
            || ! printf '%s\n' "$_gk" | grep -qx "origin=Developer ID Installer: .* ($_team)"; then
            DARWIN_APP_NOTE="Gatekeeper does not accept the installer package"
        fi
    fi
    if [ -z "$DARWIN_APP_NOTE" ] && ! installer -pkg "$_pkg" -target / >/dev/null 2>&1; then
        DARWIN_APP_NOTE="Installer failed to install the package"
        "$_agent" service install >/dev/null 2>&1 || warning "Failed to restart the LaunchDaemon. Check: $_agent service status"
    fi
    rm -rf "$_pkgdir"
    [ -z "$DARWIN_APP_NOTE" ]
}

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

# True when only this user can create or replace anything on the way to $1
root_only_dir() {
    _ro=$(cd -P -- "$1" 2>/dev/null && pwd -P) || return 1
    while owned_entry d "$_ro"; do
        if [ "$_ro" = / ]; then return 0; fi
        _ro=${_ro%/*}
        if [ -z "$_ro" ]; then _ro=/; fi
    done
    return 1
}

# Any user may hard link policy.yaml, so a second link counts only where others can add files
owned_policy() {
    _op_ls=$(ls -ldn -- "$1" 2>/dev/null) || return 1
    read -r _op_mode _op_links _op_uid _op_rest <<EOT
$_op_ls
EOT
    [ "$_op_uid" = "$(id -u)" ] || return 1
    case $_op_mode in
        -????-??-?*) ;;
        *) return 1 ;;
    esac
    [ "$_op_links" = 1 ] || root_only_dir "${1%/*}"
}

refuse_symlink() {
    if [ -L "$1" ]; then
        error "$1 is a symlink; refusing to write through it. Remove it and run the installer again."
    fi
}

require_owned_policy() {
    refuse_symlink /etc/patchmon/policy.yaml
    if [ -e /etc/patchmon/policy.yaml ] && ! owned_policy /etc/patchmon/policy.yaml; then
        error "/etc/patchmon/policy.yaml is not a regular file owned by root, is writable by group or others, or has a second link in a folder others can write to, so it was left as it is. Check its settings, replace it with a copy only root can write, and run the installer again."
    fi
}

DEFAULT_ROOT_POLICY='mode: full
run_as_root: true
allow_compliance: true
allow_remediation: true
allow_docker_socket: false
allow_remote_scap_fetch: false
allow_reboot: true
allow_package_cleanup: true
allow_package_purge: false
allow_hooks: false
hooks_remote_managed: false
'

policy_env_bool() {
    case "$1" in
        0) echo false ;;
        1) echo true ;;
    esac
}

# Writes PATCHMON_ALLOW_* overrides into policy.yaml. A missing file gets only those keys, so every other key keeps its default.
apply_policy_env() {
    _pe_reboot=$(policy_env_bool "${PATCHMON_ALLOW_REBOOT:-}")
    _pe_cleanup=$(policy_env_bool "${PATCHMON_ALLOW_PACKAGE_CLEANUP:-}")
    _pe_purge=$(policy_env_bool "${PATCHMON_ALLOW_PACKAGE_PURGE:-}")
    _pe_hooks=$(policy_env_bool "${PATCHMON_ALLOW_HOOKS:-}")
    _pe_remote=$(policy_env_bool "${PATCHMON_HOOKS_REMOTE_MANAGED:-}")
    _pe_docker=$(policy_env_bool "${PATCHMON_ALLOW_DOCKER:-}")
    if [ -z "$_pe_reboot$_pe_cleanup$_pe_purge$_pe_hooks$_pe_remote$_pe_docker" ]; then
        return 0
    fi
    _policy=/etc/patchmon/policy.yaml
    require_owned_policy
    _pdir=$(mktemp -d "/etc/patchmon/.policy.$$.XXXXXX") || error "Cannot create a temporary directory in /etc/patchmon"
    _ptmp="$_pdir/policy.yaml"
    {
        if [ -e "$_policy" ]; then cat "$_policy"; fi
    } | awk -v r="$_pe_reboot" -v c="$_pe_cleanup" -v p="$_pe_purge" -v h="$_pe_hooks" -v m="$_pe_remote" -v d="$_pe_docker" '
        BEGIN {
            n = split("allow_reboot allow_package_cleanup allow_package_purge allow_hooks hooks_remote_managed allow_docker_socket", keys, " ")
            want["allow_reboot"] = r; want["allow_package_cleanup"] = c; want["allow_package_purge"] = p; want["allow_hooks"] = h
            want["hooks_remote_managed"] = m; want["allow_docker_socket"] = d
        }
        {
            line = $0
            for (i = 1; i <= n; i++) {
                k = keys[i]
                if (want[k] == "" || index(line, k) == 0 || line ~ /^[ \t]*#/) continue
                if (line ~ ("^[ \t]*" k "[ \t]*:") && !seen[k]) {
                    match(line, /^[ \t]*/)
                    line = substr(line, 1, RLENGTH) k ": " want[k]
                    seen[k] = 1
                    continue
                }
                if (line ~ ("^[ \t]*" k "([^A-Za-z0-9_]|$)") || line ~ ("^[ \t]*[\"\047]" k "[\"\047]") || line ~ /^[ \t]*\{/) {
                    print "policy.yaml line " NR " sets " k " in a form the installer cannot change safely: " $0 > "/dev/stderr"
                    bad = 1
                    exit 3
                }
            }
            print line
        }
        END {
            if (bad) exit 3
            for (i = 1; i <= n; i++) if (want[keys[i]] != "" && !seen[keys[i]]) print keys[i] ": " want[keys[i]]
        }' > "$_ptmp" || { rm -f -- "$_ptmp"; rmdir -- "$_pdir" 2>/dev/null; error "Could not update $_policy. Fix the line named above by hand, then run the installer again."; }
    chown 0:0 "$_ptmp"
    chmod 644 "$_ptmp"
    if ! mv -f -- "$_ptmp" /etc/patchmon/; then
        rm -f -- "$_ptmp"
        rmdir -- "$_pdir" 2>/dev/null || true
        error "Could not replace $_policy. Remove it and run the installer again."
    fi
    rmdir -- "$_pdir"
    info "Applied PATCHMON_ALLOW_* settings to $_policy"
}

for _pv in "PATCHMON_ALLOW_REBOOT=${PATCHMON_ALLOW_REBOOT:-}" "PATCHMON_ALLOW_PACKAGE_CLEANUP=${PATCHMON_ALLOW_PACKAGE_CLEANUP:-}" \
    "PATCHMON_ALLOW_PACKAGE_PURGE=${PATCHMON_ALLOW_PACKAGE_PURGE:-}" \
    "PATCHMON_ALLOW_HOOKS=${PATCHMON_ALLOW_HOOKS:-}" "PATCHMON_HOOKS_REMOTE_MANAGED=${PATCHMON_HOOKS_REMOTE_MANAGED:-}" \
    "PATCHMON_ALLOW_DOCKER=${PATCHMON_ALLOW_DOCKER:-}"; do
    case "${_pv#*=}" in
        ""|0|1) ;;
        *) error "${_pv%%=*} must be 0 or 1" ;;
    esac
done

# Before anything is stopped or replaced, so that a refusal leaves the agent running
if [ "${PATCHMON_RUN_AS_ROOT:-0}" = "1" ] || [ -n "${PATCHMON_ALLOW_REBOOT:-}${PATCHMON_ALLOW_PACKAGE_CLEANUP:-}${PATCHMON_ALLOW_PACKAGE_PURGE:-}${PATCHMON_ALLOW_HOOKS:-}${PATCHMON_HOOKS_REMOTE_MANAGED:-}${PATCHMON_ALLOW_DOCKER:-}" ]; then
    require_owned_policy
fi

install_darwin() {
    _label="net.patchmon.agent"
    _bin_dir="/usr/local/libexec/patchmon"
    _bin="$_bin_dir/patchmon-agent"

    if darwin_install_refused "$_bin" "$PATCHMON_URL"; then
        printf '%s\n' "Enrolment is locked by your organisation's device management profile. Remove the PatchMon profile via MDM to change it." >&2
        exit 1
    fi

    if [ -z "$PATCHMON_URL" ] || [ -z "$API_ID" ] || [ -z "$API_KEY" ]; then
        error "Missing required parameters. This script should be called via the PatchMon web interface."
    fi
    if [ -z "$ENROLL_TOKEN" ]; then
        error "This install command was not generated for macOS. Copy the macOS install command from PatchMon and run it again."
    fi
    _token="$ENROLL_TOKEN"
    unset ENROLL_TOKEN BOOTSTRAP_TOKEN

    case "${ARCHITECTURE:-$(uname -m 2>/dev/null)}" in
        arm64|aarch64) ARCHITECTURE="arm64" ;;
        x86_64|amd64) ARCHITECTURE="amd64" ;;
        *) error "Unsupported architecture '${ARCHITECTURE:-$(uname -m 2>/dev/null)}' for macOS. Must be one of: arm64, amd64" ;;
    esac

    MACHINE_ID=$(ioreg -rd1 -c IOPlatformExpertDevice 2>/dev/null | awk -F'"' '/"IOPlatformUUID"/ { print $4; exit }')
    [ -n "$MACHINE_ID" ] || error "Could not read IOPlatformUUID from ioreg"
    export MACHINE_ID

    info "Starting PatchMon Agent Installation (macOS)..."
    info "Server: $PATCHMON_URL"
    info "API ID: $(echo "$API_ID" | cut -c1-16)..."
    info "Machine ID: $(echo "$MACHINE_ID" | cut -c1-16)..."
    info "Architecture: $ARCHITECTURE"
    info "Platform: darwin ($(sw_vers -productVersion 2>/dev/null || echo unknown))"

    command -v curl >/dev/null 2>&1 || error "curl is required but was not found"

    info "Preparing $_bin_dir..."
    darwin_prepare_bin_dir || error "Refusing to install into an insecure directory tree"

    if [ -x "$_bin" ] && [ -f /etc/patchmon/config.yml ] && [ -f /etc/patchmon/credentials.yml ]; then
        info "Found existing agent configuration, testing it with ping..."
        if "$_bin" ping >/dev/null 2>&1; then
            success "Agent is already configured and ping successful"
            info "Existing configuration is working - skipping installation"
            info "If you want to reinstall, remove the configuration files first:"
            info "  sudo rm -f /etc/patchmon/config.yml /etc/patchmon/credentials.yml"
            echo ""
            exit 0
        fi
        warning "Agent configuration exists but ping failed, re-enrolling"
    fi

    info "Downloading PatchMon agent binary..."
    _dl=$(mktemp "$_bin_dir/.patchmon-agent.download.XXXXXX") || error "Cannot create a temporary file in $_bin_dir"
    # Headers go through stdin so the API key never shows up in ps output.
    if ! printf 'X-API-ID: %s\nX-API-KEY: %s\n' "$API_ID" "$API_KEY" | curl $CURL_FLAGS -fS -H @- \
        "$PATCHMON_URL/api/v1/hosts/agent/download?arch=$ARCHITECTURE&os=darwin&force=binary" \
        -o "$_dl"; then
        rm -f "$_dl"
        error "Failed to download the agent binary from $PATCHMON_URL. Check the server URL, credentials and network, then re-run the installation script."
    fi
    if [ ! -s "$_dl" ]; then
        rm -f "$_dl"
        error "Downloaded agent binary is empty"
    fi
    chown root:wheel "$_dl"
    chmod 0755 "$_dl"
    if ! "$_dl" --version >/dev/null 2>&1; then
        rm -f "$_dl"
        error "Downloaded file is not a working agent binary for darwin/$ARCHITECTURE"
    fi
    # Rename, never copy over: macOS kills processes whose signed binary is modified in place.
    mv -f "$_dl" "$_bin" || error "Failed to move the agent binary into $_bin"

    AGENT_VERSION=$("$_bin" --version 2>/dev/null | awk '{print $NF}')
    [ -n "$AGENT_VERSION" ] || AGENT_VERSION="Unknown"
    info "Agent version: $AGENT_VERSION"

    info "Enrolling with $PATCHMON_URL..."
    set -- --force --url "$PATCHMON_URL" --bootstrap-token-stdin
    if [ "$SKIP_SSL_VERIFY" = "true" ]; then
        set -- "$@" --skip-ssl-verify
    fi
    if [ "$PATCHMON_MAC_TOOLS" = "1" ]; then
        set -- "$@" --install-mac-tools
    fi
    printf '%s\n' "$_token" | "$_bin" enroll "$@" \
        || error "Enrolment failed. The install command is valid for 5 minutes; copy a fresh one from PatchMon and re-run it."
    _token=""

    info "Installing LaunchDaemon $_label..."
    "$_bin" service install || error "Failed to install the LaunchDaemon. Check: $_bin service status"
    apply_policy_env

    _link="/usr/local/bin/patchmon-agent"
    if darwin_dir_is_secure /usr/local/bin && { [ ! -e "$_link" ] || [ -L "$_link" ]; }; then
        ln -sf "$_bin" "$_link" && info "Linked $_link -> $_bin"
    fi

    info "Installing the PatchMon Agent menu bar app..."
    _app_line="   • Menu bar app: /Applications/PatchMon Agent.app"
    if darwin_install_app "$_bin"; then
        info "Installed the menu bar app from PatchMonAgent.pkg"
        _pkg_version=$("$_bin" --version 2>/dev/null | awk '{print $NF}')
        if [ "$_pkg_version" != "$AGENT_VERSION" ]; then
            warning "PatchMonAgent.pkg carried agent ${_pkg_version:-of an unknown version}, not the downloaded $AGENT_VERSION. Agent ${_pkg_version:-unknown} is now installed."
        fi
    else
        warning "The menu bar app was not installed: $DARWIN_APP_NOTE. The agent is installed and running."
        _app_line="   • Menu bar app: not installed ($DARWIN_APP_NOTE)"
    fi

    success "PatchMon Agent installation completed successfully!"
    echo ""
    printf "%b\n" "${GREEN}Installation Summary:${NC}"
    echo "   • Agent binary: $_bin"
    echo "   • Configuration directory: /etc/patchmon"
    echo "   • LaunchDaemon: /Library/LaunchDaemons/$_label.plist"
    echo "$_app_line"
    echo "   • Logs: /Library/Logs/PatchMon/agent.log"
    echo "   • Architecture: $ARCHITECTURE"
    if [ "$PATCHMON_MAC_TOOLS" = "1" ]; then
        echo "   • Homebrew will be installed in the background once an administrator is logged in."
    fi
    launchctl print "system/$_label" 2>/dev/null | awk '($1 == "state" || $1 == "pid") && !seen[$1]++ { print "   • Service " $1 ": " $3 }'
    echo ""
    printf "%b\n" "${BLUE}Management Commands:${NC}"
    echo "   • Test connection: $_bin ping"
    echo "   • Service status: $_bin service status"
    echo "   • launchd status: launchctl print system/$_label"
    echo "   • Service logs: tail -f /Library/Logs/PatchMon/agent.log"
    echo "   • Restart service: launchctl kickstart -k system/$_label"
    echo ""
    printf "%b\n" "${YELLOW}macOS may show a \"Background Items Added\" notification for PatchMon. This is expected; the agent runs as a system LaunchDaemon.${NC}"
    echo ""
    success "Your system is now being monitored by PatchMon!"
}

if [ "$(uname -s 2>/dev/null)" = "Darwin" ]; then
    install_darwin
    exit 0
fi

# Verify system datetime and timezone
verify_datetime() {
    info "Verifying system datetime and timezone..."
    
    # Get current system time
    system_time=$(date)
    timezone=$(timedatectl show --property=Timezone --value 2>/dev/null || echo "Unknown")
    
    # Display current datetime info
    echo ""
    printf "%b\n" "${BLUE}Current System Date/Time:${NC}"
    echo "   • Date/Time: $system_time"
    echo "   • Timezone: $timezone"
    echo ""
    
    # Check if we can read from stdin (interactive terminal)
    if [ -t 0 ]; then
        # Interactive terminal - ask user
        printf "Does this date/time look correct to you? (y/N): "
        read -r response
        case "$response" in
            [Yy]*) 
                success "Date/time verification passed"
                echo ""
                return 0
                ;;
            *)
            echo ""
            printf "%b\n" "${RED}Date/time verification failed${NC}"
            echo ""
            printf "%b\n" "${YELLOW}Please fix the date/time and re-run the installation script:${NC}"
            echo "   sudo timedatectl set-time 'YYYY-MM-DD HH:MM:SS'"
            echo "   sudo timedatectl set-timezone 'America/New_York'  # or your timezone"
            echo "   sudo timedatectl list-timezones  # to see available timezones"
            echo ""
                printf "%b\n" "${BLUE}After fixing the date/time, re-run this installation script.${NC}"
                error "Installation cancelled - please fix date/time and re-run"
                ;;
        esac
    else
        # Non-interactive (piped from curl) - show warning and continue
        printf "%b\n" "${YELLOW}Non-interactive installation detected${NC}"
        echo ""
        echo "Please verify the date/time shown above is correct."
        echo "If the date/time is incorrect, it may cause issues with:"
        echo "   • Logging timestamps"
        echo "   • Scheduled updates"
        echo "   • Data synchronization"
        echo ""
        printf "%b\n" "${GREEN}Continuing with installation...${NC}"
        success "Date/time verification completed (assumed correct)"
        echo ""
    fi
}

# Run datetime verification
verify_datetime

# Keeps the newest three regular files per owner matching $2 in $1; names carry a sortable timestamp.
prune_backups() {
    (
        _nl='
'
        _parent=$(cd -P -- "${1%/*}/" 2>/dev/null && pwd -P) || exit 0
        cd -P -- "$1" 2>/dev/null || exit 0
        [ "$(pwd -P)" = "${_parent%/}/${1##*/}" ] || exit 0
        for _f in ./$2; do
            case $_f in *"$_nl"*) continue ;; esac
            _o=$(ls -ldn -- "$_f" 2>/dev/null)
            _o=$(printf '%s\n' "$_o" | awk '{ print substr($1, 1, 1), $3 }')
            case $_o in "- "*) printf '%s/%s\n' "${_o#- }" "${_f#./}" ;; esac
        done | sort -r | awk -F/ '++n[$1] > 3 { print substr($0, length($1) + 2) }' | while IFS= read -r _old; do
            rm -f -- "./$_old" || :
        done
    )
}

# Renames $1 to $2 in the same directory through a private one, so a link planted at $2 is never followed.
move_aside() {
    _ma_tmp=$(mktemp -d "${1%/*}/.move.$$.XXXXXX") || return 1
    mv -- "$1" "$_ma_tmp/$2" || { rmdir -- "$_ma_tmp" 2>/dev/null || true; return 1; }
    _ma_ls=$(ls -ldn -- "$_ma_tmp/$2" 2>/dev/null) || _ma_ls=""
    case $(printf '%s\n' "$_ma_ls" | awk 'NR == 1 { print substr($1, 1, 1), $2 }') in
        "- 1")
            if mv -f -- "$_ma_tmp/$2" "${1%/*}/"; then
                rmdir -- "$_ma_tmp"
                return 0
            fi
            ;;
    esac
    if mv -- "$_ma_tmp/$2" "$_ma_tmp/${1##*/}" && mv -f -- "$_ma_tmp/${1##*/}" "${1%/*}/"; then
        rmdir -- "$_ma_tmp" 2>/dev/null || true
    fi
    return 1
}

# Clean up old files (keep only last 3 of each type)
cleanup_old_files() {
    # Clean up old credential backups
    prune_backups /etc/patchmon 'credentials.yml.backup.*'
    
    # Clean up old config backups
    prune_backups /etc/patchmon 'config.yml.backup.*'
    
    # Clean up old agent backups
    prune_backups /usr/local/bin 'patchmon-agent.backup.*'
    
    # Clean up old log files
    prune_backups /etc/patchmon/logs 'patchmon-agent.log.old.*'
    
    # Clean up old shell script backups (if any exist)
    prune_backups /usr/local/bin 'patchmon-agent.sh.backup.*'
    
    # Clean up old credentials backups (if any exist)
    prune_backups /etc/patchmon 'credentials.backup.*'
}

# Run cleanup at start
cleanup_old_files

# Never recursive: a directory left inside belongs to someone else and is kept. A live PID in the name keeps a directory only if it is under five minutes old and that process started before it.
sweep_private_dirs() {
    owned_entry dt "$1" || return 0
    for _sp in "$1"/.identity.* "$1"/.stub.* "$1"/.move.* "$1"/.install.* "$1"/.policy.*; do
        owned_entry p "$_sp" || continue
        _pu_live=""
        _pu_pid=${_sp##*/}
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
                            if [ -n "$_pu_stamp" ] && [ -n "$_pu_mark" ] && TZ=UTC0 touch -t "$_pu_stamp" "$_pu_mark" 2>/dev/null && [ "$_sp" -ot "$_pu_mark" ]; then
                                _pu_live=""
                            fi
                            if [ -n "$_pu_mark" ]; then rm -f -- "$_pu_mark"; fi
                            ;;
                    esac
                fi
                ;;
        esac
        if [ -n "$_pu_live" ]; then
            warning "Skipped $_sp: process $_pu_pid, which may have created it, is still running. Remove it by hand once that run has finished."
            continue
        fi
        case ${_sp##*/} in
            .identity.*) rm -f -- "$_sp/f" ;;
            .stub.*) rm -f -- "$_sp/config.yml" ;;
            .install.*) rm -f -- "$_sp/config.yml" "$_sp/credentials.yml" ;;
            .policy.*) rm -f -- "$_sp/policy.yaml" ;;
        esac
        rmdir -- "$_sp" 2>/dev/null || warning "Left $_sp in place because it is not empty; check what is in it and remove it by hand."
    done
}

# Generate or retrieve machine ID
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

# Parse arguments from environment (passed via HTTP headers)
if [ -z "$PATCHMON_URL" ] || [ -z "$API_ID" ] || [ -z "$API_KEY" ]; then
    error "Missing required parameters. This script should be called via the PatchMon web interface."
fi

# Default PATCHMON_OS to linux if not set (backward compatibility when os param not in URL)
PATCHMON_OS="${PATCHMON_OS:-linux}"

# Auto-detect architecture if not explicitly set
if [ -z "$ARCHITECTURE" ]; then
    arch_raw=$(uname -m 2>/dev/null || echo "unknown")
    
    # Map architecture to supported values
    case "$arch_raw" in
        "x86_64")
            ARCHITECTURE="amd64"
            ;;
        "i386"|"i686")
            ARCHITECTURE="386"
            ;;
        "aarch64"|"arm64")
            ARCHITECTURE="arm64"
            ;;
        "armv7l"|"armv6l"|"arm")
            ARCHITECTURE="arm"
            ;;
        *)
            warning "Unknown architecture '$arch_raw', defaulting to amd64"
            ARCHITECTURE="amd64"
            ;;
    esac
fi

# Validate architecture (FreeBSD supports amd64 and arm64 only)
if [ "$PATCHMON_OS" = "freebsd" ]; then
    if [ "$ARCHITECTURE" != "amd64" ] && [ "$ARCHITECTURE" != "arm64" ]; then
        error "Invalid architecture '$ARCHITECTURE' for FreeBSD. Must be one of: amd64, arm64"
    fi
else
    if [ "$ARCHITECTURE" != "amd64" ] && [ "$ARCHITECTURE" != "386" ] && [ "$ARCHITECTURE" != "arm64" ] && [ "$ARCHITECTURE" != "arm" ]; then
        error "Invalid architecture '$ARCHITECTURE'. Must be one of: amd64, 386, arm64, arm"
    fi
fi

# Check if --force flag is set (for bypassing broken packages)
FORCE_INSTALL="${FORCE_INSTALL:-false}"
case "$*" in
    *"--force"*) FORCE_INSTALL="true" ;;
esac
if [ "$FORCE_INSTALL" = "true" ]; then
    FORCE_INSTALL="true"
    warning "Force mode enabled - will bypass broken packages"
fi

# Get unique machine ID for this host
sweep_private_dirs /etc/patchmon
MACHINE_ID=$(get_machine_id)
export MACHINE_ID

info "Starting PatchMon Agent Installation..."
info "Server: $PATCHMON_URL"
info "API ID: $(echo "$API_ID" | cut -c1-16)..."
info "Machine ID: $(echo "$MACHINE_ID" | cut -c1-16)..."
info "Architecture: $ARCHITECTURE"
info "Platform: $PATCHMON_OS"

# Install required dependencies
info "Installing required dependencies..."
echo ""

# Function to check if a command exists
command_exists() {
    command -v "$1" >/dev/null 2>&1
}

# Function to install packages with error handling
install_apt_packages() {
    # Space-separated list of packages
    _packages="$*"
    _missing_packages=""
    
    # Check which packages are missing
    for pkg in $_packages; do
        if ! command_exists "$pkg"; then
            _missing_packages="$_missing_packages $pkg"
        fi
    done
    
    # Trim leading space
    _missing_packages=$(echo "$_missing_packages" | sed 's/^ //')
    
    if [ -z "$_missing_packages" ]; then
        success "All required packages are already installed"
        return 0
    fi
    
    info "Need to install: $_missing_packages"
    
    # Build apt-get command based on force mode
    _apt_cmd="apt-get install $_missing_packages -y"
    
    if [ "$FORCE_INSTALL" = "true" ]; then
        info "Using force mode - bypassing broken packages..."
        _apt_cmd="$_apt_cmd -o APT::Get::Fix-Broken=false -o DPkg::Options::=\"--force-confold\" -o DPkg::Options::=\"--force-confdef\""
    fi
    
    # Try to install packages
    if eval "$_apt_cmd" 2>&1; then
        success "Packages installed successfully"
        return 0
    else
        warning "Package installation encountered issues, checking if required tools are available..."
        
        # Verify critical dependencies are actually available
        _all_ok=true
        for pkg in $_packages; do
            if ! command_exists "$pkg"; then
                if [ "$FORCE_INSTALL" = "true" ]; then
                    error "Critical dependency '$pkg' is not available even with --force. Please install manually."
                else
                    error "Critical dependency '$pkg' is not available. Try again with --force flag or install manually: apt-get install $pkg"
                fi
                _all_ok=false
            fi
        done
        
        if $_all_ok; then
            success "All required tools are available despite installation warnings"
            return 0
        else
            return 1
        fi
    fi
}

# Function to check and install packages for yum/dnf
install_yum_dnf_packages() {
    _pkg_manager="$1"
    shift
    _packages="$*"
    _missing_packages=""
    
    # Check which packages are missing
    for pkg in $_packages; do
        if ! command_exists "$pkg"; then
            _missing_packages="$_missing_packages $pkg"
        fi
    done
    
    # Trim leading space
    _missing_packages=$(echo "$_missing_packages" | sed 's/^ //')
    
    if [ -z "$_missing_packages" ]; then
        success "All required packages are already installed"
        return 0
    fi
    
    info "Need to install: $_missing_packages"
    
    if [ "$_pkg_manager" = "yum" ]; then
        yum install -y $_missing_packages
    else
        dnf install -y $_missing_packages
    fi
}

# Function to check and install packages for zypper
install_zypper_packages() {
    _packages="$*"
    _missing_packages=""
    
    # Check which packages are missing
    for pkg in $_packages; do
        if ! command_exists "$pkg"; then
            _missing_packages="$_missing_packages $pkg"
        fi
    done
    
    # Trim leading space
    _missing_packages=$(echo "$_missing_packages" | sed 's/^ //')
    
    if [ -z "$_missing_packages" ]; then
        success "All required packages are already installed"
        return 0
    fi
    
    info "Need to install: $_missing_packages"
    zypper install -y $_missing_packages
}

# Function to check and install packages for pacman
install_pacman_packages() {
    _packages="$*"
    _missing_packages=""
    
    # Check which packages are missing
    for pkg in $_packages; do
        if ! command_exists "$pkg"; then
            _missing_packages="$_missing_packages $pkg"
        fi
    done
    
    # Trim leading space
    _missing_packages=$(echo "$_missing_packages" | sed 's/^ //')
    
    if [ -z "$_missing_packages" ]; then
        success "All required packages are already installed"
        return 0
    fi
    
    info "Need to install: $_missing_packages"
    pacman -S --noconfirm $_missing_packages
}

# Function to check and install packages for apk
install_apk_packages() {
    _packages="$*"
    _missing_packages=""
    
    # Check which packages are missing
    for pkg in $_packages; do
        if ! command_exists "$pkg"; then
            _missing_packages="$_missing_packages $pkg"
        fi
    done
    
    # Trim leading space
    _missing_packages=$(echo "$_missing_packages" | sed 's/^ //')
    
    if [ -z "$_missing_packages" ]; then
        success "All required packages are already installed"
        return 0
    fi
    
    info "Need to install: $_missing_packages"
    
    # Update package index before installation
    info "Updating package index..."
    apk update -q || true
    
    # Build apk command
    _apk_cmd="apk add --no-cache $_missing_packages"
    
    # Try to install packages
    if eval "$_apk_cmd" 2>&1; then
        success "Packages installed successfully"
        return 0
    else
        warning "Package installation encountered issues, checking if required tools are available..."
        
        # Verify critical dependencies are actually available
        _all_ok=true
        for pkg in $_packages; do
            if ! command_exists "$pkg"; then
                if [ "$FORCE_INSTALL" = "true" ]; then
                    error "Critical dependency '$pkg' is not available even with --force. Please install manually."
                else
                    error "Critical dependency '$pkg' is not available. Try again with --force flag or install manually: apk add $pkg"
                fi
                _all_ok=false
            fi
        done
        
        if $_all_ok; then
            success "All required tools are available despite installation warnings"
            return 0
        else
            return 1
        fi
    fi
}

# Detect package manager and install curl (required to download agent binary)
if command -v apt-get >/dev/null 2>&1; then
    # Debian/Ubuntu
    info "Detected apt-get (Debian/Ubuntu)"
    echo ""
    
    # Check for broken packages
    if dpkg -l | grep -q "^iH\|^iF" 2>/dev/null; then
        if [ "$FORCE_INSTALL" = "true" ]; then
            warning "Detected broken packages on system - force mode will work around them"
        else
            warning "Broken packages detected on system"
            warning "If installation fails, retry with: curl -s {URL}/api/v1/hosts/install --force -H ..."
        fi
    fi
    
    info "Updating package lists..."
    apt-get update || true
    echo ""
    info "Installing curl..."
    install_apt_packages curl
elif command -v yum >/dev/null 2>&1; then
    # CentOS/RHEL 7
    info "Detected yum (CentOS/RHEL 7)"
    echo ""
    info "Installing curl..."
    install_yum_dnf_packages yum curl
elif command -v dnf >/dev/null 2>&1; then
    # CentOS/RHEL 8+/Fedora
    info "Detected dnf (CentOS/RHEL 8+/Fedora)"
    echo ""
    info "Installing curl..."
    install_yum_dnf_packages dnf curl
elif command -v zypper >/dev/null 2>&1; then
    # openSUSE
    info "Detected zypper (openSUSE)"
    echo ""
    info "Installing curl..."
    install_zypper_packages curl
elif command -v pacman >/dev/null 2>&1; then
    # Arch Linux
    info "Detected pacman (Arch Linux)"
    echo ""
    info "Installing curl..."
    install_pacman_packages curl
    # checkupdates (pacman-contrib, plus fakeroot at runtime) gives fresher
    # update data than the agent's pacman -Qu fallback. Matched on command name
    # rather than package name, so install_pacman_packages is not used here.
    # Best-effort: a stale keyring or unreachable mirror must not fail the
    # install, because the agent works without these.
    if ! command_exists checkupdates || ! command_exists fakeroot; then
        info "Installing pacman-contrib and fakeroot (optional, improves update detection)..."
        if ! pacman -S --noconfirm --needed pacman-contrib fakeroot; then
            warning "Could not install pacman-contrib/fakeroot; the agent will fall back to pacman -Qu"
        fi
    fi
elif command -v apk >/dev/null 2>&1; then
    # Alpine Linux
    info "Detected apk (Alpine Linux)"
    echo ""
    info "Installing curl..."
    install_apk_packages curl
elif [ "$(uname -s 2>/dev/null)" = "FreeBSD" ] || [ "$PATCHMON_OS" = "freebsd" ]; then
    # FreeBSD/pfSense: only curl is required. Skip pkg if curl already present
    # (on pfSense, pkg repos may be unconfigured and "pkg install curl" can fail with "no match")
    info "Detected FreeBSD (pkg)"
    echo ""
    if ! command -v curl >/dev/null 2>&1; then
        info "Ensuring curl is installed..."
        if command -v pkg >/dev/null 2>&1; then
            pkg install -y curl >/dev/null 2>&1 || true
        fi
        if ! command -v curl >/dev/null 2>&1; then
            warning "curl not found. On FreeBSD: pkg install curl"
            warning "On pfSense: install curl from System > Package Manager, or enable FreeBSD pkg repos."
        fi
    fi
else
    warning "Could not detect package manager. Please ensure 'curl' is installed manually."
fi

echo ""
success "Dependencies installation completed"
echo ""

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

# Five seconds in a row: a failing service is active for a moment at each restart, and the agent restarts itself once when it gets Docker access.
wait_for_agent_service() {
    info "Checking that the PatchMon Agent service keeps running..."
    _wf_ok=0
    _wf_left=60
    while [ "$_wf_left" -gt 0 ]; do
        sleep 1
        _wf_left=$((_wf_left - 1))
        if agent_service_running "$1"; then
            _wf_ok=$((_wf_ok + 1))
            if [ "$_wf_ok" -ge 5 ]; then
                return 0
            fi
        else
            _wf_ok=0
        fi
    done
    return 1
}

agent_service_failed() {
    warning "The PatchMon Agent service does not keep running. Its last log lines:"
    if [ "$1" = "systemd" ]; then
        journalctl -u patchmon-agent.service -n 15 --no-pager 2>/dev/null | sed 's/^/   /'
        _sf_how="systemctl status patchmon-agent"
    else
        tail -n 15 /etc/patchmon/logs/patchmon-agent.log 2>/dev/null | sed 's/^/   /'
        _sf_how="rc-service patchmon-agent status"
    fi
    error "The agent is installed, but its service does not run, so this host is not monitored. Fix the cause shown above (see also: $_sf_how) and run the installer again. To run the agent as root instead, run the installer with PATCHMON_RUN_AS_ROOT=1."
}

# Succeeds only when the entry is there afterwards. A crontab that cannot be read is not replaced.
add_crontab_entry() {
    _ct_line="@reboot /usr/local/bin/patchmon-agent serve >/dev/null 2>&1"
    if ! _ct_old=$(crontab -l 2>/dev/null); then
        if ! LC_ALL=C crontab -l 2>&1 | grep -qiE 'no f?crontab|no such file'; then
            return 1
        fi
        _ct_old=""
    fi
    { [ -z "$_ct_old" ] || printf '%s\n' "$_ct_old"; printf '%s\n' "$_ct_line"; } | crontab - 2>/dev/null || return 1
    crontab -l 2>/dev/null | grep -qxF "$_ct_line"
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

installed_for_this_server() {
    if [ -L /etc/patchmon/config.yml ]; then
        return 0
    fi
    _if_server=$(sed -n 's/^patchmon_server:[[:space:]]*//p' /etc/patchmon/config.yml | head -n 1 | tr -d "\"' \r")
    [ -z "$_if_server" ] || [ "${_if_server%/}" = "${PATCHMON_URL%/}" ]
}

# A host whose agent already runs as patchmon keeps that unless PATCHMON_RUN_AS_ROOT=1 is given
PRIVSEP_HOST=0
if [ -f /etc/patchmon/.privsep ] && [ ! -L /etc/patchmon/.privsep ] && [ "${PATCHMON_RUN_AS_ROOT:-0}" != "1" ]; then
    PRIVSEP_HOST=1
fi

# Step 1: Handle existing configuration directory
info "Setting up configuration directory..."

# Check if configuration directory already exists
if [ -d "/etc/patchmon" ]; then
    warning "Configuration directory already exists at /etc/patchmon"
    warning "Preserving existing configuration files"
    
    # List existing files for user awareness
    info "Existing files in /etc/patchmon:"
    ls -la /etc/patchmon/ 2>/dev/null | grep -v "^total" | while read -r line; do
        echo "   $line"
    done
else
    info "Creating new configuration directory..."
    mkdir -p /etc/patchmon
fi

# Check if agent is already configured and working (before we overwrite anything)
info "Checking if agent is already configured..."

if [ -f /etc/patchmon/config.yml ] && [ -f /etc/patchmon/credentials.yml ]; then
    if [ -f /usr/local/bin/patchmon-agent ]; then
        info "Found existing agent configuration"
        info "Testing existing configuration with ping..."
        
        if /usr/local/bin/patchmon-agent ping >/dev/null 2>&1; then
            success "Agent is already configured and ping successful"
            if root_conversion_requested /etc/patchmon; then
                info "PATCHMON_RUN_AS_ROOT=1 on a host whose agent runs as patchmon: reinstalling to run it as root"
                echo ""
            elif installed_for_this_server && installed_service_stopped; then
                warning "The PatchMon Agent service is not running: reinstalling"
                echo ""
            else
                info "Existing configuration is working - skipping installation"
                info ""
                info "If you want to reinstall, remove the configuration files first:"
                info "  sudo rm -f /etc/patchmon/config.yml /etc/patchmon/credentials.yml"
                echo ""
                exit 0
            fi
        else
            warning "Agent configuration exists but ping failed"
            warning "Will move existing configuration and reinstall"
            echo ""
        fi
    else
        warning "Configuration files exist but agent binary is missing"
        warning "Will move existing configuration and reinstall"
        echo ""
    fi
else
    success "Agent not yet configured - proceeding with installation"
    echo ""
fi

# Step 2: Create configuration files
info "Creating configuration files..."

# Check if config file already exists
if [ -f "/etc/patchmon/config.yml" ]; then
    warning "Config file already exists at /etc/patchmon/config.yml"
    warning "Moving existing file out of the way for fresh installation"
    
    # Clean up old config backups (keep only last 3)
    prune_backups /etc/patchmon 'config.yml.backup.*'
    
    # Move existing file out of the way
    move_aside /etc/patchmon/config.yml "config.yml.backup.$(date +%Y%m%d_%H%M%S)" || error "Could not move the existing config.yml aside"
    info "Moved existing config to: /etc/patchmon/config.yml.backup.$(date +%Y%m%d_%H%M%S)"
fi

# Check if credentials file already exists
if [ -f "/etc/patchmon/credentials.yml" ]; then
    warning "Credentials file already exists at /etc/patchmon/credentials.yml"
    warning "Moving existing file out of the way for fresh installation"
    
    # Clean up old credential backups (keep only last 3)
    prune_backups /etc/patchmon 'credentials.yml.backup.*'
    
    # Move existing file out of the way
    move_aside /etc/patchmon/credentials.yml "credentials.yml.backup.$(date +%Y%m%d_%H%M%S)" || error "Could not move the existing credentials.yml aside"
    info "Moved existing credentials to: /etc/patchmon/credentials.yml.backup.$(date +%Y%m%d_%H%M%S)"
fi

# Clean up old credentials file if it exists (from previous installations)
if [ -f "/etc/patchmon/credentials" ]; then
    warning "Found old credentials file, removing it..."
    rm -f /etc/patchmon/credentials
    info "Removed old credentials file"
fi

HOST_ID_LINE=""
case "${PATCHMON_HOST_ID:-}" in
    ""|*[!A-Za-z0-9-]*) ;;
    *) HOST_ID_LINE="host_id: \"$PATCHMON_HOST_ID\"" ;;
esac

# Moves into the directory, so a link or directory planted at $1 is replaced or refused, never followed.
install_file() {
    refuse_symlink "$1"
    if [ -d "$1" ]; then
        error "$1 is a directory; refusing to replace it. Remove it and run the installer again."
    fi
    _tmp=$(mktemp -d "/etc/patchmon/.install.$$.XXXXXX") || error "Cannot create a temporary directory in /etc/patchmon"
    cat > "$_tmp/${1##*/}"
    chown 0:0 "$_tmp/${1##*/}"
    chmod "$2" "$_tmp/${1##*/}"
    if ! mv -f -- "$_tmp/${1##*/}" "${1%/*}/"; then
        rm -f -- "$_tmp/${1##*/}"
        rmdir -- "$_tmp" 2>/dev/null || true
        error "Could not replace $1. Remove it and run the installer again."
    fi
    rmdir -- "$_tmp"
}

# Create main config file
install_file /etc/patchmon/config.yml 600 << EOF
# PatchMon Agent Configuration
# Generated on $(date)
${HOST_ID_LINE}
patchmon_server: "$PATCHMON_URL"
api_version: "v1"
credentials_file: "/etc/patchmon/credentials.yml"
log_file: "/etc/patchmon/logs/patchmon-agent.log"
log_level: "info"
skip_ssl_verify: ${SKIP_SSL_VERIFY:-false}
package_cache_refresh_mode: "always"
package_cache_refresh_max_age: 60
integrations:
  docker: false
  compliance:
    enabled: false
    openscap_enabled: true
    docker_bench_enabled: false
  ssh-proxy-enabled: false
EOF

# Create credentials file
install_file /etc/patchmon/credentials.yml 600 << EOF
# PatchMon API Credentials
# Generated on $(date)
api_id: "$API_ID"
api_key: "$API_KEY"
EOF


# Step 3: Download the PatchMon agent binary using API credentials
info "Downloading PatchMon agent binary..."

# Determine the binary filename based on platform and architecture
BINARY_NAME="patchmon-agent-${PATCHMON_OS}-${ARCHITECTURE}"

# Some minimal installations do not have /usr/local/bin yet.
mkdir -p /usr/local/bin || error "Cannot create /usr/local/bin for the PatchMon agent"

# Check if agent binary already exists
AGENT_BACKUP=""
if [ -f "/usr/local/bin/patchmon-agent" ]; then
    warning "Agent binary already exists at /usr/local/bin/patchmon-agent"
    warning "Moving existing file out of the way for fresh installation"
    
    # Clean up old agent backups (keep only last 3)
    prune_backups /usr/local/bin 'patchmon-agent.backup.*'
    
    # Move existing file out of the way
    AGENT_BACKUP="/usr/local/bin/patchmon-agent.backup.$(date +%Y%m%d_%H%M%S)"
    mv /usr/local/bin/patchmon-agent "$AGENT_BACKUP"
    info "Moved existing agent to: $AGENT_BACKUP"
fi

# Clean up old shell script if it exists (from previous installations)
if [ -f "/usr/local/bin/patchmon-agent.sh" ]; then
    warning "Found old shell script agent, removing it..."
    rm -f /usr/local/bin/patchmon-agent.sh
    info "Removed old shell script agent"
fi

# Headers go to curl as a config file on stdin, so keys never show in ps. Not -H @-: curl before 7.55 (RHEL 7) sends that text as is.
curl_headers() {
    while [ $# -gt 1 ]; do
        printf 'header = "%s: %s"\n' "$1" "$(printf '%s' "$2" | sed 's/[\\"]/\\&/g')"
        shift 2
    done
}

download_agent_binary() {
    _dl="/usr/local/bin/.patchmon-agent.download.$$"
    rm -f "$_dl"
    if ! curl_headers X-API-ID "$API_ID" X-API-KEY "$API_KEY" | curl $CURL_FLAGS -fS -K - \
        "$PATCHMON_URL/api/v1/hosts/agent/download?arch=$ARCHITECTURE&os=$PATCHMON_OS&force=binary" \
        -o "$_dl"; then
        rm -f "$_dl"
        return 1
    fi
    if [ ! -s "$_dl" ]; then
        warning "Downloaded agent binary is empty"
        rm -f "$_dl"
        return 1
    fi
    chmod 755 "$_dl"
    if ! "$_dl" --version >/dev/null 2>&1; then
        warning "Downloaded file is not a working agent binary for $PATCHMON_OS/$ARCHITECTURE"
        rm -f "$_dl"
        return 1
    fi
    mv -f "$_dl" /usr/local/bin/patchmon-agent
}

if ! download_agent_binary; then
    if [ -n "$AGENT_BACKUP" ] && [ -f "$AGENT_BACKUP" ]; then
        mv -f "$AGENT_BACKUP" /usr/local/bin/patchmon-agent
        warning "Previous agent binary restored from backup"
    fi
    error "Failed to download the agent binary from $PATCHMON_URL. Check the server URL, credentials and network, then re-run the installation script."
fi

# Get the agent version from the binary
AGENT_VERSION=$(/usr/local/bin/patchmon-agent --version 2>/dev/null | awk '{print $NF}')
[ -n "$AGENT_VERSION" ] || AGENT_VERSION="Unknown"
info "Agent version: $AGENT_VERSION"

# Handle existing log files and create log directory
info "Setting up log directory..."

# Create log directory if it doesn't exist
mkdir -p /etc/patchmon/logs

# Handle existing log files; under privilege separation the agent owns the log directory, so root leaves it alone
if [ -f "/etc/patchmon/logs/patchmon-agent.log" ] && owned_entry d /etc/patchmon/logs; then
    warning "Existing log file found at /etc/patchmon/logs/patchmon-agent.log"
    warning "Rotating log file for fresh start"
    
    # Rotate the log file
    move_aside /etc/patchmon/logs/patchmon-agent.log "patchmon-agent.log.old.$(date +%Y%m%d_%H%M%S)" || warning "Could not rotate the existing log file"
    info "Log file rotated to: /etc/patchmon/logs/patchmon-agent.log.old.$(date +%Y%m%d_%H%M%S)"
fi

# Step 4: Test the configuration
info "Testing API credentials and connectivity..."
if /usr/local/bin/patchmon-agent ping; then
    success "TEST: API credentials are valid and server is reachable"
else
    error "Failed to validate API credentials or reach server"
fi


write_run_as_root_policy() {
    _policy=/etc/patchmon/policy.yaml
    require_owned_policy
    _pdir=$(mktemp -d "/etc/patchmon/.policy.$$.XXXXXX") || error "Cannot create a temporary directory in /etc/patchmon"
    _ptmp="$_pdir/policy.yaml"
    if owned_policy "$_policy" && grep -q '^run_as_root:' "$_policy"; then
        sed 's/^run_as_root:.*/run_as_root: true/' "$_policy" > "$_ptmp"
    elif owned_policy "$_policy"; then
        cat "$_policy" > "$_ptmp"
        printf '\nrun_as_root: true\n' >> "$_ptmp"
    else
        printf '%s' "$DEFAULT_ROOT_POLICY" > "$_ptmp"
    fi
    chown 0:0 "$_ptmp"
    chmod 644 "$_ptmp"
    if ! mv -f -- "$_ptmp" /etc/patchmon/; then
        rm -f -- "$_ptmp"
        rmdir -- "$_pdir" 2>/dev/null || true
        error "Could not replace $_policy. Remove it and run the installer again."
    fi
    rmdir -- "$_pdir"
}

# Copies $1 to a fresh root-owned inode in the same directory, so no descriptor opened on the old one can write to it.
fresh_root_copy() {
    _fr_tmp=$(mktemp -d "${1%/*}/.install.$$.XXXXXX") || return 1
    _fr_new="$_fr_tmp/${1##*/}"
    if (umask 077 && cp -- "$1" "$_fr_new") && chown 0:0 "$_fr_new" && chmod "${2:-600}" "$_fr_new" && mv -f -- "$_fr_new" "${1%/*}/"; then
        rmdir -- "$_fr_tmp"
        return 0
    fi
    rm -f -- "$_fr_new"
    rmdir -- "$_fr_tmp" 2>/dev/null || true
    return 1
}

# The root agent must never start on a file the agent user could still write, so a file that cannot be copied goes.
drop_unhandable() {
    case $1 in
        /etc/patchmon/config.yml|/etc/patchmon/credentials.yml)
            if ! { chown -h 0:0 "$1" 2>/dev/null && chmod 600 "$1" 2>/dev/null; }; then
                rm -f -- "$1"
            fi
            error "Could not replace $1 with a root-owned copy (is the disk full?). Free some space and run the installer again."
            ;;
    esac
    if rm -f -- "$1"; then
        warning "Removed $1 because a root-owned copy of it could not be made."
    elif chown -h 0:0 "$1" && chmod go-rwx "$1"; then
        warning "Could not copy or remove $1, so it was handed to root in place; check it."
    else
        warning "Could not copy, remove or hand $1 to root; remove it by hand."
    fi
}

# Locks each directory to root before reading it, so nothing in it can be swapped, then keeps only directories and fresh copies of singly linked files.
reown_root() {
    _ro_ls=$(ls -ldn -- "$1" 2>/dev/null) || return 0
    case $(printf '%s\n' "$_ro_ls" | awk 'NR == 1 { print substr($1, 1, 1) }') in d) ;; *) return 0 ;; esac
    chown -h 0:0 "$1" || return 0
    chmod go-w "$1" || return 0
    for _ro in "$1"/* "$1"/.[!.]* "$1"/..?*; do
        _ro_ls=$(ls -ldn -- "$_ro" 2>/dev/null) || continue
        case $(printf '%s\n' "$_ro_ls" | awk 'NR == 1 { print substr($1, 1, 1), $2, substr($1, 4, 1) }') in
            "- 1 "*)
                case $_ro_ls in ???[xs]*) _ro_perm=700 ;; *) _ro_perm=600 ;; esac
                fresh_root_copy "$_ro" "$_ro_perm" || drop_unhandable "$_ro"
                ;;
            "d "*)
                if [ "$2" -gt 0 ]; then
                    reown_root "$_ro" $(($2 - 1))
                else
                    warning "Left the owner of $_ro as it is; check it and change it by hand."
                fi
                ;;
            *)
                if rm -f -- "$_ro"; then
                    warning "Removed $_ro because it is not a regular file with a single link."
                else
                    warning "Could not remove $_ro, which is not a regular file with a single link; remove it by hand."
                fi
                ;;
        esac
    done
}

# kill -1 sent as the user itself is the only stop a process that keeps forking cannot outrun; the PID scans are a fallback.
kill_uid_processes() {
    if [ -x /usr/local/bin/patchmon-agent ] && ! /usr/local/bin/patchmon-agent kill-user-processes --uid "$1" >/dev/null 2>&1; then
        warning "Could not stop every process of uid $1 at once; stopping the ones still running one by one."
    fi
    if command -v pkill >/dev/null 2>&1; then
        pkill -KILL -U "$1" 2>/dev/null || true
    fi
    for _ku_st in /proc/[0-9]*/status; do
        if awk -v u="$1" '/^Uid:/ { if ($2 == u || $4 == u) f = 1 } END { exit !f }' "$_ku_st" 2>/dev/null; then
            _ku_pid=${_ku_st%/status}
            kill -KILL "${_ku_pid##*/}" 2>/dev/null || true
        fi
    done
}

# Only adds to a deny file that already exists: creating one would turn a root-only cron or at into one for everyone else.
deny_cron_user() {
    for _du in /etc/cron.deny /etc/at.deny; do
        owned_entry - "$_du" || continue
        if grep -qx "$1" "$_du" 2>/dev/null; then
            continue
        fi
        _du_nl=""
        if [ -s "$_du" ] && [ -n "$(tail -c 1 "$_du")" ]; then
            _du_nl='\n'
        fi
        printf '%b%s\n' "$_du_nl" "$1" >> "$_du" 2>/dev/null || warning "Could not add $1 to $_du."
    done
}

# Denies cron and at to the user before killing, so nothing it still runs can schedule itself again; the deny entries stay.
stop_patchmon_processes() {
    _kp_uid=$(id -u patchmon 2>/dev/null) || _kp_uid=""
    for _kp_ref in /var/lib/patchmon /etc/patchmon/logs; do
        case $_kp_uid in ""|0|*[!0-9]*) ;; *) break ;; esac
        _kp_ls=$(ls -ldn -- "$_kp_ref" 2>/dev/null) || continue
        _kp_uid=$(printf '%s\n' "$_kp_ls" | awk 'NR == 1 { print $3 }')
        case $_kp_uid in ""|0|*[!0-9]*) continue ;; esac
        if command -v getent >/dev/null 2>&1; then
            _kp_name=$(getent passwd "$_kp_uid" 2>/dev/null | cut -d: -f1) || _kp_name=""
        else
            _kp_name=$(awk -F: -v u="$_kp_uid" '$3 == u { print $1; exit }' /etc/passwd 2>/dev/null) || _kp_name=""
        fi
        case $_kp_name in ""|patchmon) ;; *) _kp_uid="" ;; esac
    done
    case $_kp_uid in ""|0|*[!0-9]*) return 0 ;; esac
    if id patchmon >/dev/null 2>&1; then
        deny_cron_user patchmon
        if command -v usermod >/dev/null 2>&1; then
            usermod -L -e 1 patchmon >/dev/null 2>&1 || true
        elif command -v passwd >/dev/null 2>&1; then
            passwd -l patchmon >/dev/null 2>&1 || true
            warning "usermod is not available, so the patchmon account was locked but not expired."
        fi
    fi
    kill_uid_processes "$_kp_uid"
    if id patchmon >/dev/null 2>&1 && command -v crontab >/dev/null 2>&1; then
        crontab -r -u patchmon >/dev/null 2>&1 || true
    fi
    rm -f -- /var/spool/cron/crontabs/patchmon /var/spool/cron/patchmon /var/spool/cron/tabs/patchmon
    if command -v atq >/dev/null 2>&1 && command -v atrm >/dev/null 2>&1; then
        atq 2>/dev/null | while read -r _kp_job _kp_rest; do
            case $_kp_rest in *" patchmon") atrm "$_kp_job" 2>/dev/null || true ;; esac
        done
    fi
    kill_uid_processes "$_kp_uid"
}

revert_privsep() {
    info "Returning this host to an agent that runs as root..."
    if [ "$1" = "systemd" ]; then
        systemctl disable --now patchmon-helper.socket >/dev/null 2>&1 || true
        systemctl disable --now patchmon-helper.service >/dev/null 2>&1 || true
    elif [ "$1" = "openrc" ] && [ -f /etc/init.d/patchmon-helper ]; then
        rc-service patchmon-helper stop >/dev/null 2>&1 || true
        rc-update del patchmon-helper default >/dev/null 2>&1 || true
    fi
    if [ -d /etc/patchmon ] && [ ! -L /etc/patchmon ]; then
        chmod 0755 /etc/patchmon
    fi
    stop_patchmon_processes
    reown_root /etc/patchmon 2
    reown_root /var/lib/patchmon 2
    reown_root /var/cache/patchmon 1
    rm -f /etc/patchmon/.privsep
}

start_existing_service() {
    if [ "$1" = "systemd" ]; then
        systemctl daemon-reload || true
        systemctl enable patchmon-agent.service || true
        systemctl start patchmon-agent.service || true
    else
        rc-update add patchmon-agent default || true
        rc-service patchmon-agent start || true
    fi
}

AGENT_USER="root"
harden_agent() {
    if [ "${PATCHMON_RUN_AS_ROOT:-0}" = "1" ]; then
        write_run_as_root_policy
        if [ -f /etc/patchmon/.privsep ] && [ ! -L /etc/patchmon/.privsep ]; then
            revert_privsep "$1"
        fi
        info "PATCHMON_RUN_AS_ROOT=1: the agent will run as root"
        return 0
    fi
    info "Setting up the patchmon user and the privileged helper..."
    if /usr/local/bin/patchmon-agent harden --no-restart; then
        if grep -q '^User=patchmon' /etc/systemd/system/patchmon-agent.service 2>/dev/null ||
            grep -q '^command_user="patchmon' /etc/init.d/patchmon-agent 2>/dev/null; then
            AGENT_USER="patchmon"
        fi
    elif [ "$PRIVSEP_HOST" = "1" ]; then
        warning "Privilege separation could not be re-applied (see the harden output above). The agent service still runs as patchmon; it was not switched to root."
        if chown -h patchmon:patchmon /etc/patchmon/config.yml /etc/patchmon/credentials.yml &&
            chmod 600 /etc/patchmon/config.yml /etc/patchmon/credentials.yml; then
            start_existing_service "$1"
            error "The agent service was started again as patchmon with the newly written configuration. Fix the problem harden reported, then run the installer again."
        fi
        error "The new config.yml and credentials.yml could not be handed to the patchmon user, so the agent service was left stopped. Fix the problem harden reported, then run the installer again."
    else
        warning "Privilege separation failed (see the harden output above), so the agent will run as root."
    fi
}

# Step 5: Setup service for WebSocket connection
# Note: The service will automatically send an initial report on startup (see serve.go)
# Detect init system and create appropriate service
# /run/systemd/system exists only when systemd is the running init. The
# systemctl binary alone is also present when systemd is merely installed.
if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
    # Systemd is available
    info "Setting up systemd service..."
    
    # Stop and disable existing service if it exists
    if systemctl is-active --quiet patchmon-agent.service 2>/dev/null; then
        warning "Stopping existing PatchMon agent service..."
        systemctl stop patchmon-agent.service
    fi
    
    if systemctl is-enabled --quiet patchmon-agent.service 2>/dev/null; then
        warning "Disabling existing PatchMon agent service..."
        systemctl disable patchmon-agent.service
    fi
    
    # Create systemd service file
    if [ "$PRIVSEP_HOST" = "1" ] && [ -f /etc/systemd/system/patchmon-agent.service ]; then
        info "Keeping the existing service definition: this host runs the agent as patchmon"
    else
    cat > /etc/systemd/system/patchmon-agent.service << EOF
[Unit]
Description=PatchMon Agent Service
After=network.target
Wants=network.target

[Service]
Type=simple
User=root
ExecStart=/usr/local/bin/patchmon-agent serve
Restart=always
RestartSec=10
RestartPreventExitStatus=78
WorkingDirectory=/etc/patchmon

# Logging
StandardOutput=journal
StandardError=journal
SyslogIdentifier=patchmon-agent

[Install]
WantedBy=multi-user.target
EOF
    fi

    harden_agent systemd
    apply_policy_env
    
    # Clean up old crontab entries if they exist (from previous installations)
    if crontab -l 2>/dev/null | grep -q "patchmon-agent"; then
        warning "Found old crontab entries, removing them..."
        crontab -l 2>/dev/null | grep -v "patchmon-agent" | crontab -
        info "Removed old crontab entries"
    fi
    
    # Reload systemd and enable/start the service
    systemctl daemon-reload
    systemctl enable patchmon-agent.service
    systemctl start patchmon-agent.service || true

    if wait_for_agent_service systemd; then
        success "PatchMon Agent service started successfully"
        info "WebSocket connection established"
    else
        agent_service_failed systemd
    fi
    
    SERVICE_TYPE="systemd"
elif [ -d /etc/init.d ] && command -v rc-service >/dev/null 2>&1; then
    # OpenRC is available (Alpine Linux)
    info "Setting up OpenRC service..."
    
    # Stop and disable existing service if it exists
    if rc-service patchmon-agent status >/dev/null 2>&1; then
        warning "Stopping existing PatchMon agent service..."
        rc-service patchmon-agent stop
    fi
    
    if rc-update show default 2>/dev/null | grep -q "patchmon-agent"; then
        warning "Disabling existing PatchMon agent service..."
        rc-update del patchmon-agent default
    fi
    
    # Create OpenRC service file
    # Use supervise-daemon for automatic restart on crash/exit (available in OpenRC 0.35+, Alpine 3.9+)
    # This is critical for auto-updates: the agent exits after replacing its binary,
    # and supervise-daemon automatically restarts it with the new binary.
    if [ "$PRIVSEP_HOST" = "1" ] && [ -f /etc/init.d/patchmon-agent ]; then
        info "Keeping the existing service definition: this host runs the agent as patchmon"
    else
    cat > /etc/init.d/patchmon-agent << 'EOF'
#!/sbin/openrc-run

name="patchmon-agent"
description="PatchMon Agent Service"
command="/usr/local/bin/patchmon-agent"
command_args="serve"
command_user="root"
pidfile="/var/run/patchmon-agent.pid"
supervisor=supervise-daemon
supervise_daemon_args="--chdir /etc/patchmon"
respawn_delay=10
respawn_max=5
respawn_period=60

depend() {
    need net
    after net
}
EOF
    fi
    
    chmod +x /etc/init.d/patchmon-agent

    harden_agent openrc
    apply_policy_env
    
    # Clean up old crontab entries if they exist (from previous installations)
    if crontab -l 2>/dev/null | grep -q "patchmon-agent"; then
        warning "Found old crontab entries, removing them..."
        crontab -l 2>/dev/null | grep -v "patchmon-agent" | crontab -
        info "Removed old crontab entries"
    fi
    
    # Enable and start the service
    rc-update add patchmon-agent default
    rc-service patchmon-agent start || true

    if wait_for_agent_service openrc; then
        success "PatchMon Agent service started successfully"
        info "WebSocket connection established"
    else
        agent_service_failed openrc
    fi
    
    SERVICE_TYPE="openrc"
elif [ "$(uname -s 2>/dev/null)" = "FreeBSD" ] || [ "$PATCHMON_OS" = "freebsd" ]; then
    # FreeBSD: use rc.d
    info "Setting up FreeBSD rc.d service..."
    RCD_SCRIPT="/usr/local/etc/rc.d/patchmon_agent"
    mkdir -p /usr/local/etc/rc.d
    cat > "$RCD_SCRIPT" << 'EOF'
#!/bin/sh
# PROVIDE: patchmon_agent
# REQUIRE: NETWORK
# KEYWORD: nojail

. /etc/rc.subr

name="patchmon_agent"
rcvar="${name}_enable"
pidfile="/var/run/${name}.pid"

start_cmd="${name}_start"
stop_cmd="${name}_stop"
status_cmd="${name}_status"

patchmon_agent_start()
{
    echo "Starting ${name}."
    /usr/sbin/daemon -f -P ${pidfile} -r /usr/local/bin/patchmon-agent serve
}

patchmon_agent_stop()
{
    if [ -f ${pidfile} ]; then
        echo "Stopping ${name}."
        kill $(cat ${pidfile}) 2>/dev/null
        rm -f ${pidfile}
    else
        echo "${name} is not running."
    fi
}

patchmon_agent_status()
{
    if [ -f ${pidfile} ] && kill -0 $(cat ${pidfile}) 2>/dev/null; then
        echo "${name} is running as pid $(cat ${pidfile})."
    else
        echo "${name} is not running."
        return 1
    fi
}

load_rc_config $name
run_rc_command "$1"
EOF
    chmod +x "$RCD_SCRIPT"
    apply_policy_env
    if command -v service >/dev/null 2>&1; then
        service patchmon_agent enable 2>/dev/null || true
        service patchmon_agent start
        sleep 1
        if service patchmon_agent onestatus >/dev/null 2>&1; then
            success "PatchMon Agent service started successfully"
            info "WebSocket connection established"
        else
            warning "Service may have failed to start. Check: service patchmon_agent status"
        fi
    else
        echo "patchmon_agent_enable=\"YES\"" >> /etc/rc.conf.local 2>/dev/null || true
        "$RCD_SCRIPT" start
        success "PatchMon Agent service configured"
    fi
    SERVICE_TYPE="rc.d"
else
    # No init system detected, use crontab as fallback
    warning "No init system detected (systemd, OpenRC, or FreeBSD). Using crontab for service management."
    
    # Clean up old crontab entries if they exist
    if crontab -l 2>/dev/null | grep -q "patchmon-agent"; then
        warning "Found old crontab entries, removing them..."
        crontab -l 2>/dev/null | grep -v "patchmon-agent" | crontab -
        info "Removed old crontab entries"
    fi
    
    apply_policy_env

    # Add crontab entry to run the agent
    if command -v crontab >/dev/null 2>&1 && add_crontab_entry; then
        info "Added crontab entry for PatchMon agent"
        SERVICE_TYPE="crontab"
    else
        warning "Could not add a crontab entry, so the agent will not start after a reboot. Install cron and run the installer again, or start '/usr/local/bin/patchmon-agent serve' at boot another way."
        SERVICE_TYPE="none"
    fi
    
    # Start the agent manually
    /usr/local/bin/patchmon-agent serve >/dev/null 2>&1 &
    success "PatchMon Agent started in background"
    info "WebSocket connection established"
fi

# Installation complete
success "PatchMon Agent installation completed successfully!"
echo ""
printf "%b\n" "${GREEN}Installation Summary:${NC}"
echo "   • Configuration directory: /etc/patchmon"
echo "   • Agent binary installed: /usr/local/bin/patchmon-agent"
echo "   • Architecture: $ARCHITECTURE"
echo "   • Agent runs as: $AGENT_USER"
echo "   • Dependencies installed: curl"
if [ "$SERVICE_TYPE" = "systemd" ]; then
    echo "   • Systemd service configured and running"
elif [ "$SERVICE_TYPE" = "openrc" ]; then
    echo "   • OpenRC service configured and running"
elif [ "$SERVICE_TYPE" = "rc.d" ]; then
    echo "   • FreeBSD rc.d service configured and running"
elif [ "$SERVICE_TYPE" = "crontab" ]; then
    echo "   • Service configured via crontab"
else
    echo "   • Agent started, but it will not start after a reboot"
fi
echo "   • API credentials configured and tested"
echo "   • WebSocket connection established"
echo "   • Logs directory: /etc/patchmon/logs"

# Check for moved files and show them
MOVED_FILES=$(ls /etc/patchmon/credentials.yml.backup.* /etc/patchmon/config.yml.backup.* /usr/local/bin/patchmon-agent.backup.* /etc/patchmon/logs/patchmon-agent.log.old.* /usr/local/bin/patchmon-agent.sh.backup.* /etc/patchmon/credentials.backup.* 2>/dev/null || true)
if [ -n "$MOVED_FILES" ]; then
    echo ""
    printf "%b\n" "${YELLOW}Files Moved for Fresh Installation:${NC}"
    echo "$MOVED_FILES" | while read -r moved_file; do
        echo "   • $moved_file"
    done
    echo ""
    printf "%b\n" "${BLUE}Note: Old files are automatically cleaned up (keeping last 3)${NC}"
fi

echo ""
printf "%b\n" "${BLUE}Management Commands:${NC}"
echo "   • Test connection: /usr/local/bin/patchmon-agent ping"
echo "   • Manual report: /usr/local/bin/patchmon-agent report"
echo "   • Check status: /usr/local/bin/patchmon-agent diagnostics"
if [ "$SERVICE_TYPE" = "systemd" ]; then
    echo "   • Service status: systemctl status patchmon-agent"
    echo "   • Service logs: journalctl -u patchmon-agent -f"
    echo "   • Restart service: systemctl restart patchmon-agent"
elif [ "$SERVICE_TYPE" = "openrc" ]; then
    echo "   • Service status: rc-service patchmon-agent status"
    echo "   • Service logs: tail -f /etc/patchmon/logs/patchmon-agent.log"
    echo "   • Restart service: rc-service patchmon-agent restart"
elif [ "$SERVICE_TYPE" = "rc.d" ]; then
    echo "   • Service status: service patchmon_agent status"
    echo "   • Service logs: tail -f /etc/patchmon/logs/patchmon-agent.log"
    echo "   • Restart service: service patchmon_agent restart"
else
    echo "   • Service logs: tail -f /etc/patchmon/logs/patchmon-agent.log"
    echo "   • Restart service: pkill -f 'patchmon-agent serve' && /usr/local/bin/patchmon-agent serve &"
fi
echo ""
success "Your system is now being monitored by PatchMon!"
