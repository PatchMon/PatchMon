import { patchRunStatusLabel } from "../components/PatchRunStatusBadge";
import { formatLiveUptime } from "./api";
import {
	deriveReportingState,
	isReadOnlyHost,
	READ_ONLY_LABEL,
} from "./hostStatus";
import { getOSDisplayName } from "./osIcons.jsx";

export const HOSTS_EXPORT_PAGE_SIZE = 500;
export const HOSTS_EXPORT_MAX_ROWS = 100000;

const REPORTING_LABELS = {
	awaiting: "Awaiting report",
	reporting: "Reporting",
	overdue: "Overdue",
	stale: "Stale",
};

const yesNo = (value) => (value ? "Yes" : "No");

const groupNames = (host) =>
	(host.host_group_memberships || [])
		.map((m) => m.host_groups?.name)
		.filter(Boolean)
		.join("; ");

const integrationNames = (host) =>
	[host.docker_enabled && "Docker", host.compliance_enabled && "Compliance"]
		.filter(Boolean)
		.join("; ");

const connectionLabel = (entry) => {
	if (!entry) return "Unknown";
	return entry.connected ? "Connected" : "Disconnected";
};

const EXPORT_COLUMNS = {
	host: (h) => h.friendly_name,
	hostname: (h) => h.hostname,
	ip: (h) => h.ip,
	group: groupNames,
	os: (h) => (h.os_type ? getOSDisplayName(h.os_type) : ""),
	os_version: (h) => h.os_version,
	agent_version: (h) => h.agent_version,
	config_version: (h) => h.config_version,
	auto_update: (h) => yesNo(h.auto_update),
	ws_status: (h, ctx) =>
		isReadOnlyHost(h) ? "" : connectionLabel(ctx.wsStatusMap?.[h.api_id]),
	integrations: integrationNames,
	status: (h, ctx) => {
		if (isReadOnlyHost(h)) return READ_ONLY_LABEL;
		const entry = ctx.wsStatusMap?.[h.api_id];
		const connected = entry === undefined || entry?.connected === true;
		const state = deriveReportingState(h, connected, ctx.updateIntervalMinutes);
		return REPORTING_LABELS[state] || state;
	},
	needs_reboot: (h) => yesNo(h.needs_reboot),
	uptime: (h, ctx) =>
		formatLiveUptime(h.boot_time, ctx.now) || h.system_uptime || "",
	updates: (h) => h.updatesCount ?? 0,
	security_updates: (h) => h.securityUpdatesCount ?? 0,
	ssg_version: (h) => h.ssg_version,
	notes: (h) => h.notes,
	hypervisor: (h) => h.hypervisor?.node_name,
	guest_id: (h) => h.hypervisor?.external_id,
	last_update: (h) => h.last_update,
	last_patched: (h) => h.last_patched_at,
	last_patch_status: (h) =>
		h.last_patch_run ? patchRunStatusLabel(h.last_patch_run) : "",
};

export const exportableColumns = (columns) =>
	columns.filter((column) => Object.hasOwn(EXPORT_COLUMNS, column.id));

const FORMULA_START = /^[=+\-@\t\r]/;

export const csvCell = (value) => {
	if (value === undefined || value === null) return "";
	let text = String(value);
	if (typeof value === "string" && FORMULA_START.test(text)) {
		text = `'${text}`;
	}
	if (/[",\r\n]/.test(text)) {
		text = `"${text.replace(/"/g, '""')}"`;
	}
	return text;
};

export const hostsToCsv = (hosts, columns, ctx = {}) => {
	const cols = exportableColumns(columns);
	const context = { now: Date.now(), ...ctx };
	const lines = [cols.map((c) => csvCell(c.label)).join(",")];
	for (const host of hosts) {
		lines.push(
			cols.map((c) => csvCell(EXPORT_COLUMNS[c.id](host, context))).join(","),
		);
	}
	return `﻿${lines.join("\r\n")}\r\n`;
};

export const fetchAllHostsForExport = async (fetchPage, params) => {
	const items = [];
	let offset = 0;
	let total = Number.POSITIVE_INFINITY;
	while (offset < total && offset < HOSTS_EXPORT_MAX_ROWS) {
		const page = await fetchPage({
			...params,
			limit: HOSTS_EXPORT_PAGE_SIZE,
			offset,
		});
		const pageItems = page?.items || [];
		total = page?.total ?? 0;
		items.push(...pageItems);
		if (pageItems.length === 0) break;
		offset += pageItems.length;
	}
	return { items, total: Number.isFinite(total) ? total : items.length };
};

export const hostsExportFilename = (now = new Date()) =>
	`patchmon-hosts-${now.toISOString().slice(0, 10)}.csv`;

export const downloadCsv = (csv, filename) => {
	const blob = new Blob([csv], { type: "text/csv;charset=utf-8" });
	const url = URL.createObjectURL(blob);
	const link = document.createElement("a");
	link.href = url;
	link.download = filename;
	document.body.appendChild(link);
	link.click();
	link.remove();
	setTimeout(() => URL.revokeObjectURL(url), 0);
};
