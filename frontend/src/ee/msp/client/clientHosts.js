import { hasRejectedReport, isReadOnlyHost } from "../../../utils/hostStatus";

const CLOSED_COLUMNS = new Set([
	"select",
	"notes",
	"integrations",
	"ssg_version",
	"config_version",
	"auto_update",
	"hypervisor",
	"guest_id",
]);

export const isClientHostColumn = (column) => !CLOSED_COLUMNS.has(column.id);

export const openColumnFilters = (filters, definitions) =>
	Object.fromEntries(
		Object.entries(definitions)
			.filter(([id, { param }]) => !CLOSED_COLUMNS.has(id) && param in filters)
			.map(([, { param }]) => [param, filters[param]]),
	);

export const CLIENT_STATUS_TEXT = {
	readOnly: (host, formatRelative) =>
		isReadOnlyHost(host)
			? `Read-only since ${formatRelative(host.read_only_at)}. PatchMon accepts no new reports from this host and does not patch or scan it. Its data is from its last accepted report. Ask your provider about it.`
			: "",
	rejected: (host, formatRelative) =>
		hasRejectedReport(host)
			? `This host's package reports have been refused since ${formatRelative(host.report_rejected_at)}, so its package data is out of date. Ask your provider about it.`
			: "",
};
