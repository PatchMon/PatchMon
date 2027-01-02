import {
	APPROVAL_OPTIONS,
	actionsSummary,
	COMPLIANCE_MODE_OPTIONS,
	formatMinutes,
	MANUAL_START_OPTIONS,
	NTH_OPTIONS,
	REBOOT_OPTIONS,
	RECURRENCE_OPTIONS,
	SCOPE_OPTIONS,
	TRIGGER_OPTIONS,
	WEEKDAYS,
} from "./policySettings";

const ON_OFF = { true: "On", false: "Off" };

const FORMATS = {
	"schedule.trigger": TRIGGER_OPTIONS,
	"schedule.patch_delay_type": MANUAL_START_OPTIONS,
	"schedule.recurrence": RECURRENCE_OPTIONS,
	"schedule.scope": SCOPE_OPTIONS,
	"schedule.approval": APPROVAL_OPTIONS,
	"schedule.nth": NTH_OPTIONS,
	"reboot.reboot_policy": REBOOT_OPTIONS,
	"integrations.compliance_mode": COMPLIANCE_MODE_OPTIONS,
};

const SCAN_INTERVAL = "integrations.compliance_scan_interval_minutes";

const UNITS = {
	"schedule.delay_minutes": "minutes",
	"schedule.window_minutes": "minutes",
	"reboot.wait_minutes": "minutes",
	"schedule.max_concurrent": "hosts",
	"schedule.stagger_seconds": "seconds",
	"run_options.apt_lock_wait_seconds": "seconds",
	"schedule.offset_days": "days",
	"reporting.host_down_threshold_seconds": "seconds",
	[SCAN_INTERVAL]: "minutes",
};

export const BUILT_IN_VALUES = {
	"schedule.trigger": "manual",
	"schedule.patch_delay_type": "immediate",
	"schedule.scope": "all",
	"schedule.approval": "auto",
	"schedule.max_concurrent": 5,
	"schedule.stagger_seconds": 0,
	"schedule.window_minutes": 60,
	"reboot.reboot_policy": "never",
	"run_options.autoremove": false,
	"run_options.purge": false,
	"run_options.clean_cache": false,
	"approval.approver_must_differ": false,
	[SCAN_INTERVAL]: 1440,
};

const BUILT_IN_TEXT = {
	"run_options.apt_lock_wait_seconds": "agent default",
	"reboot.wait_minutes": "2 hours",
	"schedule.timezone": "the organisation time zone",
};

const NOTHING_TO_INHERIT = {
	"schedule.delay_minutes": "Set a number: there is none to inherit.",
	"schedule.fixed_time_utc": "Set a time: there is none to inherit.",
};

const dayName = (d) => WEEKDAYS.find((w) => w.value === d)?.short ?? String(d);

export const formatValue = (path, value) => {
	if (value === undefined || value === null) return null;
	if (typeof value === "boolean") return ON_OFF[value];
	const options = FORMATS[path];
	if (options)
		return options.find((o) => o.value === value)?.label ?? String(value);
	if (path === "schedule.weekdays") {
		const days = Array.isArray(value) ? value : [];
		return days.length ? days.map(dayName).join(", ") : null;
	}
	if (path === "schedule.weekday") return dayName(value);
	if (path === "schedule.monthday") return `day ${value}`;
	if (path === "reboot.wait_minutes" && value === 0) return "2 hours";
	if (UNITS[path] === "minutes" && typeof value === "number")
		return formatMinutes(value);
	if (UNITS[path]) return `${value} ${UNITS[path]}`;
	return String(value);
};

const builtInPhrase = (path, built) =>
	path === "run_options.apt_lock_wait_seconds"
		? "the agent default"
		: path === "schedule.timezone"
			? built
			: `the built-in ${built}`;

const builtInText = (path) => {
	if (BUILT_IN_TEXT[path]) return BUILT_IN_TEXT[path];
	return formatValue(path, BUILT_IN_VALUES[path]);
};

const valueAt = (doc, path) => {
	const [section, key] = path.split(".");
	return doc?.[section]?.[key];
};

const textAt = (doc, path) => {
	const text = formatValue(path, valueAt(doc, path));
	if (path !== "schedule.patch_delay_type" || !text) return text;
	const sc = doc.schedule;
	const minutes = sc.manual_delay_minutes ?? sc.delay_minutes;
	const time = sc.manual_fixed_time ?? sc.fixed_time_utc;
	if (sc.patch_delay_type === "delayed" && minutes != null)
		return `${text} (${formatMinutes(minutes)})`;
	if (sc.patch_delay_type === "fixed_time" && time) return `${text} (${time})`;
	return text;
};

const isReporting = (path) => path.startsWith("reporting.");

const isIntegration = (path) =>
	path.startsWith("integrations.") && path !== SCAN_INTERVAL;

const ownOverride = (src) => src?.kind === "host" && !src?.policy_id;

export const inheritanceFor = ({ mode, defaultSettings, effective }) => {
	const hint = (path) => {
		if (mode === "default") {
			if (isIntegration(path)) return "Not set leaves hosts as they are.";
			if (isReporting(path))
				return "Not set follows the global alert settings.";
			const built = builtInText(path);
			return built ? `Built-in: ${built}.` : null;
		}
		if (mode === "policy") {
			const v = textAt(defaultSettings, path);
			if (v) return `Inherits ${v} from the Default policy.`;
			if (isIntegration(path))
				return "Inherits nothing, so hosts are left as they are.";
			if (isReporting(path)) return "Inherits the global alert settings.";
			const built = builtInText(path);
			return built
				? `Inherits ${builtInPhrase(path, built)}.`
				: (NOTHING_TO_INHERIT[path] ?? "Inherits from the Default policy.");
		}
		const src = effective?.sources?.[path];
		if (!effective || ownOverride(src))
			return "Inherits from the host's policy.";
		const v = textAt(effective, path);
		if (src?.kind === "host_lock")
			return `${v ?? "Off"}: blocked by policy.yaml on the host.`;
		if (!v) {
			if (isIntegration(path))
				return "Inherits nothing, so the host is left as it is.";
			if (isReporting(path)) return "Inherits the global alert settings.";
			const built = builtInText(path);
			return built
				? `Inherits ${builtInPhrase(path, built)}.`
				: (NOTHING_TO_INHERIT[path] ?? "Inherits from the host's policy.");
		}
		if (src?.policy_name) {
			const from =
				src.kind === "default" ? "the Default policy" : src.policy_name;
			return `Inherits ${v} from ${from}.`;
		}
		return `Inherits the built-in ${v}.`;
	};
	const actionsHint = () => {
		if (mode === "default") return "Built-in: Off.";
		if (mode === "policy") {
			return Array.isArray(defaultSettings?.actions)
				? `Inherits from the Default policy: ${actionsSummary(defaultSettings.actions)}.`
				: "Inherits the built-in Off.";
		}
		const src = effective?.sources?.actions;
		if (!Array.isArray(effective?.actions) || ownOverride(src))
			return "Inherits from the host's policy.";
		const from =
			src?.kind === "default"
				? "the Default policy"
				: src?.policy_name || "the host's policy";
		return `Inherits from ${from}: ${actionsSummary(effective.actions)}.`;
	};
	return {
		label: mode === "default" ? "Not set" : "Inherit",
		hint,
		actionsHint,
	};
};

const RECURRING_KEYS = new Set([
	"recurrence",
	"weekdays",
	"monthday",
	"nth",
	"weekday",
	"offset_days",
	"window_start",
	"window_minutes",
	"timezone",
]);
const BATCH_KEYS = new Set(["max_concurrent", "stagger_seconds"]);

export const cardForErrorKey = (key) => {
	const [section, field] = String(key).split(".");
	if (section.startsWith("actions")) return "snapshot";
	if (section === "schedule") {
		if (field === "approval") return "approval";
		if (RECURRING_KEYS.has(field)) return "recurring-window";
		if (BATCH_KEYS.has(field)) return "batch";
		return "schedule";
	}
	return (
		{
			reboot: "reboots",
			run_options: "run-options",
			integrations: "integrations",
			approval: "approval",
			reporting: "reporting",
		}[section] ?? null
	);
};

export const cardsWithErrors = (errors) =>
	new Set(
		Object.keys(errors || {})
			.map(cardForErrorKey)
			.filter(Boolean),
	);
