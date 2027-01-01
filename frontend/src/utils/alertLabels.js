import { humaniseIdentifier } from "./humanise";
import { STUCK_GUEST_GUIDE } from "./hypervisorText";

export const EVENT_TYPE_OPTIONS = [
	{ value: "host_down", label: "Host agent down" },
	{ value: "host_recovered", label: "Host agent recovered" },
	{ value: "host_enrolled", label: "Host enrolled" },
	{ value: "host_reenrolled", label: "Host re-enrolled" },
	{ value: "host_deleted", label: "Host deleted" },
	{ value: "host_report_rejected", label: "Host report rejected" },
	{ value: "server_update", label: "Server update" },
	{ value: "agent_update", label: "Agent update" },
	{ value: "patch_run_started", label: "Patch run started" },
	{ value: "patch_run_completed", label: "Patch run completed" },
	{ value: "patch_run_failed", label: "Patch run failed" },
	{ value: "patch_run_approved", label: "Patch run approved" },
	{ value: "patch_run_cancelled", label: "Patch run cancelled" },
	{ value: "patch_reboot_required", label: "Reboot required" },
	{ value: "host_reboot_completed", label: "Reboot completed" },
	{ value: "host_reboot_failed", label: "Reboot failed" },
	{ value: "rollout_halted", label: "Policy rollout halted" },
	{
		value: "guest_snapshot_overdue",
		label: "Snapshot could not be deleted",
	},
	{
		value: "guest_snapshot_stuck",
		label: "Guest stuck after a snapshot",
	},
	{
		value: "guest_storage_high",
		label: "Hypervisor storage nearly full",
	},
	{ value: "compliance_scan_completed", label: "Compliance scan completed" },
	{ value: "compliance_scan_failed", label: "Compliance scan failed" },
	{ value: "container_stopped", label: "Container stopped" },
	{ value: "container_started", label: "Container started" },
	{
		value: "container_image_update_available",
		label: "Container image update available",
	},
	{ value: "ssh_session_started", label: "SSH session started" },
	{
		value: "host_security_updates_exceeded",
		label: "Security updates threshold exceeded",
	},
	{
		value: "host_pending_updates_exceeded",
		label: "Pending updates threshold exceeded",
	},
	{ value: "vuln_cve_escalated", label: "CVE risk raised" },
	{ value: "vuln_fix_available", label: "CVE fix available" },
	{ value: "user_login", label: "User login" },
	{ value: "user_login_failed", label: "Failed login attempt" },
	{ value: "account_locked", label: "Account locked" },
	{
		value: "sso_fallback_login",
		label: "Password login during SSO outage",
	},
	{
		value: "sso_fallback_refused",
		label: "Password login refused during SSO outage",
	},
	{
		value: "oidc_role_sync_refused",
		label: "SSO role change refused",
	},
	{ value: "user_created", label: "User created" },
	{ value: "user_role_changed", label: "User role changed" },
	{ value: "user_tfa_disabled", label: "2FA disabled" },
	{ value: "api_credential_created", label: "API credential created" },
	{ value: "mcp_client_added", label: "MCP client added" },
];

const EVENT_TYPE_LABELS = Object.fromEntries(
	EVENT_TYPE_OPTIONS.map(({ value, label }) => [value, label]),
);

export const alertGuide = (type) =>
	type === "guest_snapshot_stuck"
		? { href: STUCK_GUEST_GUIDE, label: "How to recover the guest" }
		: null;

export const ASSIGNMENT_ACTIONS = new Set(["assigned", "unassigned"]);

export const formatAlertType = (type) => {
	if (!type) return "";
	return EVENT_TYPE_LABELS[type] ?? humaniseIdentifier(type);
};
