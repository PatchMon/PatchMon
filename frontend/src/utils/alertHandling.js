import { formatDate } from "./api";
import { humaniseIdentifier } from "./humanise";
import { describeClientSource } from "./mcpApi";
import { formatAlertTime } from "./plannedTime";

export const HANDLING_GROUPS = {
	urgent: "Urgent: critical or error, not acknowledged",
	unacknowledged: "Not acknowledged: warning or informational",
	in_hand: "In hand",
	silenced: "Silenced",
	resolved: "Resolved",
};

export const HANDLING_VIEWS = [
	{ id: "all", label: "All", handling: null, empty: "No alerts" },
	{
		id: "urgent",
		label: "Urgent",
		handling: "urgent",
		empty: "No critical or error alerts are waiting to be acknowledged.",
	},
	{
		id: "needs-ack",
		label: "Needs acknowledging",
		handling: "urgent,unacknowledged",
		empty: "Every open alert has been acknowledged.",
	},
	{
		id: "in-hand",
		label: "In hand",
		handling: "in_hand",
		empty: "No acknowledged alerts are still open.",
	},
	{
		id: "silenced",
		label: "Silenced",
		handling: "silenced",
		empty: "No alerts are silenced.",
	},
	{
		id: "resolved",
		label: "Resolved",
		handling: "resolved",
		empty: "No alerts have been resolved yet.",
	},
];

export const handlingView = (id) =>
	HANDLING_VIEWS.find((v) => v.id === id) || HANDLING_VIEWS[0];

export const ALERT_PAGE_SIZE_OPTIONS = [25, 50, 100, 200];
export const ALERT_PAGE_SIZE_STORAGE_KEY = "alerts-page-size";
export const DEFAULT_ALERT_SORT = "handling";
const DEFAULT_ALERT_PAGE_SIZE = 50;

export const readStoredAlertPageSize = () => {
	const stored = Number.parseInt(
		localStorage.getItem(ALERT_PAGE_SIZE_STORAGE_KEY),
		10,
	);
	return ALERT_PAGE_SIZE_OPTIONS.includes(stored)
		? stored
		: DEFAULT_ALERT_PAGE_SIZE;
};

export const alertListParams = ({
	page = 1,
	limit,
	sortBy = DEFAULT_ALERT_SORT,
	sortOrder = "asc",
	search = "",
	severity = "all",
	type = "all",
	status = "all",
	assignment = "all",
	host = "",
	viewId,
}) => {
	const params = { page, limit, sortBy, sortOrder };
	if (search) params.search = search;
	if (severity !== "all") params.severity = severity;
	if (type !== "all") params.type = type;
	if (status !== "all") params.status = status;
	if (host) params.host_id = host;
	const view = handlingView(viewId);
	if (view.handling) params.handling = view.handling;
	if (assignment === "assignedToMe") {
		params.assignedToMe = "true";
	} else if (assignment !== "all") {
		params.assignment = assignment;
	}
	return params;
};

export const landingAlertListParams = (search = "") => {
	const url = new URLSearchParams(search);
	return alertListParams({
		limit: readStoredAlertPageSize(),
		severity: url.get("severity") || "all",
		type: url.get("type") || "all",
		status: url.get("status") || "all",
		assignment: url.get("assignment") || "all",
		host: url.get("host") || "",
		viewId: handlingView(url.get("view")).id,
	});
};

const ACK_ACTIONS = new Set([
	"acknowledged",
	"investigating",
	"escalated",
	"silenced",
	"done",
	"resolved",
]);

const MINUTE = 60 * 1000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

export const formatSpan = (ms) => {
	if (!Number.isFinite(ms) || ms < MINUTE) return "under a minute";
	if (ms < HOUR) return `${Math.floor(ms / MINUTE)} min`;
	if (ms < DAY) {
		const h = Math.floor(ms / HOUR);
		const m = Math.floor((ms % HOUR) / MINUTE);
		return h < 10 && m > 0 ? `${h} h ${m} min` : `${h} h`;
	}
	const d = Math.floor(ms / DAY);
	const h = Math.floor((ms % DAY) / HOUR);
	const days = `${d} day${d === 1 ? "" : "s"}`;
	return h > 0 && d < 7 ? `${days} ${h} h` : days;
};

export const isAlertClosed = (alert) =>
	alert?.handling_state === "resolved" ||
	Boolean(alert?.resolved_at) ||
	alert?.is_active === false;

export const alertAge = (alert, now = Date.now()) => {
	const created = alert?.created_at ? Date.parse(alert.created_at) : NaN;
	if (!Number.isFinite(created)) return "";
	if (isAlertClosed(alert)) {
		const closedAt = Date.parse(
			alert.resolved_at || alert.current_state?.timestamp || "",
		);
		return Number.isFinite(closedAt)
			? `Resolved after ${formatSpan(closedAt - created)}`
			: "Resolved";
	}
	return `Open for ${formatSpan(now - created)}`;
};

export const userLabel = (user) => {
	if (!user) return "";
	const full = `${user.first_name || ""} ${user.last_name || ""}`.trim();
	return full || user.username || user.email || "";
};

const personName = (id, { meId, people }) => {
	if (!id) return "";
	if (id === meId) return "you";
	return people?.[id] || "another user";
};

const HISTORY_PHRASES = {
	created: "Raised",
	updated: "Updated",
	acknowledged: "Acknowledged",
	investigating: "Investigation started",
	escalated: "Escalated",
	silenced: "Silenced",
	unsilenced: "Unsilenced",
	resolved: "Resolved",
	done: "Marked as done",
	unassigned: "Assignee removed",
};

export const isSystemEntry = (entry) => !entry?.user_id && !entry?.user?.id;

export const historySentence = (entry, ctx = {}) => {
	const actorId = entry?.user?.id || entry?.user_id || null;
	const actor = actorId
		? actorId === ctx.meId
			? "you"
			: ctx.people?.[actorId] || userLabel(entry.user) || "another user"
		: "the system";
	const action = String(entry?.action || "").toLowerCase();
	if (action === "assigned") {
		const target = entry?.metadata?.assigned_to;
		if (!target) return `Assigned by ${actor}`;
		if (target === actorId) return `Taken by ${actor}`;
		return `Assigned to ${personName(target, ctx)} by ${actor}`;
	}
	const display = ctx.actions?.find((a) => a.name === action)?.display_name;
	const phrase =
		HISTORY_PHRASES[action] || display || humaniseIdentifier(action);
	return `${phrase} by ${actor}`;
};

export const historyNote = (entry) => {
	const reason = entry?.metadata?.resolved_reason || entry?.metadata?.reason;
	return typeof reason === "string" && reason.trim() ? reason.trim() : "";
};

const METADATA_ORDER = [
	"host_name",
	"friendly_name",
	"hostname",
	"username",
	"ip_address",
	"reason",
];
const ISO_DATE = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}/;

const displayValue = (value) => {
	if (value === null || value === undefined || value === "") return "";
	if (typeof value === "boolean") return value ? "Yes" : "No";
	if (Array.isArray(value))
		return value.map(displayValue).filter(Boolean).join(", ");
	if (typeof value === "object") return JSON.stringify(value);
	if (typeof value === "string" && ISO_DATE.test(value)) {
		const formatted = formatDate(value);
		return formatted || value;
	}
	return String(value);
};

const metadataValue = (key, metadata) => {
	if (key === "source")
		return describeClientSource(displayValue(metadata.source));
	if (key === "expires_at" && metadata.credential_id && metadata.expires_at)
		return formatAlertTime(metadata.expires_at, metadata.expires_at_timezone);
	return displayValue(metadata[key]);
};

const HIDDEN_METADATA = new Set(["system_action", "expires_at_timezone"]);

const METADATA_LABELS = {
	host_id: "Host ID",
	api_id: "API ID",
	ip_address: "IP address",
	patch_run_id: "Patch run ID",
	user_id: "User ID",
	cve_id: "CVE ID",
	credential_id: "Credential ID",
	created_by_id: "Created by ID",
	allowed_ip_ranges: "Allowed IP addresses",
	allowed_ip_count: "IP addresses",
	client_id: "Client ID",
};

export const metadataRows = (metadata) => {
	if (!metadata || typeof metadata !== "object" || Array.isArray(metadata))
		return [];
	const rank = (k) => {
		const i = METADATA_ORDER.indexOf(k);
		return i === -1 ? METADATA_ORDER.length : i;
	};
	return Object.keys(metadata)
		.filter((k) => !HIDDEN_METADATA.has(k))
		.sort((a, b) => rank(a) - rank(b) || a.localeCompare(b))
		.map((key) => ({
			key,
			label: METADATA_LABELS[key] || humaniseIdentifier(key),
			value: metadataValue(key, metadata),
			machine: key.endsWith("_id") || key === "ip_address",
		}))
		.filter((row) => row.value !== "");
};

const userRef = (user) =>
	user
		? {
				id: user.id,
				username: user.username || "",
				email: user.email || "",
				first_name: user.first_name ?? null,
				last_name: user.last_name ?? null,
			}
		: null;

export const applyAction = (alert, action, { me, isStateAction, now }) => {
	const at = now || new Date().toISOString();
	const name = String(action).toLowerCase();
	const next = {
		...alert,
		current_state: { action: name, user: userRef(me), timestamp: at },
	};
	if (isStateAction) {
		return {
			...next,
			is_active: false,
			resolved_at: at,
			handling_state: "resolved",
		};
	}
	let handling = alert.handling_state;
	if (name === "silenced") handling = "silenced";
	else if (ACK_ACTIONS.has(name)) handling = "in_hand";
	else if (handling === "silenced" && name === "unsilenced")
		handling = "in_hand";
	else if (handling === "resolved") handling = "in_hand";
	return {
		...next,
		is_active: true,
		resolved_at: null,
		handling_state: handling,
	};
};

export const applyAssignment = (alert, user) => ({
	...alert,
	assigned_to_user_id: user?.id || null,
	users_assigned: userRef(user),
});

const ACTION_ERRORS = {
	acknowledged: "Could not acknowledge the alert.",
	investigating: "Could not mark the alert as being investigated.",
	escalated: "Could not escalate the alert.",
	silenced: "Could not silence the alert.",
	unsilenced: "Could not unsilence the alert.",
	done: "Could not mark the alert as done.",
	resolved: "Could not resolve the alert.",
};

export const actionErrorSentence = (action, displayName) =>
	ACTION_ERRORS[String(action).toLowerCase()] ||
	`Could not apply "${displayName || humaniseIdentifier(action)}" to the alert.`;

export const withServerReason = (sentence, error) => {
	const reason = error?.response?.data?.error;
	if (error?.response?.status === 403)
		return `${sentence} Your role does not allow this.`;
	return reason ? `${sentence} ${reason}.`.replace(/\.\.$/, ".") : sentence;
};
