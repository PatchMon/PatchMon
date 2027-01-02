export const CALENDAR_KINDS = [
	{
		id: "policy_window",
		label: "Policy windows",
		short: "Window",
		color: "#3b82f6",
	},
	{ id: "patch_run", label: "Patch runs", short: "Run", color: "#10b981" },
	{
		id: "approval_deadline",
		label: "Approval deadlines",
		short: "Approval",
		color: "#f59e0b",
	},
	{ id: "reboot", label: "Reboots", short: "Reboot", color: "#f97316" },
	{
		id: "rollout_ring",
		label: "Rollout rings",
		short: "Ring",
		color: "#8b5cf6",
	},
	{
		id: "scheduled_report",
		label: "Scheduled reports",
		short: "Report",
		color: "#06b6d4",
	},
	{ id: "server_job", label: "Server jobs", short: "Job", color: "#6b7280" },
	{ id: "alert", label: "Alerts", short: "Alert", color: "#ef4444" },
];

export const CALENDAR_STATUSES = [
	{ id: "scheduled", label: "Scheduled", badge: "badge-primary" },
	{ id: "pending_approval", label: "Pending approval", badge: "badge-warning" },
	{ id: "running", label: "Running", badge: "badge-primary" },
	{ id: "done", label: "Done", badge: "badge-success" },
	{ id: "failed", label: "Failed", badge: "badge-danger" },
	{ id: "cancelled", label: "Cancelled", badge: "badge-secondary" },
	{ id: "held", label: "Held", badge: "badge-warning" },
];

export const CALENDAR_VIEWS = [
	{ id: "month", label: "Month", fc: "dayGridMonth" },
	{ id: "week", label: "Week", fc: "timeGridWeek" },
	{ id: "day", label: "Day", fc: "timeGridDay" },
	{ id: "list", label: "List", fc: "listMonth" },
];

export const DEFAULT_OFF_KINDS = ["server_job", "alert"];
export const ALL_KIND_IDS = CALENDAR_KINDS.map((k) => k.id);
export const DEFAULT_KIND_IDS = ALL_KIND_IDS.filter(
	(id) => !DEFAULT_OFF_KINDS.includes(id),
);
export const FIRST_DAY = 1;
export const DATE_LOCALE = "en-GB";
export const NEXT_DAY_THRESHOLD = "09:00:00";

const KIND_MAP = new Map(CALENDAR_KINDS.map((k) => [k.id, k]));
const STATUS_MAP = new Map(CALENDAR_STATUSES.map((s) => [s.id, s]));

export const kindInfo = (id) =>
	KIND_MAP.get(id) ?? { id, label: id, color: "#6b7280" };
export const statusInfo = (id) =>
	STATUS_MAP.get(id) ?? {
		id,
		label: id || "Unknown",
		badge: "badge-secondary",
	};

export const viewInfo = (id) =>
	CALENDAR_VIEWS.find((v) => v.id === id) ?? CALENDAR_VIEWS[0];

export const EMPTY_FILTERS = {
	kinds: null,
	hostGroupId: "",
	policyId: "",
	status: "",
};

const FILTER_PARAMS = ["kinds", "group", "policy", "status"];

const cleanKinds = (list) => {
	if (!Array.isArray(list)) return null;
	const known = [...new Set(list.filter((k) => KIND_MAP.has(k)))];
	return list.length > 0 && known.length === 0 ? null : known;
};

export const hasFilterParams = (searchParams) =>
	FILTER_PARAMS.some((key) => searchParams.has(key));

export const filtersFromSearchParams = (searchParams) => ({
	kinds: searchParams.has("kinds")
		? cleanKinds((searchParams.get("kinds") || "").split(",").filter(Boolean))
		: null,
	hostGroupId: searchParams.get("group") || "",
	policyId: searchParams.get("policy") || "",
	status: STATUS_MAP.has(searchParams.get("status"))
		? searchParams.get("status")
		: "",
});

export const filtersFromSaved = (saved) => {
	if (!saved || typeof saved !== "object") return { ...EMPTY_FILTERS };
	return {
		kinds: cleanKinds(saved.kinds),
		hostGroupId:
			typeof saved.host_group_id === "string" ? saved.host_group_id : "",
		policyId: typeof saved.policy_id === "string" ? saved.policy_id : "",
		status: STATUS_MAP.has(saved.status) ? saved.status : "",
	};
};

export const initialFilters = (searchParams, savedFilters) =>
	hasFilterParams(searchParams)
		? filtersFromSearchParams(searchParams)
		: filtersFromSaved(savedFilters);

export const filtersToSaved = (filters) => ({
	kinds: filters.kinds,
	host_group_id: filters.hostGroupId,
	policy_id: filters.policyId,
	status: filters.status,
});

export const filtersToPrefs = (filters) => ({
	kinds: filters.kinds,
	host_group_id: filters.hostGroupId || null,
	policy_id: filters.policyId || null,
	status: filters.status || null,
});

export const writeFiltersToSearchParams = (searchParams, filters) => {
	const next = new URLSearchParams(searchParams);
	for (const key of FILTER_PARAMS) next.delete(key);
	if (filters.kinds !== null) next.set("kinds", filters.kinds.join(","));
	if (filters.hostGroupId) next.set("group", filters.hostGroupId);
	if (filters.policyId) next.set("policy", filters.policyId);
	if (filters.status) next.set("status", filters.status);
	return next;
};

export const effectiveKinds = (filters) => filters.kinds ?? DEFAULT_KIND_IDS;

export const toggleKind = (filters, kind) => {
	const current = effectiveKinds(filters);
	const kinds = current.includes(kind)
		? current.filter((k) => k !== kind)
		: ALL_KIND_IDS.filter((k) => k === kind || current.includes(k));
	return { ...filters, kinds };
};

export const eventQueryParams = (range, filters) => {
	const params = {
		from: range.from,
		to: range.to,
		kinds: effectiveKinds(filters).join(","),
	};
	if (filters.hostGroupId) params.host_group_id = filters.hostGroupId;
	if (filters.policyId) params.policy_id = filters.policyId;
	if (filters.status) params.status = filters.status;
	return params;
};

const startOfDay = (date) =>
	new Date(date.getFullYear(), date.getMonth(), date.getDate());

const addDays = (date, days) =>
	new Date(date.getFullYear(), date.getMonth(), date.getDate() + days);

const startOfWeek = (date) => {
	const day = startOfDay(date);
	const offset = (day.getDay() - FIRST_DAY + 7) % 7;
	return addDays(day, -offset);
};

export const rangeFromDates = (start, end) => ({
	from: start.toISOString(),
	to: end.toISOString(),
});

export const viewRange = (view, date = new Date()) => {
	if (view === "week") {
		const start = startOfWeek(date);
		return rangeFromDates(start, addDays(start, 7));
	}
	if (view === "day") {
		const start = startOfDay(date);
		return rangeFromDates(start, addDays(start, 1));
	}
	const first = new Date(date.getFullYear(), date.getMonth(), 1);
	if (view === "list") {
		return rangeFromDates(
			first,
			new Date(date.getFullYear(), date.getMonth() + 1, 1),
		);
	}
	const start = startOfWeek(first);
	return rangeFromDates(start, addDays(start, 42));
};

export const parseDateParam = (value) => {
	if (!value || !/^\d{4}-\d{2}-\d{2}$/.test(value)) return null;
	const [y, m, d] = value.split("-").map(Number);
	const date = new Date(y, m - 1, d);
	return Number.isNaN(date.getTime()) ? null : date;
};

export const formatDateParam = (date) => {
	const y = date.getFullYear();
	const m = String(date.getMonth() + 1).padStart(2, "0");
	const d = String(date.getDate()).padStart(2, "0");
	return `${y}-${m}-${d}`;
};

export const HIDDEN_TYPES = ["policy", "kind", "uid"];

export const sanitiseHidden = (list) =>
	Array.isArray(list)
		? list.filter(
				(item) =>
					item &&
					HIDDEN_TYPES.includes(item.type) &&
					typeof item.value === "string" &&
					item.value !== "",
			)
		: [];

export const hiddenKey = (item) => `${item.type}:${item.value}`;

export const isHidden = (event, hidden) =>
	hidden.some((item) => {
		if (item.type === "uid") return event.uid === item.value;
		if (item.type === "kind") return event.kind === item.value;
		if (item.type === "policy")
			return (
				event.refs?.policy_id != null &&
				String(event.refs.policy_id) === item.value
			);
		return false;
	});

export const HIDDEN_LABEL_MAX = 200;
export const HIDDEN_MAX = 200;

const truncateCodePoints = (value, max) =>
	Array.from(String(value ?? ""))
		.slice(0, max)
		.join("");

const hasHidden = (hidden, item) =>
	hidden.some((h) => hiddenKey(h) === hiddenKey(item));

export const hiddenFull = (hidden, item) =>
	!hasHidden(hidden, item) && hidden.length >= HIDDEN_MAX;

export const addHidden = (hidden, item) =>
	hasHidden(hidden, item) || hidden.length >= HIDDEN_MAX
		? hidden
		: [
				...hidden,
				{ ...item, label: truncateCodePoints(item.label, HIDDEN_LABEL_MAX) },
			];

export const removeHidden = (hidden, item) =>
	hidden.filter((h) => hiddenKey(h) !== hiddenKey(item));

export const hiddenLabel = (item) => {
	if (item.type === "kind") return kindInfo(item.value).label;
	if (item.label) return item.label;
	return item.type === "policy" ? "Policy" : "Event";
};

const dateOnly = (value) =>
	typeof value === "string" ? value.slice(0, 10) : value;

export const toCalendarEvent = (event, { dimmed = false } = {}) => {
	const kind = kindInfo(event.kind);
	const classes = ["pm-cal-event", `pm-cal-status-${event.status || "none"}`];
	if (dimmed) classes.push("pm-cal-hidden");
	return {
		id: event.uid,
		title: event.title,
		start: event.all_day ? dateOnly(event.start) : event.start,
		end: event.end
			? event.all_day
				? dateOnly(event.end)
				: event.end
			: undefined,
		allDay: Boolean(event.all_day),
		color: kind.color,
		contrastColor: "#ffffff",
		className: classes.join(" "),
		extendedProps: { source: event },
	};
};
