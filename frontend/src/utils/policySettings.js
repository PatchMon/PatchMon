export const SETTINGS_VERSION = 1;

export const TRIGGER_OPTIONS = [
	{ value: "manual", label: "Manual" },
	{ value: "on_available", label: "When updates are available" },
	{ value: "on_available_delay", label: "After a delay" },
	{ value: "recurring", label: "Recurring window" },
];

export const MANUAL_START_OPTIONS = [
	{ value: "immediate", label: "Immediately" },
	{ value: "delayed", label: "After a delay" },
	{ value: "fixed_time", label: "At a fixed time" },
];

export const RECURRENCE_OPTIONS = [
	{ value: "daily", label: "Daily" },
	{ value: "weekly", label: "Weekly" },
	{ value: "monthly", label: "Monthly, by date" },
	{ value: "monthly_nth_weekday", label: "Monthly, by weekday" },
	{ value: "patch_tuesday", label: "Patch Tuesday" },
];

export const WEEKDAYS = [
	{ value: 1, short: "Mon", label: "Monday" },
	{ value: 2, short: "Tue", label: "Tuesday" },
	{ value: 3, short: "Wed", label: "Wednesday" },
	{ value: 4, short: "Thu", label: "Thursday" },
	{ value: 5, short: "Fri", label: "Friday" },
	{ value: 6, short: "Sat", label: "Saturday" },
	{ value: 0, short: "Sun", label: "Sunday" },
];

export const NTH_OPTIONS = [
	{ value: 1, label: "First" },
	{ value: 2, label: "Second" },
	{ value: 3, label: "Third" },
	{ value: 4, label: "Fourth" },
	{ value: 5, label: "Fifth" },
	{ value: "last", label: "Last" },
];

export const SCOPE_OPTIONS = [
	{ value: "all", label: "All updates" },
	{ value: "security", label: "Security only" },
];

export const APPROVAL_OPTIONS = [
	{ value: "auto", label: "Run automatically" },
	{ value: "approve_first", label: "Wait for approval" },
];

export const REBOOT_OPTIONS = [
	{ value: "never", label: "Never" },
	{ value: "if_required", label: "If required" },
	{ value: "always", label: "Always" },
];

export const COMPLIANCE_MODE_OPTIONS = [
	{ value: "on_demand", label: "On demand" },
	{ value: "scheduled", label: "Scheduled" },
	{ value: "off", label: "Off" },
];

export const emptySettings = () => ({ version: SETTINGS_VERSION });

const isEmptyValue = (v) =>
	v === undefined || v === null || v === "" || Number.isNaN(v);

export const getSetting = (settings, section, key) =>
	settings?.[section]?.[key];

export const setSetting = (settings, section, key, value) => {
	const next = { ...(settings || emptySettings()) };
	const sec = { ...(next[section] || {}) };
	if (isEmptyValue(value)) delete sec[key];
	else sec[key] = value;
	if (Object.keys(sec).length === 0) delete next[section];
	else next[section] = sec;
	return next;
};

export const SNAPSHOT_DEFAULTS = {
	phase: "pre",
	kind: "guest_snapshot",
	on_failure: "block",
	keep_days: 3,
};

export const snapshotAction = (actions) =>
	(Array.isArray(actions) ? actions : []).find(
		(a) => a?.kind === SNAPSHOT_DEFAULTS.kind,
	);

export const setActions = (settings, actions) => {
	const next = { ...(settings || emptySettings()) };
	if (Array.isArray(actions)) next.actions = actions;
	else delete next.actions;
	return next;
};

export const actionsSummary = (actions) => {
	const action = snapshotAction(actions);
	if (!action) return "Off";
	const days = action.keep_days ?? SNAPSHOT_DEFAULTS.keep_days;
	return `On, kept for ${days} ${days === 1 ? "day" : "days"}. If it fails, ${
		action.on_failure === "continue" ? "patch anyway" : "do not patch"
	}`;
};

export const scheduleScope = (
	schedule,
	{ inherited, override = false } = {},
) => {
	const own = schedule || {};
	const inh = inherited || {};
	const recurrence = own.recurrence ?? inh.recurrence;
	return {
		trigger: own.trigger ?? inh.trigger,
		manualStart: own.patch_delay_type ?? inh.patch_delay_type,
		recurrence,
		dayRecurrence: override ? recurrence : own.recurrence,
	};
};

export const cleanSchedule = (schedule, options = {}) => {
	if (!schedule) return schedule;
	const sc = { ...schedule };
	const { trigger, manualStart, recurrence, dayRecurrence } = scheduleScope(
		sc,
		options,
	);
	if (dayRecurrence !== "monthly_nth_weekday") {
		delete sc.nth;
		delete sc.weekday;
	}
	if (dayRecurrence !== "patch_tuesday") delete sc.offset_days;
	if (recurrence !== "weekly") delete sc.weekdays;
	if (recurrence !== "monthly") delete sc.monthday;
	if (trigger !== "on_available_delay" && manualStart !== "delayed")
		delete sc.delay_minutes;
	if (manualStart !== "fixed_time") delete sc.fixed_time_utc;
	if (Array.isArray(sc.weekdays) && sc.weekdays.length === 0) {
		delete sc.weekdays;
	}
	return sc;
};

export const WINDOW_PROBLEMS = {
	"schedule.recurrence": "Choose how often the window repeats.",
	"schedule.weekdays": "Pick at least one day.",
	"schedule.monthday": "Enter the day of the month.",
	"schedule.window_start": "Choose the time the window opens.",
};

export const windowProblems = (schedule, inherited) => {
	const own = cleanSchedule(schedule || {}, { inherited }) || {};
	const inh = inherited || {};
	const pick = (k) => own[k] ?? inh[k];
	if (pick("trigger") !== "recurring") return {};
	const out = {};
	const rec = pick("recurrence");
	if (!rec) out["schedule.recurrence"] = WINDOW_PROBLEMS["schedule.recurrence"];
	else if (rec === "weekly" && !(pick("weekdays") || []).length)
		out["schedule.weekdays"] = WINDOW_PROBLEMS["schedule.weekdays"];
	else if (rec === "monthly" && pick("monthday") == null)
		out["schedule.monthday"] = WINDOW_PROBLEMS["schedule.monthday"];
	if (!pick("window_start"))
		out["schedule.window_start"] = WINDOW_PROBLEMS["schedule.window_start"];
	return out;
};

export const AUTOMATIC_TRIGGERS = [
	"on_available",
	"on_available_delay",
	"recurring",
];

export const resolvedSchedule = (schedule, inherited) => ({
	...(inherited || {}),
	...(schedule || {}),
});

export const OVERRIDE_FORBIDDEN = ["max_concurrent", "stagger_seconds"];

export const settingsForWrite = (
	settings,
	{ override = false, inherited } = {},
) => {
	const out = { version: SETTINGS_VERSION };
	for (const [section, value] of Object.entries(settings || {})) {
		if (section === "version" || !value || typeof value !== "object") continue;
		if (Array.isArray(value)) {
			out[section] = value;
			continue;
		}
		const sec =
			section === "schedule"
				? cleanSchedule(value, { override, inherited })
				: { ...value };
		if (override && section === "schedule") {
			for (const k of OVERRIDE_FORBIDDEN) delete sec[k];
		}
		if (Object.keys(sec).length > 0) out[section] = sec;
	}
	return out;
};

const sortKeys = (v) => {
	if (Array.isArray(v)) return v.map(sortKeys);
	if (v && typeof v === "object") {
		return Object.fromEntries(
			Object.keys(v)
				.sort()
				.map((k) => [k, sortKeys(v[k])]),
		);
	}
	return v;
};

const normalise = (settings) => {
	const out = {};
	for (const [section, value] of Object.entries(settings || {})) {
		if (section === "version" || !value || typeof value !== "object") continue;
		if (Array.isArray(value) || Object.keys(value).length > 0)
			out[section] = value;
	}
	return out;
};

export const settingsEqual = (a, b) =>
	JSON.stringify(sortKeys(normalise(a))) ===
	JSON.stringify(sortKeys(normalise(b)));

export const integrationsChanged = (before, after) =>
	JSON.stringify(sortKeys(before?.integrations || {})) !==
	JSON.stringify(sortKeys(after?.integrations || {}));

const pad = (n) => String(n).padStart(2, "0");

const labelOf = (options, value) =>
	options.find((o) => o.value === value)?.label ?? String(value);

const ordinalDay = (n) => {
	const s = ["th", "st", "nd", "rd"];
	const v = n % 100;
	return `${n}${s[(v - 20) % 10] || s[v] || s[0]}`;
};

export const recurrenceSummary = (sc, { fallbackZone } = {}) => {
	if (!sc?.recurrence) return "Recurring window";
	const at = sc.window_start ? ` at ${sc.window_start}` : "";
	const zone = sc.timezone || fallbackZone;
	const tz = zone ? ` (${zone})` : "";
	switch (sc.recurrence) {
		case "daily":
			return `Daily${at}${tz}`;
		case "weekly": {
			const days = (sc.weekdays || [])
				.slice()
				.sort((a, b) => ((a + 6) % 7) - ((b + 6) % 7))
				.map((d) => WEEKDAYS.find((w) => w.value === d)?.short)
				.filter(Boolean);
			return `Weekly${days.length ? ` on ${days.join(", ")}` : ""}${at}${tz}`;
		}
		case "monthly":
			return `Monthly${sc.monthday ? ` on the ${ordinalDay(sc.monthday)}` : ""}${at}${tz}`;
		case "monthly_nth_weekday": {
			const nth = sc.nth !== undefined ? labelOf(NTH_OPTIONS, sc.nth) : "Nth";
			const day =
				sc.weekday !== undefined
					? (WEEKDAYS.find((w) => w.value === sc.weekday)?.label ?? "weekday")
					: "weekday";
			return `${nth} ${day} of the month${at}${tz}`;
		}
		case "patch_tuesday": {
			const off = sc.offset_days ? ` + ${sc.offset_days} days` : "";
			return `Patch Tuesday${off}${at}${tz}`;
		}
		default:
			return `Recurring${at}${tz}`;
	}
};

export const scheduleSummary = (settings, options) => {
	const sc = settings?.schedule;
	if (!sc || sc.trigger === undefined) return "Inherits the schedule";
	switch (sc.trigger) {
		case "manual":
			return "Manual only";
		case "on_available":
			return "When updates are available";
		case "on_available_delay":
			return sc.delay_minutes
				? `When updates are available, after ${formatMinutes(sc.delay_minutes)}`
				: "When updates are available, after a delay";
		case "recurring":
			return recurrenceSummary(sc, options);
		default:
			return sc.trigger;
	}
};

export const formatMinutes = (mins) => {
	const m = Number(mins) || 0;
	if (m < 60) return `${m} min`;
	if (m % 1440 === 0) {
		const d = m / 1440;
		return `${d} ${d === 1 ? "day" : "days"}`;
	}
	if (m % 60 === 0) {
		const h = m / 60;
		return `${h} ${h === 1 ? "hour" : "hours"}`;
	}
	return `${Math.floor(m / 60)}h ${pad(m % 60)}m`;
};

export const padTime = (time) =>
	typeof time === "string"
		? time
				.split(":")
				.map((part) => part.padStart(2, "0"))
				.join(":")
		: time;

export const toggleWeekday = (weekdays, day) => {
	const set = new Set(weekdays || []);
	if (set.has(day)) set.delete(day);
	else set.add(day);
	return [...set].sort((a, b) => a - b);
};

export const moveItem = (list, from, to) => {
	if (from === to || from < 0 || to < 0) return list.slice();
	if (from >= list.length || to >= list.length) return list.slice();
	const next = list.slice();
	const [item] = next.splice(from, 1);
	next.splice(to, 0, item);
	return next;
};

export const sortPolicies = (policies) => {
	const list = (policies || []).slice();
	const others = list
		.filter((p) => !p.is_default)
		.sort(
			(a, b) =>
				a.priority - b.priority ||
				String(a.created_at ?? "").localeCompare(String(b.created_at ?? "")),
		);
	const def = list.filter((p) => p.is_default);
	return [...others, ...def];
};

export const reorderIds = (policies) =>
	(policies || []).filter((p) => !p.is_default).map((p) => p.id);

export const withNewPriorities = (ordered) => {
	let i = 0;
	return ordered.map((p) => {
		if (p.is_default) return p;
		i += 1;
		return { ...p, priority: i * 10 };
	});
};

export const inheritedLoaded = (isDefault, loaded) =>
	Boolean(isDefault) || Boolean(loaded);

export const updateBody = (policy, form, inherited) => {
	const settings = settingsForWrite(form.settings, { inherited });
	if (policy?.is_default) {
		return {
			name: policy.name,
			description: policy.description ?? null,
			settings,
		};
	}
	return {
		name: form.name,
		description: form.description || undefined,
		settings,
	};
};

export const sectionHasError = (section, errors) =>
	Boolean(section.settings) &&
	Object.keys(errors || {}).some((k) => k.startsWith(`${section.settings}.`));
