package mscp

import "strings"

// EffectiveCheck reads a setting's live state directly, for rules whose
// strict mSCP check only passes when a configuration profile enforces it.
// An empty Expected means the rule's own expected value applies.
type EffectiveCheck struct {
	Script   string
	Expected string
	PerUser  bool
}

// NotEnforcedFinding is the finding text for a rule that is on but not
// enforced by a configuration profile.
const NotEnforcedFinding = "On, but not enforced by a configuration profile"

const asUserFunc = `asuser() { if [[ $EUID -eq 0 ]]; then /usr/bin/sudo -n -u "$CURRENT_USER" "$@"; else "$@"; fi; }
`

func boolScript(test string) string {
	return "if " + test + "; then echo true; else echo false; fi"
}

func plistKeyIs(file, key, want string) string {
	return boolScript(`[[ "$(/usr/bin/defaults read ` + file + ` ` + key + ` 2>/dev/null)" == "` + want + `" ]]`)
}

const screenLockStatus = `s="$(asuser /usr/sbin/sysadminctl -screenLock status 2>&1)"
`

var effectiveChecks = map[string]EffectiveCheck{
	"os_gatekeeper_enable": {
		Script:   boolScript(`/usr/sbin/spctl --status 2>/dev/null | /usr/bin/grep -q "assessments enabled"`),
		Expected: "true",
	},
	"system_settings_firewall_enable": {
		Script:   boolScript(`/usr/libexec/ApplicationFirewall/socketfilterfw --getglobalstate 2>/dev/null | /usr/bin/grep -qE "State = [12]"`),
		Expected: "true",
	},
	"system_settings_firewall_stealth_mode_enable": {
		Script:   boolScript(`/usr/libexec/ApplicationFirewall/socketfilterfw --getstealthmode 2>/dev/null | /usr/bin/grep -qiE "stealth mode (is )?(on|enabled)"`),
		Expected: "true",
	},
	"system_settings_filevault_enforce": {
		Script:   `/usr/bin/fdesetup status 2>/dev/null | /usr/bin/grep -c "FileVault is On."`,
		Expected: "1",
	},
	"system_settings_guest_account_disable": {
		Script:   boolScript(`[[ "$(/usr/bin/defaults read /Library/Preferences/com.apple.loginwindow GuestEnabled 2>/dev/null || echo 0)" == "0" ]]`),
		Expected: "true",
	},
	"system_settings_automatic_login_disable": {
		Script:   boolScript(`! /usr/bin/defaults read /Library/Preferences/com.apple.loginwindow autoLoginUser >/dev/null 2>&1`),
		Expected: "true",
	},
	"system_settings_internet_sharing_disable": {
		Script:   boolScript(`[[ "$(/usr/libexec/PlistBuddy -c "Print :NAT:Enabled" /Library/Preferences/SystemConfiguration/com.apple.nat.plist 2>/dev/null)" != "1" ]]`),
		Expected: "true",
	},
	"system_settings_software_update_download_enforce": {
		Script:   plistKeyIs("/Library/Preferences/com.apple.SoftwareUpdate", "AutomaticDownload", "1"),
		Expected: "true",
	},
	"system_settings_install_macos_updates_enforce": {
		Script:   plistKeyIs("/Library/Preferences/com.apple.SoftwareUpdate", "AutomaticallyInstallMacOSUpdates", "1"),
		Expected: "true",
	},
	"system_settings_critical_update_install_enforce": {
		Script:   plistKeyIs("/Library/Preferences/com.apple.SoftwareUpdate", "CriticalUpdateInstall", "1"),
		Expected: "true",
	},
	"os_config_data_install_enforce": {
		Script:   plistKeyIs("/Library/Preferences/com.apple.SoftwareUpdate", "ConfigDataInstall", "1"),
		Expected: "true",
	},
	"os_software_update_app_update_enforce": {
		Script: boolScript(`[[ "$(/usr/bin/defaults read /Library/Preferences/com.apple.SoftwareUpdate AutomaticallyInstallAppUpdates 2>/dev/null)" == "1" ]] || ` +
			`[[ "$(/usr/bin/defaults read /Library/Preferences/com.apple.commerce AutoUpdate 2>/dev/null)" == "1" ]]`),
		Expected: "true",
	},
	"system_settings_time_server_enforce": {
		Script:   boolScript(`/usr/sbin/systemsetup -getusingnetworktime 2>/dev/null | /usr/bin/grep -q "Network Time: On"`),
		Expected: "true",
	},
	"system_settings_diagnostics_reports_disable": {
		Script:   plistKeyIs(`"/Library/Application Support/CrashReporter/DiagnosticMessagesHistory.plist"`, "AutoSubmit", "0"),
		Expected: "true",
	},
	"system_settings_screensaver_password_enforce": {
		Script:   asUserFunc + screenLockStatus + boolScript(`[[ "$s" == *"screenLock delay is"* ]]`),
		Expected: "true",
		PerUser:  true,
	},
	"system_settings_screensaver_ask_for_password_delay_enforce": {
		Script: asUserFunc + screenLockStatus + `d="$(echo "$s" | /usr/bin/sed -nE 's/.*screenLock delay is ([0-9]+) seconds.*/\1/p')"
` + boolScript(`[[ "$s" == *"screenLock delay is immediate"* ]] || { [[ -n "$d" ]] && (( d <= $ODV )); }`),
		Expected: "true",
		PerUser:  true,
	},
	"system_settings_screensaver_timeout_enforce": {
		Script: asUserFunc + `t="$(asuser /usr/bin/defaults -currentHost read com.apple.screensaver idleTime 2>/dev/null)"
` + boolScript(`[[ "$t" == <-> ]] && (( t > 0 && t <= $ODV ))`),
		Expected: "true",
		PerUser:  true,
	},
	"os_terminal_secure_keyboard_enable": {
		Script:   plistKeyIs(`/Users/"$CURRENT_USER"/Library/Preferences/com.apple.Terminal`, "SecureKeyboardEntry", "1"),
		Expected: "true",
		PerUser:  true,
	},
	"os_airdrop_disable": {
		Script:   boolScript(`[[ "$(/usr/bin/defaults read /Users/"$CURRENT_USER"/Library/Preferences/com.apple.sharingd DiscoverableMode 2>/dev/null)" != "Off" ]]`),
		Expected: "false",
		PerUser:  true,
	},
}

func effectiveFor(r Rule) (EffectiveCheck, bool) {
	ec, ok := effectiveChecks[r.ID]
	if !ok {
		return ec, false
	}
	if strings.Contains(ec.Script, "$ODV") {
		if r.ODV == "" {
			return ec, false
		}
		ec.Script = strings.ReplaceAll(ec.Script, "$ODV", r.ODV)
	}
	if ec.Expected == "" {
		ec.Expected = r.Expected
	}
	return ec, true
}
