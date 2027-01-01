import api from "./api";
import { actionsSummary, formatMinutes } from "./policySettings";
import { isWindowsOs } from "./windowsPatching";

export const hostPolicyAPI = {
	getEffective: (hostId) =>
		api
			.get(`/hosts/${encodeURIComponent(hostId)}/effective-policy`)
			.then((res) => res.data),
	getDockerStatus: (hostId) =>
		api
			.get(`/hosts/${encodeURIComponent(hostId)}/integrations/docker/status`)
			.then((res) => res.data),
};

export const effectivePolicyQueryKey = (hostId) => [
	"policies",
	"effective",
	hostId,
];

const WEEKDAYS = [
	"Sunday",
	"Monday",
	"Tuesday",
	"Wednesday",
	"Thursday",
	"Friday",
	"Saturday",
];

const NTH = { 1: "First", 2: "Second", 3: "Third", 4: "Fourth", 5: "Fifth" };

const LABELS = {
	trigger: {
		manual: "Manual",
		on_available: "When updates are available",
		on_available_delay: "When updates are available, after a delay",
		recurring: "Recurring window",
	},
	scope: { all: "All updates", security: "Security updates only" },
	approval: { auto: "Automatic", approve_first: "Approve first" },
	reboot: {
		never: "Never",
		if_required: "If the host requires it",
		always: "Always",
	},
	compliance: { off: "Off", on_demand: "On demand", scheduled: "Scheduled" },
};

const onOff = (v) => (v === null || v === undefined ? null : v ? "On" : "Off");

const recurrenceText = (s) => {
	switch (s.recurrence) {
		case "daily":
			return "Daily";
		case "weekly": {
			const days = (s.weekdays || []).map((d) => WEEKDAYS[d]).filter(Boolean);
			return days.length ? `Weekly on ${days.join(", ")}` : "Weekly";
		}
		case "monthly":
			return s.monthday ? `Monthly on day ${s.monthday}` : "Monthly";
		case "monthly_nth_weekday": {
			const nth = s.nth === "last" ? "Last" : NTH[s.nth] || s.nth;
			const day = WEEKDAYS[s.weekday] ?? "";
			return `${nth} ${day} of each month`.trim();
		}
		case "patch_tuesday": {
			const off = Number(s.offset_days) || 0;
			return off
				? `Patch Tuesday plus ${off} ${off === 1 ? "day" : "days"}`
				: "Patch Tuesday";
		}
		default:
			return s.recurrence || null;
	}
};

const windowText = (s) => {
	if (!s.window_start) return null;
	const mins = s.window_minutes ?? 60;
	return `${s.window_start} for ${mins} min`;
};

const manualStartText = (s) => {
	switch (s.patch_delay_type) {
		case "delayed":
			return s.manual_delay_minutes != null
				? `${s.manual_delay_minutes} min after someone starts them`
				: "After a delay, but no number of minutes is set";
		case "fixed_time":
			return s.manual_fixed_time
				? `At ${s.manual_fixed_time} (${s.timezone || "organisation time zone"})`
				: "At a fixed time, but no time is set";
		default:
			return "Immediately";
	}
};

const GLOBAL_ALERT_VALUE = "As in the global alert settings";

export const POLICY_SECTIONS = [
	{
		id: "schedule",
		title: "Schedule",
		rows: [
			{
				key: "schedule.trigger",
				label: "Trigger",
				value: (e) =>
					LABELS.trigger[e.schedule?.trigger] || e.schedule?.trigger,
			},
			{
				key: "schedule.delay_minutes",
				label: "Delay",
				value: (e) =>
					e.schedule?.delay_minutes != null
						? `${e.schedule.delay_minutes} min`
						: null,
				hidden: (e) => e.schedule?.trigger !== "on_available_delay",
			},
			{
				key: "schedule.patch_delay_type",
				label: "Manual patch runs start",
				value: (e) => manualStartText(e.schedule || {}),
			},
			{
				key: "schedule.recurrence",
				label: "Recurrence",
				value: (e) => recurrenceText(e.schedule || {}),
				hidden: (e) => e.schedule?.trigger !== "recurring",
			},
			{
				key: "schedule.window_start",
				label: "Window",
				value: (e) => windowText(e.schedule || {}),
				hidden: (e) => e.schedule?.trigger !== "recurring",
			},
			{
				key: "schedule.timezone",
				label: "Time zone",
				value: (e) => e.schedule?.timezone || "Organisation time zone",
				hidden: (e) => e.schedule?.trigger !== "recurring",
			},
			{
				key: "schedule.scope",
				label: "Updates",
				value: (e) => LABELS.scope[e.schedule?.scope] || e.schedule?.scope,
			},
			{
				key: "schedule.approval",
				label: "Approval",
				value: (e) =>
					LABELS.approval[e.schedule?.approval] || e.schedule?.approval,
			},
			{
				key: "approval.approver_must_differ",
				label: "Approver must be someone else",
				value: (e) => (e.approval?.approver_must_differ ? "Yes" : "No"),
			},
			{
				key: "schedule.max_concurrent",
				label: "Hosts at once",
				value: (e) => e.schedule?.max_concurrent ?? null,
			},
			{
				key: "schedule.stagger_seconds",
				label: "Seconds between hosts",
				value: (e) => e.schedule?.stagger_seconds ?? null,
			},
		],
	},
	{
		id: "actions",
		title: "Snapshot before patching",
		rows: [
			{
				key: "actions",
				label: "Take a snapshot first",
				value: (e) => actionsSummary(e.actions),
				hidden: (e) => !Array.isArray(e.actions),
			},
		],
	},
	{
		id: "reboot",
		title: "Reboots",
		rows: [
			{
				key: "reboot.reboot_policy",
				label: "Reboot after patching",
				value: (e) =>
					LABELS.reboot[e.reboot?.reboot_policy] || e.reboot?.reboot_policy,
				lock: "allow_reboot",
			},
			{
				key: "reboot.wait_minutes",
				label: "Wait before reboot",
				value: (e) =>
					e.reboot?.wait_minutes ? `${e.reboot.wait_minutes} min` : "None",
			},
		],
	},
	{
		id: "run_options",
		title: "Run options",
		rows: [
			{
				key: "run_options.autoremove",
				label: "Remove unused packages",
				value: (e) => onOff(e.run_options?.autoremove),
				lock: "allow_package_cleanup",
			},
			{
				key: "run_options.purge",
				label: "Purge configuration files",
				value: (e) => onOff(e.run_options?.purge),
				lock: ["allow_package_purge", "allow_package_cleanup"],
			},
			{
				key: "run_options.clean_cache",
				label: "Clean package cache",
				value: (e) => onOff(e.run_options?.clean_cache),
				lock: "allow_package_cleanup",
			},
			{
				key: "run_options.apt_lock_wait_seconds",
				label: "Wait for the apt lock",
				value: (e) =>
					e.run_options?.apt_lock_wait_seconds != null
						? `${e.run_options.apt_lock_wait_seconds}s`
						: null,
			},
		],
	},
	{
		id: "integrations",
		title: "Integrations",
		rows: [
			{
				key: "integrations.docker_enabled",
				label: "Docker",
				value: (e) => onOff(e.integrations?.docker_enabled),
				lock: "allow_docker_socket",
			},
			{
				key: "integrations.compliance_mode",
				label: "Compliance scanning",
				value: (e) =>
					LABELS.compliance[e.integrations?.compliance_mode] ||
					e.integrations?.compliance_mode ||
					null,
				lock: "allow_compliance",
			},
			{
				key: "integrations.compliance_scan_interval_minutes",
				label: "Compliance scan interval",
				value: (e) =>
					formatMinutes(
						e.integrations?.compliance_scan_interval_minutes ?? 1440,
					),
				hidden: (e) => e.integrations?.compliance_mode !== "scheduled",
			},
			{
				key: "integrations.openscap_enabled",
				label: "OpenSCAP",
				value: (e) => onOff(e.integrations?.openscap_enabled),
				lock: "allow_compliance",
			},
			{
				key: "integrations.docker_bench_enabled",
				label: "Docker Bench",
				value: (e) => onOff(e.integrations?.docker_bench_enabled),
				lock: "allow_compliance",
			},
			{
				key: "integrations.vuln_scanning_enabled",
				label: "CVE scanning",
				value: (e) => onOff(e.integrations?.vuln_scanning_enabled),
				lock: "allow_vuln_inventory",
			},
		],
	},
	{
		id: "reporting",
		title: "Reporting",
		rows: [
			{
				key: "reporting.host_down_alerts",
				label: "Host agent down alerts",
				value: (e) =>
					onOff(e.reporting?.host_down_alerts) ?? GLOBAL_ALERT_VALUE,
				hidden: (e) => !e.reporting,
			},
			{
				key: "reporting.host_down_threshold_seconds",
				label: "Regular check: down after",
				value: (e) =>
					e.reporting?.host_down_threshold_seconds != null
						? `${e.reporting.host_down_threshold_seconds} seconds`
						: GLOBAL_ALERT_VALUE,
				hidden: (e) => !e.reporting,
			},
		],
	},
];

export const winningPolicyText = (wp) => {
	if (!wp) return null;
	const name = wp.name || (wp.via === "default" ? "Default" : "Unnamed policy");
	const via =
		wp.via === "group"
			? `through group ${wp.group_name || "?"}`
			: wp.via === "host"
				? "assigned to this host"
				: "the default policy";
	return { name, via, id: wp.id || null };
};

export const UNSET_VALUE = "Not set, the host keeps its current setting";

const INSTALL_FLAG = {
	allow_reboot: "PATCHMON_ALLOW_REBOOT=1",
	allow_docker_socket: "PATCHMON_ALLOW_DOCKER=1",
	allow_package_cleanup: "PATCHMON_ALLOW_PACKAGE_CLEANUP=1",
	allow_package_purge: "PATCHMON_ALLOW_PACKAGE_PURGE=1",
};

export const policyYamlPath = (osType) =>
	isWindowsOs(osType)
		? "%ProgramData%\\PatchMon\\policy.yaml"
		: "/etc/patchmon/policy.yaml";

export const lockFix = (key, osType) => {
	const base = `Set ${key}: true in ${policyYamlPath(osType)} on the host`;
	const flag = !isWindowsOs(osType) && INSTALL_FLAG[key];
	return flag ? `${base}, or reinstall the agent with ${flag}.` : `${base}.`;
};

export const blockingLock = (row, effective) => {
	if (!row.lock) return null;
	if (effective?.sources?.[row.key]?.kind !== "host_lock") return null;
	const locks = effective?.host_locks || {};
	const keys = Array.isArray(row.lock) ? row.lock : [row.lock];
	return keys.find((k) => locks[k] === false) || keys[0];
};

export const sourceBadge = (source) => {
	switch (source?.kind) {
		case "host_lock":
			return {
				label: "Locked by host's policy.yaml",
				className: "badge-danger",
			};
		case "host":
			return source.policy_id
				? {
						label: source.policy_name
							? `Policy ${source.policy_name} (assigned to host)`
							: "Policy assigned to host",
						className: "badge-primary",
					}
				: { label: "Host override", className: "badge-warning" };
		case "group":
			return {
				label: `Group ${source.group_name || "?"} via ${source.policy_name || "policy"}`,
				className: "badge-primary",
			};
		case "default":
			return source.policy_id
				? { label: "Default policy", className: "badge-secondary" }
				: { label: "Built-in default", className: "badge-secondary" };
		case "alert_settings":
			return { label: "Global alert settings", className: "badge-secondary" };
		default:
			return { label: "Unknown", className: "badge-secondary" };
	}
};

export const effectiveRows = (effective, osType) =>
	POLICY_SECTIONS.map((section) => ({
		...section,
		rows: section.rows
			.filter((row) => !row.hidden?.(effective || {}))
			.map((row) => {
				const raw = row.value(effective || {});
				const lock = blockingLock(row, effective);
				return {
					key: row.key,
					label: row.label,
					value: raw === null || raw === undefined || raw === "" ? null : raw,
					source: effective?.sources?.[row.key],
					lock,
					fix: lock ? lockFix(lock, osType) : null,
				};
			}),
	})).filter((section) => section.rows.length > 0);

export const HOST_LOCK_LABELS = {
	allow_reboot: "Reboots",
	allow_docker_socket: "Docker socket",
	allow_compliance: "Compliance scans",
	allow_remediation: "Compliance remediation",
	allow_remote_scap_fetch: "Remote SCAP content",
	allow_vuln_inventory: "CVE inventory",
	allow_package_cleanup: "Package cleanup",
	allow_package_purge: "Package purge",
	allow_hooks: "Hooks",
	allow_guest_inventory: "Guest list",
	allow_guest_snapshots: "Guest snapshots",
};

export const hostLockRows = (effective) =>
	Object.entries(effective?.host_locks || {})
		.sort(([a], [b]) => a.localeCompare(b))
		.map(([key, allowed]) => ({
			key,
			label: HOST_LOCK_LABELS[key] || key,
			allowed: Boolean(allowed),
		}));

export const dockerAccessState = (statusResponse) => {
	const st = statusResponse?.status;
	if (!st) return null;
	if (st.blocked_by_policy || st.status === "blocked_by_policy") {
		return {
			state: "blocked_by_policy",
			message:
				st.message ||
				"Blocked by policy.yaml on host: Docker socket access is not allowed.",
		};
	}
	if (st.status === "ready") return { state: "ready", message: st.message };
	if (st.status === "unavailable") {
		return { state: "unavailable", message: st.message };
	}
	return null;
};
