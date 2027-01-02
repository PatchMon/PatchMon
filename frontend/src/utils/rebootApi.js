import api from "./api";
import { formatPlannedTime } from "./plannedTime";
import { isWindowsOs } from "./windowsPatching";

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
export const MAX_REBOOT_REASON_LENGTH = 500;
export const MAX_REBOOT_SCHEDULE_DAYS = 30;

export const REBOOT_REASONS = {
	DISABLED: "reboots_disabled",
	NO_PERMISSION: "no_permission",
	POLICY_FORBIDS: "policy_forbids",
	AGENT_UPDATE: "agent_update_required",
	OFFLINE: "offline",
};

const POLICY_FIX_UNIX =
	"Set allow_reboot: true in /etc/patchmon/policy.yaml on the host, or reinstall the agent with PATCHMON_ALLOW_REBOOT=1.";
const POLICY_FIX_WINDOWS =
	"Set allow_reboot: true in %ProgramData%\\PatchMon\\policy.yaml on the host.";

const REASON_TEXT = {
	reboots_disabled: {
		message: "Reboots are turned off on this server.",
		fix: "An administrator can turn REBOOTS_ENABLED back on in Settings > Environment, unless the server environment turns reboots off.",
	},
	no_permission: {
		message: "Your role cannot reboot hosts.",
		fix: "Ask an administrator to give your role the Reboot hosts permission.",
	},
	policy_forbids: {
		message: "This host's policy.yaml does not allow reboots.",
		fix: POLICY_FIX_UNIX,
	},
	agent_update_required: {
		message: "This host's agent is too old to be rebooted from PatchMon.",
		fix: "Update the agent on the host.",
	},
	offline: {
		message: "The agent is not connected, so the host cannot be rebooted now.",
		fix: "Schedule the reboot for a later time instead: it is sent when the agent is back online, up to about 55 minutes after the scheduled time.",
	},
};

export const REBOOT_REASON_SHORT = {
	reboots_disabled: "Reboots are turned off on this server",
	no_permission: "Your role cannot reboot hosts",
	policy_forbids: "Reboots disabled in policy.yaml",
	agent_update_required: "Agent too old to reboot from PatchMon",
	offline: "Agent offline",
};

export const rebootReasonText = (reason, osType) => {
	const base = REASON_TEXT[reason];
	if (!base) {
		return { message: "This host cannot be rebooted now.", fix: "" };
	}
	if (reason === REBOOT_REASONS.POLICY_FORBIDS && isWindowsOs(osType)) {
		return { ...base, fix: POLICY_FIX_WINDOWS };
	}
	return base;
};

const unavailable = (reason, host, overrides = {}) => {
	const text = rebootReasonText(reason, host?.os_type);
	return {
		available: false,
		schedulable: reason === REBOOT_REASONS.OFFLINE,
		reason,
		message: overrides.message || text.message,
		fix: overrides.fix || text.fix,
	};
};

const AVAILABLE = {
	available: true,
	schedulable: true,
	reason: null,
	message: null,
	fix: null,
};

export const rebootAvailability = (host, { canReboot, connected } = {}) => {
	if (!host) return unavailable(REBOOT_REASONS.AGENT_UPDATE, host);
	if (typeof host.reboot_available === "boolean") {
		if (host.reboot_available) {
			if (connected === false) return unavailable(REBOOT_REASONS.OFFLINE, host);
			return AVAILABLE;
		}
		const reason = host.reboot_unavailable_reason || REBOOT_REASONS.OFFLINE;
		if (reason === REBOOT_REASONS.OFFLINE && connected === true) {
			return AVAILABLE;
		}
		const result = unavailable(reason, host, {
			message: host.reboot_unavailable_message,
			fix: host.reboot_unavailable_fix,
		});
		if (typeof host.reboot_schedulable === "boolean") {
			result.schedulable = host.reboot_schedulable;
		}
		return result;
	}
	if (canReboot === false)
		return unavailable(REBOOT_REASONS.NO_PERMISSION, host);
	if (host.agent_permissions === null) {
		return unavailable(REBOOT_REASONS.AGENT_UPDATE, host);
	}
	if (host.agent_permissions?.allow_reboot === false) {
		return unavailable(REBOOT_REASONS.POLICY_FORBIDS, host);
	}
	if (connected === false) return unavailable(REBOOT_REASONS.OFFLINE, host);
	return AVAILABLE;
};

export const rebootHostRecord = (h) => ({
	id: h.id,
	api_id: h.api_id,
	friendly_name: h.friendly_name,
	hostname: h.hostname,
	os_type: h.os_type,
	agent_permissions: h.agent_permissions,
	reboot_available: h.reboot_available,
	reboot_schedulable: h.reboot_schedulable,
	reboot_unavailable_reason: h.reboot_unavailable_reason,
	reboot_unavailable_message: h.reboot_unavailable_message,
	reboot_unavailable_fix: h.reboot_unavailable_fix,
});

export const rebootRefusal = (err, host) => {
	const status = err?.response?.status;
	const data = err?.response?.data || {};
	const server = { message: data.error, fix: data.reboot_unavailable_fix };
	const fallback = {
		reboot_not_permitted: REBOOT_REASONS.POLICY_FORBIDS,
		reboots_disabled: REBOOT_REASONS.DISABLED,
		agent_update_required: REBOOT_REASONS.AGENT_UPDATE,
	}[data.code];
	if (fallback) {
		return unavailable(
			data.reboot_unavailable_reason || fallback,
			host,
			server,
		);
	}
	if (data.code === "reboot_permission_required" || status === 403) {
		return unavailable(REBOOT_REASONS.NO_PERMISSION, host);
	}
	return null;
};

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

const FAILED_REBOOT_TEXT = {
	failed: { label: "Reboot failed", lead: "The last reboot failed" },
	refused: {
		label: "Reboot refused",
		lead: "The agent refused the last reboot",
	},
	timed_out: { label: "Reboot timed out", lead: "The last reboot timed out" },
};

export const FAILED_REBOOT_NOTICE_MS = 7 * 24 * 60 * 60 * 1000;

const HELD_RUN_END = {
	cancelled: "was stopped",
	timed_out: "timed out",
	agent_disconnected: "lost its agent",
};

export const rebootHoldText = (held) => {
	if (!held) return null;
	const until = Date.parse(held.until || "");
	if (!Number.isFinite(until)) {
		return "The reboot waits for a patch run on this host to finish.";
	}
	return `The reboot waits because a patch run ${HELD_RUN_END[held.status] || "ended"} and the agent has not reported its end, so packages may still be changing. It waits until ${formatPlannedTime(until)} at the latest. To reboot sooner, restart the host yourself, or complete another patch run on it.`;
};

export const latestRebootNotice = (reboot, now = Date.now()) => {
	if (!reboot) return null;
	if (ACTIVE_REBOOT_STATUSES.includes(reboot.status)) {
		const scheduled = Date.parse(reboot.scheduled_at || "");
		if (reboot.status === "queued" && scheduled > now) {
			return {
				kind: "active",
				label: "Reboot scheduled",
				message: `A reboot is scheduled for ${formatPlannedTime(scheduled)}.`,
			};
		}
		return {
			kind: "active",
			label: {
				queued: "Reboot queued",
				sent: "Reboot sent",
				rebooting: "Rebooting",
			}[reboot.status],
			message:
				reboot.status === "queued"
					? rebootHoldText(reboot.held_by) ||
						"The reboot is queued and has not been sent to the agent yet."
					: "Waiting for the host to reboot and report back.",
		};
	}
	if (!FAILED_REBOOT_TEXT[reboot.status]) return null;
	const ended = Date.parse(
		reboot.completed_at || reboot.updated_at || reboot.created_at || "",
	);
	if (Number.isFinite(ended) && now - ended > FAILED_REBOOT_NOTICE_MS) {
		return null;
	}
	const text = FAILED_REBOOT_TEXT[reboot.status];
	const detail = String(reboot.error_message || "").trim();
	return {
		kind: "failed",
		label: text.label,
		message: detail ? `${text.lead}: ${detail}` : `${text.lead}.`,
	};
};

export const REBOOT_SOURCE_LABELS = {
	manual: "Manual",
	patch_run: "After patching",
	policy: "Policy",
	rollout: "Rollout",
};

export const rebootStatusMeta = (status) =>
	REBOOT_STATUS_META[status] || {
		label: status || "Unknown",
		badge: "badge-secondary",
	};

export const rebootSourceLabel = (source) =>
	REBOOT_SOURCE_LABELS[source] || source || "Unknown";

export const withRebootHint = (reason) =>
	`${String(reason || "Reboot required")
		.trim()
		.replace(/\.?$/, ".")} Click to reboot.`;

export const clampSeconds = (value) => {
	const n = Number.parseInt(value, 10);
	if (!Number.isFinite(n) || n < 0) return 0;
	return Math.min(n, MAX_REBOOT_SECONDS);
};

export const formatRebootDelay = (seconds) => {
	const n = Number(seconds) || 0;
	if (n <= 0) return "None";
	if (n < 60) return `${n}s`;
	if (n % 3600 === 0) return `${n / 3600}h`;
	if (n % 60 === 0) return `${n / 60} min`;
	return `${Math.floor(n / 60)} min ${n % 60}s`;
};

export const rebootErrorMessage = (err) => {
	const status = err?.response?.status;
	const data = err?.response?.data;
	const refusal = rebootRefusal(err);
	if (refusal) return refusal.message;
	if (data?.code === "scheduled_at_too_far") {
		return "The last host would reboot more than 30 days from now; pick an earlier time or a shorter gap.";
	}
	if (data?.code === "scheduled_at_in_past") {
		return "That time has already passed. Choose a time at least a minute from now.";
	}
	if (status === 409) {
		return (
			data?.error ||
			"This host already has a reboot or patch run in progress. Try again once it finishes."
		);
	}
	return data?.error || err?.message || "Failed to request the reboot";
};

const cleanReason = (reason) => {
	const s = typeof reason === "string" ? reason.trim() : "";
	return s ? { reason: s.slice(0, MAX_REBOOT_REASON_LENGTH) } : {};
};

export const rebootAPI = {
	rebootHost: (hostId, { delay_seconds = 0, scheduled_at, reason } = {}) =>
		api
			.post(`/hosts/${encodeURIComponent(hostId)}/reboot`, {
				...(scheduled_at
					? { scheduled_at }
					: { delay_seconds: clampSeconds(delay_seconds) }),
				...cleanReason(reason),
			})
			.then((res) => res.data),
	bulkReboot: (
		hostIds,
		{ delay_seconds = 0, stagger_seconds = 0, reason, scheduled_at } = {},
	) =>
		api
			.post("/hosts/bulk/reboot", {
				host_ids: hostIds,
				...(scheduled_at
					? { scheduled_at }
					: { delay_seconds: clampSeconds(delay_seconds) }),
				stagger_seconds: clampSeconds(stagger_seconds),
				...cleanReason(reason),
			})
			.then((res) => ({
				created: res.data?.created || [],
				skipped: res.data?.skipped || [],
			})),
	listForHost: (hostId, limit = 1) =>
		api
			.get(`/hosts/${encodeURIComponent(hostId)}/reboots`, {
				params: { limit },
			})
			.then((res) => res.data?.reboots || []),
	cancel: (rebootId) =>
		api
			.post(`/hosts/reboots/${encodeURIComponent(rebootId)}/cancel`)
			.then((res) => res.data),
};
