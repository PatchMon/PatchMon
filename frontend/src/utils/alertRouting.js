export const INTERNAL_ALERTS_ID = "internal-alerts";

const eventList = (value) => {
	if (Array.isArray(value)) return value;
	if (typeof value === "string") {
		try {
			const parsed = JSON.parse(value);
			return Array.isArray(parsed) ? parsed : [];
		} catch {
			return [];
		}
	}
	return [];
};

export const routesEventToInternalAlerts = (routes, eventType) =>
	(routes ?? []).some((r) => {
		if (r.destination_id !== INTERNAL_ALERTS_ID) return false;
		const events = eventList(r.event_types);
		return (
			events.length === 0 || events.includes("*") || events.includes(eventType)
		);
	});

export const FAILURE_EVENTS = [
	{ value: "patch_run_failed", label: "failed patch runs" },
	{ value: "host_reboot_failed", label: "failed reboots" },
	{ value: "compliance_scan_failed", label: "failed compliance scans" },
];

export const unroutedFailureEvents = (routes) =>
	FAILURE_EVENTS.filter((e) => !routesEventToInternalAlerts(routes, e.value));

export const unroutedFailuresMessage = (events) => {
	const labels = (events ?? []).map((e) => e.label);
	if (labels.length === 0) return "";
	const list =
		labels.length === 1
			? labels[0]
			: `${labels.slice(0, -1).join(", ")} and ${labels.at(-1)}`;
	return `${list.charAt(0).toUpperCase()}${list.slice(1)} are not sent to Internal Alerts, so they do not appear on the Alerts page.`;
};

export const failureRouteBody = (eventType) => ({
	destination_id: INTERNAL_ALERTS_ID,
	event_types: [eventType],
	min_severity: "informational",
	host_group_ids: [],
	host_ids: [],
	enabled: true,
});
