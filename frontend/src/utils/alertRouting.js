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

export const failedRunsRouteBody = {
	destination_id: INTERNAL_ALERTS_ID,
	event_types: ["patch_run_failed"],
	min_severity: "informational",
	host_group_ids: [],
	host_ids: [],
	enabled: true,
};
