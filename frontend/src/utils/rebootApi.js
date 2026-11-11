import api from "./api";

export const REBOOT_PERMISSION = "can_reboot_hosts";

export const REBOOT_POLICY_OPTIONS = [
	{ value: "never", label: "Never" },
	{ value: "if_required", label: "If the host requires it" },
	{ value: "always", label: "Always" },
];

export const REBOOT_DELAY_OPTIONS = [
	{ value: 0, label: "Now" },
	{ value: 60, label: "In 1 minute" },
	{ value: 300, label: "In 5 minutes" },
	{ value: 900, label: "In 15 minutes" },
	{ value: 1800, label: "In 30 minutes" },
	{ value: 3600, label: "In 1 hour" },
];

export const MAX_REBOOT_SECONDS = 3600;

export const REBOOT_POLICY_DISABLED_MESSAGE =
	"Reboot is disabled on this host by policy.yaml. Set `allow_reboot: true` in /etc/patchmon/policy.yaml or re-run the installer with PATCHMON_ALLOW_REBOOT=1.";

export const AGENT_UPDATE_REQUIRED_MESSAGE =
	"This host's agent is too old to be rebooted from PatchMon. Update the agent on the host to enable reboots.";

export const ACTIVE_REBOOT_STATUSES = ["queued", "sent", "rebooting"];

export const CANCELLABLE_REBOOT_STATUSES = ["queued", "sent", "rebooting"];

export const REBOOT_STATUS_META = {
	queued: { label: "Queued", badge: "badge-secondary" },
	sent: { label: "Sent", badge: "badge-primary" },
	rebooting: { label: "Rebooting", badge: "badge-warning" },
	completed: { label: "Completed", badge: "badge-success" },
	failed: { label: "Failed", badge: "badge-danger" },
	refused: { label: "Refused", badge: "badge-danger" },
	timed_out: { label: "Timed out", badge: "badge-danger" },
	cancelled: { label: "Cancelled", badge: "badge-secondary" },
};

export const REBOOT_SOURCE_LABELS = {
	manual: "Manual",
	patch_run: "After patching",
	policy: "Policy",
};

export const rebootStatusMeta = (status) =>
	REBOOT_STATUS_META[status] || {
		label: status || "Unknown",
		badge: "badge-secondary",
	};

// null: agent too old to report. Missing field (older server): unknown, allow.
export const rebootBlockReason = (host) => {
	if (host?.agent_permissions === null) return AGENT_UPDATE_REQUIRED_MESSAGE;
	if (host?.agent_permissions?.allow_reboot === false) {
		return REBOOT_POLICY_DISABLED_MESSAGE;
	}
	return null;
};

export const rebootBlocked = (host) => rebootBlockReason(host) !== null;

export const withRebootHint = (reason) =>
	`${String(reason || "Reboot required")
		.trim()
		.replace(/\.?$/, ".")} Click to reboot.`;

export const clampSeconds = (value) => {
	const n = Number.parseInt(value, 10);
	if (!Number.isFinite(n) || n < 0) return 0;
	return Math.min(n, MAX_REBOOT_SECONDS);
};

export const rebootErrorMessage = (err) => {
	const status = err?.response?.status;
	const data = err?.response?.data;
	if (data?.code === "reboot_not_permitted") {
		return REBOOT_POLICY_DISABLED_MESSAGE;
	}
	if (data?.code === "agent_update_required") {
		return AGENT_UPDATE_REQUIRED_MESSAGE;
	}
	if (data?.code === "reboot_permission_required") {
		return "You do not have permission to reboot hosts.";
	}
	if (status === 403) {
		return "You do not have permission to reboot hosts.";
	}
	if (status === 409) {
		return (
			data?.error ||
			"This host already has a reboot or patch run in progress. Try again once it finishes."
		);
	}
	return data?.error || err?.message || "Failed to request the reboot";
};

export const normaliseReboots = (data) => {
	if (Array.isArray(data)) return data;
	if (Array.isArray(data?.reboots)) return data.reboots;
	if (Array.isArray(data?.data)) return data.data;
	return [];
};

export const rebootAPI = {
	rebootHost: (hostId, { delay_seconds = 0, scheduled_at } = {}) =>
		api
			.post(`/hosts/${encodeURIComponent(hostId)}/reboot`, {
				delay_seconds: clampSeconds(delay_seconds),
				...(scheduled_at ? { scheduled_at } : {}),
			})
			.then((res) => res.data),
	bulkReboot: (hostIds, { delay_seconds = 0, stagger_seconds = 0 } = {}) =>
		api
			.post("/hosts/bulk/reboot", {
				host_ids: hostIds,
				delay_seconds: clampSeconds(delay_seconds),
				stagger_seconds: clampSeconds(stagger_seconds),
			})
			.then((res) => ({
				created: res.data?.created || [],
				skipped: res.data?.skipped || [],
			})),
	getHistory: (hostId, limit = 20) =>
		api
			.get(`/hosts/${encodeURIComponent(hostId)}/reboots`, {
				params: { limit },
			})
			.then((res) => normaliseReboots(res.data)),
	cancel: (rebootId) =>
		api
			.post(`/hosts/reboots/${encodeURIComponent(rebootId)}/cancel`)
			.then((res) => res.data),
};

export const hostRebootsQueryKey = (hostId) => ["host-reboots", hostId];
